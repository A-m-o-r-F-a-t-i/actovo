import Darwin
import Foundation
import ServiceManagement

@main
struct ServiceControllerValidationTests {
    static func main() throws {
        let root = FileManager.default.temporaryDirectory
            .appendingPathComponent("AgentDockServiceValidationTests-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: root) }

        let launchAgents = root.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
        try FileManager.default.createDirectory(at: launchAgents, withIntermediateDirectories: true)
        try Data("legacy".utf8).write(
            to: launchAgents.appendingPathComponent("com.uvwt.agentdock.plist")
        )

        let appBundle = root.appendingPathComponent("Applications/ACTOVO.app", isDirectory: true)
        let launchAgentBundle = appBundle
            .appendingPathComponent("Contents/Library/LaunchAgents", isDirectory: true)
        try FileManager.default.createDirectory(at: launchAgentBundle, withIntermediateDirectories: true)
        let corePlist = launchAgentBundle.appendingPathComponent(ServiceController.corePlistName)
        try Data("plist".utf8).write(to: corePlist)

        let persistentPaths = AppPaths(
            home: root,
            appBundle: appBundle
        )
        let service = ServiceController(paths: persistentPaths)

        try service.validatePersistentAppLocation()
        try service.validateServiceManagementReadiness()
        let original = try String(contentsOf: launchAgents.appendingPathComponent("com.uvwt.agentdock.plist"), encoding: .utf8)
        precondition(original == "legacy")
        try service.validateBundledServiceDefinition(
            plistName: ServiceController.corePlistName,
            displayName: "AgentDock Core"
        )
        try FileManager.default.removeItem(at: corePlist)
        expectFailure(L10n.format(
            "ACTOVO.app is missing the background service definition for %@. Reinstall the application.",
            "AgentDock Core"
        )) {
            try service.validateBundledServiceDefinition(
                plistName: ServiceController.corePlistName,
                displayName: "AgentDock Core"
            )
        }

        let mountedPaths = AppPaths(
            home: root,
            appBundle: URL(fileURLWithPath: "/Volumes/AgentDock/ACTOVO.app", isDirectory: true)
        )
        expectFailure(L10n.text("Move AgentDock to the Applications folder before enabling the background service.")) {
            try ServiceController(paths: mountedPaths).validatePersistentAppLocation()
        }

        try testConfiguredTunnelMode(root: root, appBundle: appBundle)
        testQuickTunnelBootstrap()
        testServiceRegistrationStatusClassification()
        testHealthVersionAndLaunchdIdentity()
        try testServicePortProbe()
        try testDesktopUpdateCheckDecoding()
        testStatusItemVisibilityPolicy()
        try testUpdateProgressEventDecoding()
        try testStreamingUpdateProcess(root: root)

        print("service controller validation tests passed")
    }

    private static func testConfiguredTunnelMode(root: URL, appBundle: URL) throws {
        let home = root.appendingPathComponent("tunnel-mode-home", isDirectory: true)
        let paths = AppPaths(home: home, appBundle: appBundle)
        let service = ServiceController(paths: paths)

        let missingMode = try service.configuredTunnelMode()
        precondition(missingMode == .local)
        try FileManager.default.createDirectory(at: paths.appSupport, withIntermediateDirectories: true)

        for (rawMode, expected) in [
            ("none", TunnelMode.local),
            ("quick", TunnelMode.quick),
            ("named", TunnelMode.named),
            ("unexpected", TunnelMode.local),
        ] {
            try Data("ACTOVO_TUNNEL_MODE='\(rawMode)'\n".utf8).write(to: paths.tunnelEnvironment)
            let configuredMode = try service.configuredTunnelMode()
            precondition(configuredMode == expected, rawMode)
        }
    }


    private static func testQuickTunnelBootstrap() {
        var values = [
            "ACTOVO_AUTH_TOKEN": "token",
            "ACTOVO_OAUTH_PASSWORD": "password",
            "ACTOVO_OAUTH_TOKEN_SECRET": "secret",
            "ACTOVO_SERVER_URL": "https://stale.trycloudflare.com",
            "ACTOVO_OAUTH_ENABLED": "true",
        ]

        QuickTunnelBootstrap.prepareInitialCoreEnvironment(&values)

        precondition(values["ACTOVO_SERVER_URL"] == nil)
        precondition(values["ACTOVO_OAUTH_ENABLED"] == "false")
        precondition(values["ACTOVO_AUTH_TOKEN"] == "token")
        precondition(values["ACTOVO_OAUTH_PASSWORD"] == "password")
        precondition(values["ACTOVO_OAUTH_TOKEN_SECRET"] == "secret")
    }

    private static func testServiceRegistrationStatusClassification() {
        precondition(ServiceController.isUnregistered(.notRegistered))
        precondition(ServiceController.isUnregistered(.notFound))
        precondition(!ServiceController.isUnregistered(.enabled))
        precondition(!ServiceController.isUnregistered(.requiresApproval))
    }

    private static func testHealthVersionAndLaunchdIdentity() {
        precondition(HealthPayload(ok: true, version: "1.1.9").matches(expectedVersion: "v1.1.9"))
        precondition(!HealthPayload(ok: true, version: "1.1.8").matches(expectedVersion: "v1.1.9"))
        precondition(!HealthPayload(ok: false, version: "1.1.9").matches(expectedVersion: "v1.1.9"))

        let launchd = """
        gui/501/com.uvwt.agentdock.core = {
            active count = 1
            pid = 4321
        }
        """
        precondition(ServiceController.launchdPID(from: launchd) == 4321)
        precondition(ServiceController.launchdPID(from: "state = waiting") == nil)
        precondition(ServiceController.launchdPID(from: "pid = 1") == nil)
    }

    private static func testServicePortProbe() throws {
        var descriptor = Darwin.socket(AF_INET, SOCK_STREAM, IPPROTO_TCP)
        precondition(descriptor >= 0)
        defer {
            if descriptor >= 0 { Darwin.close(descriptor) }
        }

        var address = sockaddr_in()
        address.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        address.sin_family = sa_family_t(AF_INET)
        address.sin_port = 0
        address.sin_addr = in_addr(s_addr: inet_addr("127.0.0.1"))
        let bound = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { addressPointer in
                Darwin.bind(descriptor, addressPointer, socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }
        precondition(bound == 0)
        precondition(Darwin.listen(descriptor, SOMAXCONN) == 0)

        var addressLength = socklen_t(MemoryLayout<sockaddr_in>.size)
        let named = withUnsafeMutablePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { addressPointer in
                Darwin.getsockname(descriptor, addressPointer, &addressLength)
            }
        }
        precondition(named == 0)
        let port = Int(UInt16(bigEndian: address.sin_port))
        precondition(!ServiceController.canBindServicePort(host: "127.0.0.1", port: port))

        Darwin.close(descriptor)
        descriptor = -1
        precondition(ServiceController.canBindServicePort(host: "127.0.0.1", port: port))
    }


    private static func testDesktopUpdateCheckDecoding() throws {
        let current = try DesktopUpdateCheck.decode(
            #"{"current_version":"v0.7.2","latest_version":"v0.7.2","update_available":false,"message":"当前已是最新版本：v0.7.2"}"#
        )
        precondition(!current.updateAvailable)
        precondition(current.message.contains("最新版本"))
        precondition(current.currentVersion == "v0.7.2")
        precondition(current.latestVersion == "v0.7.2")

        let available = try DesktopUpdateCheck.decode(
            #"{"current_version":"v0.8.2","latest_version":"v0.8.3","update_available":true,"message":"发现 AgentDock App 更新"}"#
        )
        precondition(available.updateAvailable)
        precondition(available.currentVersion == "v0.8.2")
        precondition(available.latestVersion == "v0.8.3")

        expectFailure(L10n.text("Unable to parse the AgentDock update check result.")) {
            _ = try DesktopUpdateCheck.decode("not-json")
        }
    }

    private static func testStatusItemVisibilityPolicy() {
        precondition(UpdateStatusItemVisibility.shouldShow(isUpdating: false, isCheckingForUpdate: false))
        precondition(UpdateStatusItemVisibility.shouldShow(isUpdating: true, isCheckingForUpdate: true))
        precondition(!UpdateStatusItemVisibility.shouldShow(isUpdating: true, isCheckingForUpdate: false))
    }

    private static func testUpdateProgressEventDecoding() throws {
        let progress = try JSONDecoder().decode(
            UpdateProgressEvent.self,
            from: Data(#"{"schema_version":1,"type":"progress","stage":"downloading","current_version":"v0.8.3","target_version":"v0.9.0","bytes":1024,"total_bytes":4096}"#.utf8)
        )
        precondition(progress.schemaVersion == 1)
        precondition(progress.type == .progress)
        precondition(progress.stage == .downloading)
        precondition(progress.currentVersion == "v0.8.3")
        precondition(progress.targetVersion == "v0.9.0")
        precondition(progress.bytes == 1024)
        precondition(progress.totalBytes == 4096)
    }

    private static func testStreamingUpdateProcess(root: URL) throws {
        let logURL = root.appendingPathComponent("streaming-update.log")
        var events: [UpdateProgressEvent] = []
        let result = try runUpdateProcess(
            executable: "/bin/sh",
            arguments: [
                "-c",
                #"printf '%s\n' '{"schema_version":1,"type":"stage","stage":"verifying","current_version":"v0.8.3","target_version":"v0.9.0"}'; printf '%s\n' 'human update log' >&2"#,
            ],
            environment: [:],
            outputURL: logURL,
            onProgress: { events.append($0) }
        )
        precondition(result.status == 0)
        precondition(events.count == 1)
        precondition(events[0].stage == .verifying)
        precondition(result.output.contains("human update log"))
        precondition(!result.output.contains("schema_version"))
    }

    private static func expectFailure(_ expected: String, operation: () throws -> Void) {
        do {
            try operation()
            preconditionFailure("expected validation failure containing: \(expected)")
        } catch {
            precondition(error.localizedDescription.contains(expected), error.localizedDescription)
        }
    }
}
