import Foundation

struct WorkbenchConversation: Equatable, Identifiable, Sendable {
    let id: String
    var title: String
    var source: String
    var workspaceID: String
    var taskIDs: [String]
    var activeTaskID: String
    var activeThreadID: String
    var bindingRevision: UInt64?
    var tags: [String]
    var pinned: Bool
    var archived: Bool
    var trashed: Bool
    var terminated: Bool
    var unattributed: Bool
    var inFlight: Bool
    var lastActivityAt: Date?
    var lastInteractionAt: Date?
    var interactionExpiresAt: Date?
    var lastToolCallAt: Date?
    var recentlyActive: Bool
    var runningCount: Int
    var pendingCount: Int
    var insertionEligible: Bool?
    var stopEligible: Bool?
    var insertionEligibilityReason: String
    var raw: WorkbenchJSON

    private static let insertionEligibilityFields = [
        "insertion_eligible",
        "can_insert",
        "insertion.eligible",
        "insertion_state.eligible",
        "eligibility.can_insert",
    ]

    init(json: WorkbenchJSON, serverNow: Date?) {
        id = json.firstText("conversation_id", "id")
        let created = json.date("created_at")
        let providedTitle = json.text("title").trimmingCharacters(in: .whitespacesAndNewlines)
        if providedTitle.isEmpty || providedTitle == "\u{65b0}\u{5bf9}\u{8bdd}" {
            title = L10n.text("Conversation · ") + WorkbenchFormatting.shortDate(created)
        } else {
            title = providedTitle
        }
        source = json.text("source")
        let state = json["state"]
        workspaceID = state.text("workspace_id")
        if workspaceID.isEmpty { workspaceID = json.strings("workspace_ids").first ?? "" }
        taskIDs = json.strings("task_ids")
        activeTaskID = state.text("active_task_id")
        activeThreadID = state.text("active_task_thread_id", fallback: "main")
        bindingRevision = state["binding_revision"].uint64Value
        tags = json.strings("tags")
        pinned = json.flag("pinned")
        archived = !json["archived_at"].isNull
        trashed = !json["trashed_at"].isNull
        terminated = !json["terminated_at"].isNull
        unattributed = json.flag("is_unattributed")
        inFlight = json.flag("in_flight")
        let statistics = json["statistics"]
        lastToolCallAt = statistics.date("last_tool_call_at")
        lastActivityAt = json.date("last_activity_at")
            ?? statistics.date("last_activity_at")
            ?? lastToolCallAt
        runningCount = Int(statistics.integer("running"))
        pendingCount = Int(statistics.integer("pending"))
        // WB04: process output is not a new user/model interaction. A live
        // execution is displayed independently and never extends the 120s dot.
        lastInteractionAt = json.date("last_interaction_at") ?? lastToolCallAt
        interactionExpiresAt = json.date("interaction_expires_at")
            ?? lastInteractionAt?.addingTimeInterval(120)
        recentlyActive = !terminated && !trashed && !archived && !unattributed && (json.optionalFlag("recently_active")
            ?? Self.isRecentlyActive(lastActivityAt: lastInteractionAt, serverNow: serverNow, inFlight: false))
        let explicitInsertionEligibility = json.firstField(Self.insertionEligibilityFields).boolValue
        if let explicitInsertionEligibility {
            insertionEligible = explicitInsertionEligibility
        } else if let serverNow, let lastToolCallAt, lastToolCallAt <= serverNow, !terminated, !trashed {
            // This is intentionally independent from the 120-second activity
            // indicator. Core still validates the action authoritatively.
            insertionEligible = serverNow.timeIntervalSince(lastToolCallAt) < 180
        } else {
            insertionEligible = nil
        }
        stopEligible = json.firstField([
            "stop_eligible",
            "can_stop",
            "insertion.can_stop",
            "eligibility.can_stop"
        ]).boolValue
        insertionEligibilityReason = json.firstField([
            "insertion_eligibility_reason",
            "insertion.reason",
            "insertion_state.reason",
            "eligibility.reason"
        ]).stringValue ?? ""
        raw = json
    }

    static func isRecentlyActive(lastActivityAt: Date?, serverNow: Date?, inFlight: Bool) -> Bool {
        guard let lastActivityAt, let serverNow, lastActivityAt <= serverNow else { return false }
        return serverNow.timeIntervalSince(lastActivityAt) < 120
    }

    /// Navigation identity is not a Runtime conversation ID.
    var navigationID: String { unattributed ? "unattributed" : id }

    mutating func advancePresentation(serverNow: Date) {
        if !terminated, !trashed, !archived, !unattributed, let expiry = interactionExpiresAt, let interaction = lastInteractionAt {
            recentlyActive = interaction <= serverNow && serverNow < expiry
        } else {
            recentlyActive = false
        }
        if let request = lastToolCallAt {
            insertionEligible = !terminated && !trashed && !unattributed
                && request <= serverNow && serverNow.timeIntervalSince(request) < 180
                && raw.firstField(Self.insertionEligibilityFields).boolValue != false
        }
    }

    var stateText: String {
        if terminated { return L10n.text("Terminated") }
        if trashed { return L10n.text("Trash") }
        if archived { return L10n.text("Archived") }
        if recentlyActive { return L10n.text("Recently active") }
        return source.isEmpty ? L10n.text("Historical conversation") : source
    }

    var metadataText: String {
        var values = [stateText]
        if pendingCount > 0 { values.append(L10n.format("%@ pending approval", String(describing: pendingCount))) }
        if let lastActivityAt { values.append(WorkbenchFormatting.relative(lastActivityAt)) }
        return values.joined(separator: " · ")
    }
}

struct WorkbenchWorkspaceGroup: Equatable, Identifiable, Sendable {
    let id: String
    var title: String
    var root: String
    var total: Int
    var recentCount: Int
    var shown: Int
    var mode: String
    var hasMore: Bool
    var historyCursor: String
    var historyReset: Bool
    var conversations: [WorkbenchConversation]

    init(json: WorkbenchJSON, serverNow: Date?) {
        id = json.text("workspace_id", fallback: "unassigned")
        title = json.text("title", fallback: L10n.text("Historical workspace"))
        root = json.text("root")
        total = Int(json.integer("total"))
        recentCount = Int(json.integer("recent_count"))
        shown = Int(json.integer("shown"))
        mode = json.text("mode", fallback: "auto")
        hasMore = json.flag("has_more")
        historyCursor = json.text("history_cursor")
        historyReset = json.flag("history_reset")
        conversations = json.values("conversations").map { WorkbenchConversation(json: $0, serverNow: serverNow) }
    }
}

struct WorkbenchSidebarPage: Equatable, Sendable {
    var serverNow: Date?
    var latestSequence: UInt64
    var total: Int
    var groups: [WorkbenchWorkspaceGroup]
    var selected: WorkbenchConversation?
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        serverNow = json.date("server_now")
        latestSequence = json.unsigned("latest_seq")
        total = Int(json.integer("total"))
        let capturedServerNow = serverNow
        groups = json.values("groups").map { WorkbenchWorkspaceGroup(json: $0, serverNow: capturedServerNow) }
        selected = json["selected"].isNull ? nil : WorkbenchConversation(json: json["selected"], serverNow: serverNow)
        raw = json
    }

    static let empty = WorkbenchSidebarPage(json: .object([
        "groups": .array([]),
        "latest_seq": .integer(0),
        "total": .integer(0)
    ]))
}
