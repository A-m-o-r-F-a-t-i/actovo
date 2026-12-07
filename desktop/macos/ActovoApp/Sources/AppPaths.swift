import Foundation

struct AppPaths {
    let home: URL
    let appBundle: URL

    init(
        home: URL = FileManager.default.homeDirectoryForCurrentUser,
        appBundle: URL = Bundle.main.bundleURL
    ) {
        self.home = home
        self.appBundle = appBundle
    }

    var migrationHelper: URL { appBundle.appendingPathComponent("Contents/Helpers/actovo-migrate") }
    var binary: URL { appBundle.appendingPathComponent("Contents/Helpers/actovo") }
    var cloudflared: URL { appBundle.appendingPathComponent("Contents/Helpers/cloudflared") }
    var coreSkillBundle: URL { appBundle.appendingPathComponent("Contents/Resources/core-skills") }
    var appSupport: URL { home.appendingPathComponent("Library/Application Support/ACTOVO") }
    var environment: URL { appSupport.appendingPathComponent("agentdock.env") }
    var tunnelEnvironment: URL { appSupport.appendingPathComponent("cloudflared.env") }
    var tunnelTokenStore: URL { appSupport.appendingPathComponent("cloudflare-tunnel-token") }
    var quickTunnelURL: URL { appSupport.appendingPathComponent("quick-tunnel-url.txt") }
    var updateResult: URL { appSupport.appendingPathComponent("update-result.json") }
    var updateServiceState: URL { appSupport.appendingPathComponent("update-services.json") }
    var updateHandoff: URL { appSupport.appendingPathComponent("update-handoff.json") }
    var updateTransaction: URL { appSupport.appendingPathComponent("update/transaction.json") }
    var updateTerminalResult: URL { appSupport.appendingPathComponent("update/result.json") }
    var updateLog: URL { appSupport.appendingPathComponent("update.log") }
    var logs: URL { home.appendingPathComponent("Library/Logs/ACTOVO") }
    var workDirectory: URL { home.appendingPathComponent("ACTOVO") }
    var stateDirectory: URL { home.appendingPathComponent(".actovo") }
}

struct ServiceConfiguration: Equatable {
    static let editableKeys = [
        "ACTOVO_PORT",
        "ACTOVO_LOG_LEVEL",
        "ACTOVO_MCP_APPS_ENABLED",
        "ACTOVO_ACP_ENABLED",
        "ACTOVO_ACP_PROFILES_JSON",
        "ACTOVO_ACP_DEFAULT_PROFILE",
    ]
    // 旧配置键只用于读取迁移或已停止使用；新版保存时统一清除，避免继续形成双写状态。
    static let removableLegacyKeys: Set<String> = [
        "ACTOVO_ACP_ALLOWED_ROOTS",
        "ACTOVO_ACP_AGENT",
        "ACTOVO_ACP_COMMAND",
        "ACTOVO_ACP_ARGS_JSON",
        "ACTOVO_ACP_ENV_FROM_ENV_JSON",
        "ACTOVO_NEXUS_ENDPOINT",
        "ACTOVO_NEXUS_TOKEN",
        "ACTOVO_BROWSER_ENABLED",
        "ACTOVO_BROWSER_CDP_URL",
        "ACTOVO_BROWSER_REUSE_EXISTING_CDP",
        "ACTOVO_BROWSER_EXECUTABLE_PATH",
    ]

    let host: String
    let port: Int
    let publicURL: String?
    let oauthEnabled: Bool
    let authToken: String
    let oauthPassword: String
    let logLevel: String
    let mcpAppsEnabled: Bool
    let acpEnabled: Bool
    let acpProfiles: [ACPProfileConfiguration]
    let acpDefaultProfile: String

    var healthHost: String {
        switch Self.normalizedHost(host) {
        case "0.0.0.0", "": return "127.0.0.1"
        case "::", "[::]": return "::1"
        default: return Self.normalizedHost(host)
        }
    }

    var localMCPURL: URL? { endpoint(path: "/mcp") }
    var healthURL: URL? { endpoint(path: "/healthz") }

    var publicMCPURL: URL? {
        guard let publicURL, !publicURL.isEmpty else { return nil }
        return URL(string: publicURL.trimmingCharacters(in: CharacterSet(charactersIn: "/")) + "/mcp")
    }

