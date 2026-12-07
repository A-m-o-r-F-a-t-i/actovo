import Foundation

struct WorkbenchOverview: Equatable, Sendable {
    var schemaVersion: Int
    var serverNow: Date?
    var permissionMode: String
    var policyRevision: UInt64
    var running: Int
    var pending: Int
    var unknown: Int
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        let statistics = json["statistics"]
        schemaVersion = Int(json.integer("schema_version"))
        serverNow = json.date("server_now")
        permissionMode = json.text("permission_mode", fallback: "unknown")
        policyRevision = json.unsigned("policy_revision")
        running = Int(statistics.integer("running"))
        pending = Int(statistics.integer("pending"))
        unknown = Int(statistics.integer("unknown"))
        raw = json
    }
}

struct WorkbenchSnapshot: Equatable, Sendable {
    var overview: WorkbenchOverview?
    var sidebar: WorkbenchSidebarPage = .empty
    var selectedConversation: WorkbenchConversation?
    var calls: WorkbenchCallPage = .empty
    var selectedCall: WorkbenchCall?
    var task: WorkbenchTaskSummary?
    var permission: WorkbenchPermissionState?
    var insertions: WorkbenchInsertionPage = .empty
    var stale: Bool = false
    var message: String = ""
    var lastLoadedAt: Date?

    static func fixture() -> WorkbenchSnapshot {
        let server = Date(timeIntervalSince1970: 1_800_000_000)
        let workspace = WorkbenchWorkspaceGroup(
            id: "wsp_fixture",
            title: "ACTOVO Workbench",
            root: "~/AgentDock/workbench",
            total: 3,
            recentCount: 2,
            shown: 3,
            mode: "history",
            hasMore: false,
            historyCursor: "fixture",
            historyReset: false,
            conversations: [
                WorkbenchConversation.fixture(id: "conv_active", title: L10n.text("Native macOS Workbench parity"), state: "running", pinned: true, active: true, server: server),
                WorkbenchConversation.fixture(id: "conv_permissions", title: L10n.text("Permission settings and fresh-install defaults"), state: "pending", pinned: false, active: true, server: server),
                WorkbenchConversation.fixture(id: "conv_history", title: L10n.text("Installation speed and fallback version optimization"), state: "completed", pinned: false, active: false, server: server)
            ]
        )
        let sidebarJSON: WorkbenchJSON = .object([
            "server_now": .string(WorkbenchFormatting.iso(server)),
            "latest_seq": .integer(42),
            "total": .integer(3),
            "groups": .array([])
        ])
        var sidebar = WorkbenchSidebarPage(json: sidebarJSON)
        sidebar.groups = [workspace]
        sidebar.selected = workspace.conversations[0]
        let calls = [
            WorkbenchCall.fixture(id: "call_1", title: L10n.text("Read the complete task and interface contract"), tool: "files.read", status: "succeeded", sequence: 40, output: L10n.text("Read three complete documents and fixed the file-ownership boundaries.")),
            WorkbenchCall.fixture(id: "call_2", title: L10n.text("Build the native three-pane window"), tool: "file_edit", status: "running", sequence: 41, output: "AppKit navigation, timeline and detail panes"),
            WorkbenchCall.fixture(id: "call_3", title: L10n.text("Verify candidate package"), tool: "github.actions", status: "pending_approval", sequence: 42, output: L10n.text("Awaiting native architecture verification in Actions"))
        ]
        let callPageJSON: WorkbenchJSON = .object(["calls": .array([])])
        var page = WorkbenchCallPage(json: callPageJSON)
        page.calls = calls
        page.latestSequence = 42
        let permission = WorkbenchPermissionState(json: .object([
            "effective": .object([
                "mode": .string("full"),
                "scope": .string("workspace"),
                "scope_id": .string("wsp_fixture"),
                "revision": .integer(7),
                "custom_settings_enabled": .bool(false),
                "settings": .object([:])
            ])
        ]))
        let insertion = WorkbenchInsertion(json: .object([
            "insertion_id": .string("ins_fixture"),
            "submission_id": .string("macos-fixture"),
            "text": .string(L10n.text("Continue and retain actual Intel and Apple Silicon architecture evidence in Actions.")),
            "status": .string("queued"),
            "receipt_state": .string("pending"),
            "attempts": .integer(1),
            "created_at": .string("2027-01-15T08:00:30Z"),
            "expires_at": .string("2027-01-15T08:05:30Z")
        ]))
        var insertionPage = WorkbenchInsertionPage.empty
        insertionPage.items = [insertion]
        insertionPage.serverNow = server
        return WorkbenchSnapshot(
            overview: nil,
            sidebar: sidebar,
            selectedConversation: workspace.conversations[0],
            calls: page,
            selectedCall: calls[1],
            task: WorkbenchTaskSummary.fixture(),
            permission: permission,
            insertions: insertionPage,
            stale: false,
            message: L10n.text("Connected · 2 active conversations"),
            lastLoadedAt: server
        )
    }
}

