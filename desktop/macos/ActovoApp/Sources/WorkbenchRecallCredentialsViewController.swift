import AppKit

@MainActor
final class WorkbenchRecallCredentialsViewController: NSViewController {
    private let client: WorkbenchAPIClient
    private let accounts = NSPopUpButton()
    private let clientIDField = NSTextField(string: "")
    private let scopes = NSTextField(string: "read")
    private let taskSources = NSTextField(string: "")
    private let expires = NSTextField(string: "")
    private let answer = WorkbenchUI.label("", lines: 3)
    private let access = WorkbenchUI.label("", lines: 6)
    private let actions = WorkbenchUI.stack(.horizontal, spacing: 8)
    private var revision = ""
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
        let stack = WorkbenchUI.stack(.vertical, spacing: 8)
        accounts.setAccessibilityLabel(L10n.text("Recall clients"))
        for (control, label) in [(clientIDField, "New client ID"), (scopes, "Credential scopes, comma-separated"),
                                 (taskSources, "Task source IDs, comma-separated"), (expires, "Expiration in RFC 3339 (optional)")] {
            control.placeholderString = L10n.text(label)
            control.setAccessibilityLabel(L10n.text(label))
        }
        let definitions: [(String, Selector)] = [
            ("Create credential", #selector(create)), ("Rotate selected key", #selector(rotateCredential)),
            ("Revoke selected credential", #selector(revoke)), ("Refresh", #selector(refresh)),
        ]
        for (title, action) in definitions {
            actions.addArrangedSubview(WorkbenchUI.button(L10n.text(title), target: self, action: action))
        }
        answer.isSelectable = true
        access.isSelectable = true
        for item in [accounts as NSView, clientIDField, scopes, taskSources, expires, actions, answer, access] {
            stack.addArrangedSubview(item)
            item.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        root.addSubview(stack)
        stack.pinEdges(to: root)
        view = root
    }

    func show() { refresh() }

    func stop() {
        generation += 1
        request?.cancel()
        request = nil
        answer.stringValue = ""
        setBusy(false)
    }

    @objc private func refresh() { requestCredentials(nil) }
    @objc private func create() { change("create") }
    @objc private func rotateCredential() { change("rotate") }
    @objc private func revoke() { change("revoke") }

    private func change(_ action: String) {
        let create = action == "create"
        let id = create ? clientIDField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines) : (accounts.selectedItem?.representedObject as? String ?? "")
        guard !id.isEmpty, !revision.isEmpty else {
            answer.stringValue = L10n.text("Enter a client ID or select an existing credential")
            return
        }
        var body: [String: WorkbenchJSON] = ["action": .string(action), "id": .string(id), "expected_revision": .string(revision)]
        if create {
            let values: (String) -> WorkbenchJSON = { text in
                let fields = text.split(whereSeparator: { $0 == "," || $0 == "，" }).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                return .array(fields.filter { !$0.isEmpty }.map(WorkbenchJSON.string))
            }
            body["scopes"] = values(scopes.stringValue)
            body["task_sources"] = values(taskSources.stringValue)
            body["expires_at"] = .string(expires.stringValue.trimmingCharacters(in: .whitespacesAndNewlines))
        }
        requestCredentials(.object(body))
    }

    private func requestCredentials(_ body: WorkbenchJSON?) {
        guard request == nil else { return }
        let issued = generation
        answer.stringValue = ""
        setBusy(true)
        request = Task { [weak self] in
            guard let self else { return }
            defer { if generation == issued { request = nil; setBusy(false) } }
            do {
                let route = "/v1/recall/credentials"
                let result: WorkbenchJSON
                if let body { result = try await client.post(route, body: body) }
                else { result = try await client.get(route) }
                try Task.checkCancellation()
                present(result)
                if let token = result.optionalText("token") { answer.stringValue = L10n.text("Client key") + "\n" + token }
                else if body?.text("action") == "revoke" { answer.stringValue = L10n.text("Credential revoked") }
            } catch is CancellationError {
            } catch {
                if generation == issued { answer.stringValue = error.localizedDescription }
            }
        }
    }

    private func present(_ result: WorkbenchJSON) {
        revision = result.text("revision")
        let previous = accounts.selectedItem?.representedObject as? String
        accounts.removeAllItems()
        for item in result["credentials"].arrayValue ?? [] {
            let id = item.text("id")
            let granted = (item["scopes"].arrayValue ?? []).compactMap(\.stringValue).joined(separator: ", ")
            accounts.addItem(withTitle: "\(id) · \(granted)")
            accounts.lastItem?.representedObject = id
        }
        if let item = accounts.itemArray.first(where: { ($0.representedObject as? String) == previous }) { accounts.select(item) }
        if let recent = result["recent_access"].arrayValue {
            access.stringValue = recent.prefix(6).map {
                "\($0.text("credential_id")) · \($0.text("scope")) · HTTP \($0.integer("status")) · \($0.integer("elapsed_ms")) ms"
            }.joined(separator: "\n")
        } else { access.stringValue = "" }
    }

    private func setBusy(_ busy: Bool) {
        for control in [accounts as NSControl, clientIDField, scopes, taskSources, expires] { control.isEnabled = !busy }
        actions.arrangedSubviews.compactMap { $0 as? NSButton }.forEach { $0.isEnabled = !busy }
    }
}
