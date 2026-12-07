import AppKit

@MainActor
final class WorkbenchRecallHostActionsViewController: NSViewController {
    private let client: WorkbenchAPIClient
    private let kind = NSPopUpButton()
    private let path = NSTextField(string: "")
    private let recipient = NSTextField(string: "")
    private let digest = NSTextField(string: "")
    private let keyFile = NSTextField(string: "")
    private lazy var recovery = NSButton(checkboxWithTitle: L10n.text("Use a new authority ID"), target: nil, action: nil)
    private lazy var execute = WorkbenchUI.button("", target: self, action: #selector(runAction))
    private lazy var install = WorkbenchUI.button(L10n.text("Install on this device"), target: self, action: #selector(installRestore))
    private let result = WorkbenchUI.label("", lines: 4)
    private let identity = WorkbenchUI.label("", lines: 2)
    private var authority = WorkbenchJSON.null
    private var preview: [String: WorkbenchJSON]?
    private var request: Task<Void, Never>?
    private var generation = 0
    var didExport: (() -> Void)?

    init(client: WorkbenchAPIClient) {
        self.client = client
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { nil }
    deinit { request?.cancel() }

    override func loadView() {
        let root = NSView()
        let stack = WorkbenchUI.stack(.vertical, spacing: 8)
        kind.target = self
        kind.action = #selector(kindChanged)
        kind.setAccessibilityLabel(L10n.text("Backup and authority transfer"))
        for (field, label) in [(recipient, "age public recipient"), (digest, "Manifest SHA-256"), (keyFile, "Absolute path to age identity file")] {
            field.placeholderString = L10n.text(label)
            field.setAccessibilityLabel(L10n.text(label))
        }
        let buttons = WorkbenchUI.stack(.horizontal, spacing: 8)
        buttons.addArrangedSubview(execute)
        buttons.addArrangedSubview(install)
        identity.isSelectable = true
        result.isSelectable = true
        for item in [identity as NSView, kind, path, recipient, digest, keyFile, recovery, buttons, result] {
            stack.addArrangedSubview(item)
        }
        root.addSubview(stack)
        stack.pinEdges(to: root)
        for item in [identity as NSView, path, recipient, digest, keyFile, result] {
            item.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        view = root
        populateActions()
    }

    func setAuthority(_ value: WorkbenchJSON) {
        let modeChanged = value.text("connection") != authority.text("connection")
        authority = value
        guard isViewLoaded else { return }
        if modeChanged { populateActions() }
        let id = authority.text("authority_id")
        identity.stringValue = id.isEmpty ? "" : "Authority ID  \(id)\nEpoch  \(authority.integer("authority_epoch"))"
        updateControls()
    }

    func stop() {
        guard request != nil else { return }
        generation += 1
        request?.cancel()
        request = nil
        result.stringValue = ""
        updateControls()
    }

    private var isHost: Bool { authority.text("connection") == "host" }
    private var action: String { kind.selectedItem?.representedObject as? String ?? "import-transfer" }
    private var restores: Bool { action == "import-transfer" || action == "restore-backup" }

    private func populateActions() {
        let remembered = action
        kind.removeAllItems()
        let sources = [("import-transfer", "Import transfer snapshot"), ("restore-backup", "Restore encrypted backup")]
        let exports = [("backup", "Create encrypted backup"), ("freeze", "Freeze writes and export transfer snapshot")]
        for (id, title) in (isHost ? exports + sources : sources) {
            kind.addItem(withTitle: L10n.text(title))
            kind.lastItem?.representedObject = id
        }
        if let item = kind.itemArray.first(where: { ($0.representedObject as? String) == remembered }) {
            kind.select(item)
        }
        updateControls()
    }

    @objc private func kindChanged() {
        preview = nil
        result.stringValue = ""
        updateControls()
    }

    private func updateControls() {
        let busy = request != nil
        let backup = action == "backup"
        let encrypted = action == "restore-backup"
        let pathLabel = L10n.text(backup ? "Absolute backup directory" : encrypted ? "Absolute backup file path" : "Absolute transfer snapshot directory")
        path.placeholderString = pathLabel
        path.setAccessibilityLabel(pathLabel)
        path.isHidden = action == "freeze"
        recipient.isHidden = !backup
        digest.isHidden = !restores
        keyFile.isHidden = !encrypted
        recovery.isHidden = !encrypted
        execute.title = restores ? L10n.text("Verify and preview") : (kind.titleOfSelectedItem ?? "")
        execute.setAccessibilityLabel(execute.title)
        install.isHidden = isHost || !restores
        install.isEnabled = !busy && preview != nil
        for control in [kind as NSControl, path, recipient, digest, keyFile, recovery, execute] { control.isEnabled = !busy }
    }

    @objc private func runAction() { perform(installing: false) }
    @objc private func installRestore() { perform(installing: true) }

    private func perform(installing: Bool) {
        guard request == nil else { return }
        let action = self.action
        let previewing = restores && !installing
        let clean: (NSTextField) -> WorkbenchJSON = { .string($0.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)) }
        var body: [String: WorkbenchJSON] = ["action": .string(action)]
        switch action {
        case "backup":
            body["path"] = clean(path)
            body["recipient"] = clean(recipient)
        case "freeze":
            body["authority_id"] = .string(authority.text("authority_id"))
            body["authority_epoch"] = .integer(authority.integer("authority_epoch"))
        default:
            body["path"] = clean(path)
            body["manifest_sha256"] = clean(digest)
            if action == "restore-backup" {
                body["identity_file"] = clean(keyFile)
                body["new_authority"] = .bool(recovery.state == .on)
            }
        }
        if installing && body != preview {
            result.stringValue = L10n.text("Verify the current source first")
            return
        }
        preview = nil
        let source = body
        body["preview"] = .bool(previewing)
        let payload = WorkbenchJSON.object(body)
        let issued = generation
        result.stringValue = ""
        request = Task { [weak self] in
            guard let self else { return }
            defer {
                if generation == issued { request = nil; updateControls() }
            }
            do {
                let value = try await client.manageRecallHost(payload)
                try Task.checkCancellation()
                switch action {
                case "backup":
                    let backup = value["backup"]
                    result.stringValue = backup.text("backup_path") + "\nSHA-256  " + backup.text("manifest_sha256")
                    didExport?()
                case "freeze":
                    result.stringValue = value.text("snapshot_path") + "\nSHA-256  " + value["transfer"].text("manifest_sha256")
                    didExport?()
                default:
                    let snapshot = value["snapshot"]
                    if previewing { preview = source }
                    let label = L10n.text(previewing ? "Verified source" : "Installed. Set Recall mode to host and restart Core.")
                    result.stringValue = "\(label)\n\(snapshot.text("authority_device_name")) · \(snapshot.integer("store_revision"))\n\(snapshot.text("created_at"))"
                }
            } catch is CancellationError {
            } catch {
                if generation == issued { result.stringValue = error.localizedDescription }
            }
        }
        updateControls()
    }
}