private extension WorkbenchConversation {
    static func fixture(id: String, title: String, state: String, pinned: Bool, active: Bool, server: Date) -> WorkbenchConversation {
        let activity = active ? server.addingTimeInterval(-45) : server.addingTimeInterval(-7200)
        return WorkbenchConversation(json: .object([
            "conversation_id": .string(id),
            "title": .string(title),
            "source": .string("ChatGPT"),
            "pinned": .bool(pinned),
            "in_flight": .bool(state == "running"),
            "last_activity_at": .string(WorkbenchFormatting.iso(activity)),
            "state": .object([
                "workspace_id": .string("wsp_fixture"),
                "active_task_id": .string("tsk_fixture"),
                "active_task_thread_id": .string("main"),
                "binding_revision": .integer(3)
            ]),
            "statistics": .object(["running": .integer(state == "running" ? 1 : 0), "pending": .integer(state == "pending" ? 1 : 0)])
        ]), serverNow: server)
    }
}

private extension WorkbenchWorkspaceGroup {
    init(id: String, title: String, root: String, total: Int, recentCount: Int, shown: Int, mode: String, hasMore: Bool, historyCursor: String, historyReset: Bool, conversations: [WorkbenchConversation]) {
        self.id = id
        self.title = title
        self.root = root
        self.total = total
        self.recentCount = recentCount
        self.shown = shown
        self.mode = mode
        self.hasMore = hasMore
        self.historyCursor = historyCursor
        self.historyReset = historyReset
        self.conversations = conversations
    }
}

private extension WorkbenchCall {
    static func fixture(id: String, title: String, tool: String, status: String, sequence: Int64, output: String) -> WorkbenchCall {
        WorkbenchCall(json: .object([
            "call_id": .string(id),
            "conversation_id": .string("conv_active"),
            "display_title": .string(title),
            "tool_name": .string(tool),
            "status": .string(status),
            "updated_seq": .integer(sequence),
            "created_at": .string("2027-01-15T08:00:00Z"),
            "request": .object(["text": .string(L10n.format("Execute: %@", String(describing: title)))]),
            "response": .object(["text": .string(output)]),
            "output_preview": .string(output),
            "rpc_elapsed_ms": .integer(status == "running" ? 1834 : 842)
        ]))
    }
}

private extension WorkbenchTaskSummary {
    static func fixture() -> WorkbenchTaskSummary {
        WorkbenchTaskSummary(json: .object([
            "task": .object([
                "task_id": .string("tsk_fixture"),
                "title": .string(L10n.text("WB06 native macOS Workbench parity")),
                "status": .string("active"),
                "summary": .string(L10n.text("Retain Swift/AppKit and align with the Windows task and execution center using the Core Runtime API.")),
                "steps": .array([
                    .object(["title": .string(L10n.text("Feature matrix and interface contract")), "status": .string("completed")]),
                    .object(["title": .string(L10n.text("Native window and data client")), "status": .string("running")]),
                    .object(["title": .string(L10n.text("Native verification in Actions")), "status": .string("pending")])
                ]),
                "conditions": .array([.object(["text": .string(L10n.text("Native three-pane AppKit interface"))]), .object(["text": .string(L10n.text("Actual Intel and Apple Silicon Actions evidence"))])])
            ])
        ]))
    }
}