    var authRequired: Bool {
        oauthEnabled || !authToken.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func normalizedHost(_ value: String) -> String {
        let host = value.lowercased()
        if host.hasPrefix("["), host.hasSuffix("]") {
            return String(host.dropFirst().dropLast())
        }
        return host
    }

    static func httpEndpoint(host: String, port: Int, path: String) -> URL? {
        guard (1...65535).contains(port) else { return nil }
        let host = normalizedHost(host)
        var components = URLComponents()
        components.scheme = "http"
        // URLComponents serializes this host in the URI authority.
        components.host = host.contains(":") ? "[\(host)]" : host
        components.port = port
        components.path = path
        return components.url
    }

    private func endpoint(path: String) -> URL? {
        Self.httpEndpoint(host: healthHost, port: port, path: path)
    }

    static func load(from path: URL) -> ServiceConfiguration? {
        guard let environment = try? ManagedEnvironment.load(from: path) else { return nil }
        let values = environment.values
        let host = values["ACTOVO_HOST"] ?? "127.0.0.1"
        guard let port = Int(values["ACTOVO_PORT"] ?? "8765"), (1...65535).contains(port) else { return nil }
        let publicURL = values["ACTOVO_SERVER_URL"].flatMap { $0.isEmpty ? nil : $0 }
        let oauthEnabled = parseBool(values["ACTOVO_OAUTH_ENABLED"])
        let acpEnabled = parseBool(values["ACTOVO_ACP_ENABLED"])
        guard var acpProfiles = try? ACPDesktopConfiguration.decodeProfiles(values["ACTOVO_ACP_PROFILES_JSON"]) else {
            return nil
        }
        var acpDefaultProfile = values["ACTOVO_ACP_DEFAULT_PROFILE"]?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if acpProfiles.isEmpty {
            // 旧单 ACP 环境变量只在读取边界迁移；新版保存后会删除这些旧键。
            guard let legacyAgent = ACPAgentPreset.parse(values["ACTOVO_ACP_AGENT"] ?? "codex") else {
                return nil
            }
            acpProfiles = [ACPProfileConfiguration(
                id: legacyAgent.rawValue,
                kind: legacyAgent,
                command: values["ACTOVO_ACP_COMMAND"] ?? "",
                args: decodeStringArray(values["ACTOVO_ACP_ARGS_JSON"]),
                envFromEnv: decodeStringMap(values["ACTOVO_ACP_ENV_FROM_ENV_JSON"]),
                // 旧单 ACP 没有 Profile 级开关；迁移后保持“已配置”，只由全局开关控制是否启用。
                enabled: true
            )]
            acpDefaultProfile = legacyAgent.rawValue
        } else if acpDefaultProfile.isEmpty {
            acpDefaultProfile = acpProfiles.first(where: \.enabled)?.id ?? acpProfiles[0].id
        }
        guard acpProfiles.contains(where: { $0.id == acpDefaultProfile }) else {
            return nil
        }
        return ServiceConfiguration(
            host: host,
            port: port,
            publicURL: publicURL,
            oauthEnabled: oauthEnabled,
            authToken: values["ACTOVO_AUTH_TOKEN"] ?? "",
            oauthPassword: values["ACTOVO_OAUTH_PASSWORD"] ?? "",
            logLevel: normalizedLogLevel(values["ACTOVO_LOG_LEVEL"] ?? "info"),
            mcpAppsEnabled: parseBool(values["ACTOVO_MCP_APPS_ENABLED"], defaultValue: true),
            acpEnabled: acpEnabled,
            acpProfiles: acpProfiles,
            acpDefaultProfile: acpDefaultProfile
        )
    }

    static func normalizedLogLevel(_ raw: String) -> String {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return value == "warning" ? "warn" : (value.isEmpty ? "info" : value)
    }

    private static func decodeStringArray(_ raw: String?) -> [String] {
        guard let raw, let data = raw.data(using: .utf8),
              let values = try? JSONDecoder().decode([String].self, from: data) else {
            return []
        }
        return values
    }

    private static func decodeStringMap(_ raw: String?) -> [String: String]? {
        guard let raw, let data = raw.data(using: .utf8),
              let values = try? JSONDecoder().decode([String: String].self, from: data),
              !values.isEmpty else {
            return nil
        }
        return values
    }

    private static func parseBool(_ raw: String?, defaultValue: Bool = false) -> Bool {
        switch raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "1", "true", "yes", "on": return true
        case "0", "false", "no", "off": return false
        default: return defaultValue
        }
    }
}

typealias RuntimeConfiguration = ServiceConfiguration
