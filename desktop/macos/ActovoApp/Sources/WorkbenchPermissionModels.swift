import Foundation

struct WorkbenchPermissionState: Equatable, Sendable {
    var mode: String
    var scope: String
    var scopeID: String
    var revision: UInt64
    var customSettingsEnabled: Bool?
    var settings: WorkbenchJSON
    var configuredSettings: WorkbenchJSON
    var settingsSource: String
    var workspaces: [String]
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        let effective = json["effective"].isNull ? json : json["effective"]
        mode = effective.text("mode", fallback: json["policy"].text("global_mode", fallback: "unknown"))
        scope = effective.text("scope", fallback: "global")
        scopeID = effective.text("scope_id")
        revision = max(effective.unsigned("revision"), json["policy"].unsigned("revision"))
        settings = effective["settings"]
        configuredSettings = effective["configured_settings"].isNull ? settings : effective["configured_settings"]
        settingsSource = effective.text("settings_source", fallback: "legacy")
        customSettingsEnabled = effective.firstField([
            "custom_permissions_enabled",
            "custom_settings_enabled",
            "settings.custom_enabled",
            "settings.enabled"
        ]).boolValue
        workspaces = json.values("workspaces").map { $0.firstText("name", "title", "workspace_id") }.filter { !$0.isEmpty }
        raw = json
    }

    var summaryText: String {
        var values = [L10n.format("Mode: %@", String(describing: WorkbenchFormatting.permissionMode(mode))), L10n.format("Scope: %@", String(describing: scope))]
        if !scopeID.isEmpty { values.append(L10n.format("Resource: %@", String(describing: scopeID))) }
        values.append(L10n.format("Revision: %@ · Source: %@", String(describing: revision), String(describing: settingsSource)))
        if let customSettingsEnabled { values.append(L10n.format("Custom permission settings: %@", String(describing: customSettingsEnabled ? L10n.text("Enabled") : L10n.text("Disabled")))) }
        return values.joined(separator: "\n")
    }
}
