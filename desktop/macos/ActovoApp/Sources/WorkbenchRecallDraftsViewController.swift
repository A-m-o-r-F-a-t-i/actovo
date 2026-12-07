import AppKit

@MainActor
final class WorkbenchRecallDraftsViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate {
    private let client: WorkbenchAPIClient
    private let table = NSTableView()
    private let path = NSTextField(string: "")
    private let titleField = NSTextField(string: "")
    private let editor = WorkbenchUI.scrollableText(editable: true)
    private let status = WorkbenchUI.label("", lines: 2)
    private let actions = WorkbenchUI.stack(.horizontal, spacing: 8)
    private var discard: NSButton?
    private var rows: [WorkbenchJSON] = []
    private var draft = WorkbenchJSON.null
    private var updatingSelection = false
    private var request: Task<Void, Never>?
    private var generation = 0

    init(client: WorkbenchAPIClient) {
        self.client = client
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { nil }
    deinit { request?.cancel() }

    override func loadView() {
        let root = NSView()
        table.addTableColumn(NSTableColumn(identifier: NSUserInterfaceItemIdentifier("draft")))
        table.headerView = nil
        table.rowHeight = 32
        table.dataSource = self
        table.delegate = self
        table.setAccessibilityLabel(L10n.text("Local drafts"))
        let list = NSScrollView()
        list.documentView = table
        list.hasVerticalScroller = true
        list.heightAnchor.constraint(equalToConstant: 110).isActive = true

        path.placeholderString = L10n.text("Entry path")
        path.setAccessibilityLabel(L10n.text("Entry path"))
        titleField.placeholderString = L10n.text("Title")
        titleField.setAccessibilityLabel(L10n.text("Title"))
        editor.1.setAccessibilityLabel(L10n.text("Draft text"))
        editor.0.setContentHuggingPriority(.defaultLow, for: .vertical)
        let buttons: [(String, Selector)] = [
            ("New draft", #selector(newDraft)), ("Save draft", #selector(saveDraft)),
            ("Submit to Recall", #selector(submitDraft)), ("Discard draft", #selector(discardDraft)),
        ]
        for (title, action) in buttons {
            actions.addArrangedSubview(WorkbenchUI.button(L10n.text(title), target: self, action: action))
        }
        discard = actions.arrangedSubviews.last as? NSButton
        discard?.isEnabled = false

        let stack = WorkbenchUI.stack(.vertical, spacing: 8)
        let views = [list as NSView, path, titleField, editor.0, actions, status]
        for item in views { stack.addArrangedSubview(item) }
        root.addSubview(stack)
        stack.pinEdges(to: root)
        for item in views {
            item.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        view = root
    }

    func show() {
        run { [weak self] in
            guard let self else { return }
            try await loadDrafts()
        }
    }

    func stop() {
        generation += 1
        request?.cancel()
        request = nil
        setBusy(false)
    }

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let entry = rows[row]["entry"]
        return WorkbenchUI.label(entry.text("title", fallback: entry.text("path")), font: .systemFont(ofSize: 14))
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !updatingSelection, rows.indices.contains(table.selectedRow) else { return }
        let id = rows[table.selectedRow].text("id")
        run { [weak self] in
            guard let self else { return }
            let result = try await client.get(try draftRoute(id))
            try Task.checkCancellation()
            presentDraft(result["draft"])
            status.stringValue = ""
        }
    }

    @objc private func newDraft() {
        table.deselectAll(nil)
        presentDraft(.null)
        status.stringValue = ""
        view.window?.makeFirstResponder(path)
    }

    @objc private func saveDraft() { persistDraft(submit: false) }
    @objc private func submitDraft() { persistDraft(submit: true) }

    private func persistDraft(submit: Bool) {
        var entry = draft["entry"].objectValue ?? [:]
        entry["path"] = .string(path.stringValue.trimmingCharacters(in: .whitespacesAndNewlines))
        entry["title"] = .string(titleField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines))
        entry["content"] = .string(editor.1.string)
        let body = WorkbenchJSON.object([
            "id": .string(draft.text("id")), "expected_local_revision": .integer(draft.integer("local_revision")),
            "entry": .object(entry),
        ])
        run { [weak self] in
            guard let self else { return }
            let saved = try await client.post("/v1/recall/drafts", body: body)
            try Task.checkCancellation()
            presentDraft(saved["draft"])
            status.stringValue = L10n.text("Local draft saved")
            if submit {
                let result = try await client.post(try draftRoute(draft.text("id")), body: draftAction("submit"))
                try Task.checkCancellation()
                status.stringValue = L10n.format("Submitted to Recall revision %@", String(result["draft"].integer("store_revision")))
                presentDraft(.null)
            }
            try await loadDrafts()
        }
    }

    @objc private func discardDraft() {
        let draftID = draft.text("id")
        let body = draftAction("discard")
        run { [weak self] in
            guard let self else { return }
            _ = try await client.post(try draftRoute(draftID), body: body)
            try Task.checkCancellation()
            presentDraft(.null)
            status.stringValue = ""
            try await loadDrafts()
        }
    }

    private func draftAction(_ action: String) -> WorkbenchJSON {
        .object(["action": .string(action), "expected_local_revision": .integer(draft.integer("local_revision"))])
    }

    private func draftRoute(_ id: String) throws -> String {
        "/v1/recall/drafts/" + (try client.encodedPathComponent(id))
    }

    private func presentDraft(_ value: WorkbenchJSON) {
        draft = value
        let entry = value["entry"]
        path.stringValue = entry.text("path")
        titleField.stringValue = entry.text("title")
        editor.1.string = entry.text("content")
    }

    private func loadDrafts() async throws {
        let response = try await client.get("/v1/recall/drafts")
        try Task.checkCancellation()
        rows = response.values("drafts")
        updatingSelection = true
        defer { updatingSelection = false }
        table.reloadData()
        if let index = rows.firstIndex(where: { $0.text("id") == draft.text("id") }) {
            table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
        } else {
            table.deselectAll(nil)
        }
    }

    private func run(_ operation: @escaping @MainActor () async throws -> Void) {
        stop()
        let current = generation
        setBusy(true)
        request = Task { [weak self] in
            guard let self else { return }
            defer { if generation == current { setBusy(false) } }
            do { try await operation() }
            catch { if !Task.isCancelled && generation == current { status.stringValue = error.localizedDescription } }
        }
    }

    private func setBusy(_ busy: Bool) {
        table.isEnabled = !busy
        path.isEnabled = !busy
        titleField.isEnabled = !busy
        editor.1.isEditable = !busy
        actions.arrangedSubviews.compactMap { $0 as? NSButton }.forEach { $0.isEnabled = !busy }
        discard?.isEnabled = !busy && draft.text("state") == "local_draft"
    }
}
