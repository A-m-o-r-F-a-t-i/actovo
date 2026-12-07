import Foundation

enum WorkbenchListView: String, CaseIterable, Sendable {
    case active
    case archived
    case trash
    case all

    var title: String {
        switch self {
        case .active: return L10n.text("Conversations")
        case .archived: return L10n.text("Archive")
        case .trash: return L10n.text("Trash")
        case .all: return L10n.text("All")
        }
    }
}

enum WorkbenchTheme: String, CaseIterable, Sendable {
    case system
    case light
    case dark

    var title: String {
        switch self {
        case .system: return L10n.text("Follow system")
        case .light: return L10n.text("Light")
        case .dark: return L10n.text("Dark")
        }
    }
}

enum WorkbenchFormatting {
    static func state(_ value: String) -> String {
        switch value {
        case "created", "pending": return L10n.text("Not started")
        case "running", "in_progress", "active": return L10n.text("Running")
        case "pending_approval": return L10n.text("Pending approval")
        case "succeeded", "completed": return L10n.text("Completed")
        case "failed": return L10n.text("Failed")
        case "partial": return L10n.text("Partially completed")
        case "cancelled", "canceled": return L10n.text("Cancelled")
        case "blocked": return L10n.text("Blocked")
        case "unknown", "": return L10n.text("Result needs verification")
        default: return value
        }
    }

    static func permissionMode(_ value: String) -> String {
        switch value {
        case "full": return L10n.text("Full permission")
        case "readonly", "read_only": return L10n.text("Read only")
        case "rules", "ask", "guarded", "default", "on-request": return L10n.text("Approval required")
        default: return value.isEmpty ? L10n.text("Unknown") : value
        }
    }

    static func toolTitle(_ value: String) -> String {
        let tail = value.split(separator: ".").last.map(String.init) ?? value
        return tail.replacingOccurrences(of: "_", with: " ").capitalized
    }

    static func shortDate(_ date: Date?) -> String {
        guard let date else { return L10n.text("History record") }
        let formatter = DateFormatter()
        formatter.dateFormat = "MM-dd HH:mm"
        return formatter.string(from: date)
    }

    static func clock(_ date: Date) -> String {
        let formatter = DateFormatter()
        formatter.dateFormat = "HH:mm:ss"
        return formatter.string(from: date)
    }

    static func relative(_ date: Date, now: Date = Date()) -> String {
        let seconds = max(0, Int(now.timeIntervalSince(date)))
        if seconds < 60 { return L10n.text("Just now") }
        if seconds < 3600 { return L10n.format("%@ minutes ago", String(describing: seconds / 60)) }
        if seconds < 86400 { return L10n.format("%@ hours ago", String(describing: seconds / 3600)) }
        return L10n.format("%@ days ago", String(describing: seconds / 86400))
    }

    static func iso(_ date: Date) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.string(from: date)
    }
}
