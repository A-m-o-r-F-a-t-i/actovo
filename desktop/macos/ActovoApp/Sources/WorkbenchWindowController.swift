import AppKit

@MainActor
final class WorkbenchWindowController: NSWindowController, NSWindowDelegate, NSToolbarDelegate {
    var onOpenSettings: (() -> Void)?
    var onOpenPermissions: (() -> Void)?
    var onOpenAgentProfiles: (() -> Void)?

    private let model: WorkbenchViewModel
    private let sidebar = WorkbenchSidebarViewController()
    private let timeline = WorkbenchTimelineViewController()
    private let detail = WorkbenchDetailViewController()
    private let devices: WorkbenchDevicesViewController
    private let rail = NSView()
    private let taskSurface: NSSplitViewController
    private var selectedInsertionID: String?
    private let fixtureMode: Bool
    private lazy var manager = WorkbenchManagementWindow(client: model.client)
    private lazy var settingsEditor = CoreSettingsWindowController(client: model.client)
    private lazy var policyEditor = WorkbenchPermissionEditor(client: model.client)

    init(fixtureMode: Bool = false, client: WorkbenchAPIClient = WorkbenchAPIClient()) {
        self.fixtureMode = fixtureMode
        model = WorkbenchViewModel(client: client, fixtureMode: fixtureMode)

        devices = WorkbenchDevicesViewController(client: client)
        let split = NSSplitViewController()
        taskSurface = split
        split.splitView.dividerStyle = .thin
        split.splitView.isVertical = true
        split.splitView.autosaveName = "WorkbenchSplitPositions"

        let sidebarItem = NSSplitViewItem(sidebarWithViewController: sidebar)
        sidebarItem.minimumThickness = 240
        sidebarItem.maximumThickness = 340
        sidebarItem.preferredThicknessFraction = 0.24
        sidebarItem.canCollapse = false

        let timelineItem = NSSplitViewItem(viewController: timeline)
        timelineItem.minimumThickness = 440
        timelineItem.canCollapse = false

        let detailItem = NSSplitViewItem(viewController: detail)
        detailItem.minimumThickness = 360
        detailItem.maximumThickness = 650
        detailItem.canCollapse = true

        split.addSplitViewItem(sidebarItem)
        split.addSplitViewItem(timelineItem)
        split.addSplitViewItem(detailItem)

        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 1280, height: 820),
            styleMask: [.titled, .closable, .resizable, .miniaturizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        window.title = "ACTOVO Workbench"
        window.subtitle = L10n.text("Task and execution center")
        window.minSize = NSSize(width: 960, height: 640)
        window.collectionBehavior.insert(.fullScreenPrimary)
        window.isReleasedWhenClosed = false
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .visible
        window.setFrameAutosaveName("AgentDockWorkbenchWindow")

        let toolbar = NSToolbar(identifier: "AgentDockWorkbenchToolbar")
        toolbar.delegate = nil
        toolbar.displayMode = .iconOnly
        toolbar.allowsUserCustomization = false
        toolbar.autosavesConfiguration = false
        window.toolbar = toolbar
        if #available(macOS 11.0, *) { window.toolbarStyle = .unified }

        super.init(window: window)
        window.delegate = self
        window.contentViewController = makeShell()
        toolbar.delegate = self
        wireActions()
        devices.onOpenLocalConversation = { [weak self] id in
            self?.openTasks()
            self?.model.selectConversation(id)
        }

        model.onChange = { [weak self] model in
            self?.render(model)
        }
        WorkbenchAppearance.shared.onChange = { [weak self] _ in
            self?.window?.contentView?.needsDisplay = true
            self?.render(self?.model)
        }
        WorkbenchAppearance.shared.apply()
        render(model)
    }

    required init?(coder: NSCoder) { nil }

    func present() {
        guard let window else { return }
        model.start()
        showWindow(nil)
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func refresh() { model.refresh() }
    func presentTask(_ id: String) { present(); manager.presentTask(id) }

    func capturePNG(to url: URL) throws {
        guard let content = window?.contentView else {
            throw WorkbenchScreenshotError.missingWindow
        }
        window?.setFrame(NSRect(x: 0, y: 0, width: 1320, height: 820), display: true)
        content.layoutSubtreeIfNeeded()
        window?.displayIfNeeded()
        guard let representation = content.bitmapImageRepForCachingDisplay(in: content.bounds) else {
            throw WorkbenchScreenshotError.captureFailed
        }
        content.cacheDisplay(in: content.bounds, to: representation)
        guard let data = representation.representation(using: .png, properties: [:]) else {
            throw WorkbenchScreenshotError.encodingFailed
        }
        try data.write(to: url, options: .atomic)
    }

    func windowWillClose(_ notification: Notification) {
        model.stop()
        devices.stop()
        manager.close()
        policyEditor.close()
    }

    func toolbarAllowedItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] {
        [.refresh, .manager, .policy, .theme, .settings, .permissions, .flexibleSpace]
    }

    func toolbarDefaultItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] {
        [.refresh, .manager, .policy, .flexibleSpace, .permissions, .theme, .settings]
    }

    func toolbar(
        _ toolbar: NSToolbar,
        itemForItemIdentifier itemIdentifier: NSToolbarItem.Identifier,
        willBeInsertedIntoToolbar flag: Bool
    ) -> NSToolbarItem? {
        let item = NSToolbarItem(itemIdentifier: itemIdentifier)
        switch itemIdentifier {
        case .refresh:
            item.label = L10n.text("Refresh")
            item.paletteLabel = L10n.text("Refresh")
            item.toolTip = L10n.text("Refresh from AgentDock Core")
            item.image = NSImage(systemSymbolName: "arrow.clockwise", accessibilityDescription: L10n.text("Refresh"))
            item.target = self
            item.action = #selector(refreshToolbar(_:))
        case .manager:
            item.label = L10n.text("Management center")
            item.image = NSImage(systemSymbolName: "list.bullet.rectangle", accessibilityDescription: L10n.text("Management center"))
            item.target = self
            item.action = #selector(openManager)
        case .policy:
            item.label = L10n.text("Permission settings")
            item.image = NSImage(systemSymbolName: "slider.horizontal.3", accessibilityDescription: L10n.text("Permission settings"))
            item.target = self
            item.action = #selector(openPolicy)
        case .theme:
            item.label = L10n.text("Theme")
            item.paletteLabel = L10n.text("Theme")
            item.toolTip = L10n.text("Switch between system, light and dark themes")
            item.image = NSImage(systemSymbolName: "circle.lefthalf.filled", accessibilityDescription: L10n.text("Theme"))
            item.target = self
            item.action = #selector(cycleTheme(_:))
        case .settings:
            item.label = L10n.text("Settings")
            item.paletteLabel = L10n.text("Settings")
            item.toolTip = L10n.text("Open AgentDock settings")
            item.image = NSImage(systemSymbolName: "gearshape", accessibilityDescription: L10n.text("Settings"))
            item.target = self
            item.action = #selector(openSettings(_:))
        case .permissions:
            item.label = L10n.text("System permissions")
            item.paletteLabel = L10n.text("System permissions")
            item.toolTip = L10n.text("Check macOS system permissions")
            item.image = NSImage(systemSymbolName: "lock.shield", accessibilityDescription: L10n.text("System permissions"))
            item.target = self
            item.action = #selector(openPermissions(_:))
        default:
            return nil
        }
        return item
    }

    private func wireActions() {
        sidebar.onSearch = { [weak self] in self?.model.setSearchText($0) }
        sidebar.onViewChanged = { [weak self] in self?.model.setListView($0) }
        sidebar.onConversationSelected = { [weak self] id in
            self?.selectedInsertionID = nil
            self?.model.selectConversation(id)
        }
        sidebar.onLoadMore = { [weak self] in self?.model.loadMoreWorkspace($0) }
        sidebar.onHistory = { [weak self] in self?.manager.present(.conversations) }
        sidebar.onAddWorkspace = { [weak self] in self?.manager.present(.workspaces) }
        detail.onReadPayload = { [weak self] source, restart in self?.model.loadPayload(source: source, restart: restart) }
        detail.onOpenPolicy = { [weak self] in self?.openPolicy() }

        timeline.onCallSelected = { [weak self] id in
            self?.selectedInsertionID = nil
            self?.model.selectCall(id)
        }
        timeline.onInsertionSelected = { [weak self] insertion in
            guard let self else { return }
            selectedInsertionID = insertion.id
            detail.render(model, selectedInsertion: insertion)
            timeline.render(model, selectedInsertionID: insertion.id)
        }
        timeline.onSendInsertion = { [weak self] in
            self?.selectedInsertionID = nil
            self?.model.submitInsertion($0)
        }
        timeline.onLoadOlder = { [weak self] in self?.model.loadOlderCalls() }

        detail.onChildCalls = { [weak self] id in self?.manager.present(.calls, parentCallID: id) }
        detail.onStopCall = { [weak self] in self?.model.stopSelectedCall() }
        detail.onApprovalDecision = { [weak self] approved in
            self?.model.decideSelectedApproval(approve: approved)
        }
        detail.onConversationAction = { [weak self] action in self?.handleConversationAction(action) }
        detail.onPermissionMode = { [weak self] mode in self?.applyPermissionMode(mode) }
        detail.onInsertionAction = { [weak self] id, action in
            self?.model.insertionAction(id, action: action)
        }
    }

    private func render(_ model: WorkbenchViewModel?) {
        guard let model else { return }
        if let selectedInsertionID,
           !model.snapshot.insertions.items.contains(where: { $0.id == selectedInsertionID }) {
            self.selectedInsertionID = nil
        }
        let selectedInsertion = self.selectedInsertionID.flatMap { id in
            model.snapshot.insertions.items.first(where: { $0.id == id })
        }
        sidebar.render(model)
        timeline.render(model, selectedInsertionID: selectedInsertion?.id)
        detail.render(model, selectedInsertion: selectedInsertion)
        window?.subtitle = model.snapshot.stale ? L10n.text("Offline snapshot") : model.snapshot.message
    }

    private func handleConversationAction(_ action: String) {
        guard let conversation = model.snapshot.selectedConversation else { return }
        switch action {
        case "rename":
            guard let value = prompt(
                title: L10n.text("Rename conversation"),
                message: L10n.text("The name changes only the display title, not the Conversation ID."),
                fields: [(L10n.text("Name"), conversation.title)]
            )?.first, !value.isEmpty else { return }
            model.manageSelectedConversation(action: "rename", title: value)
        case "tags":
            let current = conversation.tags.joined(separator: ", ")
            guard let raw = prompt(
                title: L10n.text("Edit tags"),
                message: L10n.text("Separate tags with commas. Core normalizes and validates them after submission."),
                fields: [(L10n.text("Tags"), current)]
            )?.first else { return }
            let tags = raw.split(separator: ",").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
            model.manageSelectedConversation(action: "tags", tags: tags)
        case "toggle_pin":
            model.manageSelectedConversation(action: conversation.pinned ? "unpin" : "pin")
        case "archive", "unarchive", "trash", "restore":
            if action == "trash", !confirm(title: L10n.text("Move to Trash?"), message: L10n.text("The conversation can be restored from Trash."), destructive: true) { return }
            model.manageSelectedConversation(action: action)
        case "delete":
            guard confirm(
                title: L10n.text("Permanently delete this conversation?"),
                message: L10n.text("This cannot be undone. Core still enforces retention and ownership checks."),
                destructive: true,
                confirmTitle: L10n.text("Permanently delete")
            ) else { return }
            model.manageSelectedConversation(action: "delete", confirmPermanent: true)
        case "link_task":
            guard let taskID = prompt(
                title: L10n.text("Link task"),
                message: L10n.text("Enter an existing Task ID."),
                fields: [("Task ID", conversation.activeTaskID)]
            )?.first, !taskID.isEmpty else { return }
            model.linkSelectedConversation(to: taskID)
        case "current_task":
            guard let values = prompt(
                title: L10n.text("Set current task"),
                message: L10n.text("This binding determines the task and thread inherited by subsequent calls."),
                fields: [("Task ID", conversation.activeTaskID), ("Thread ID", conversation.activeThreadID)]
            ), values.count == 2, !values[0].isEmpty else { return }
            model.setSelectedCurrentTask(taskID: values[0], threadID: values[1])
        case "terminate":
            guard confirm(
                title: L10n.text("Terminate this conversation?"),
                message: L10n.text("Core will reject new business calls. This button does not mark already running operations as stopped."),
                destructive: true,
                confirmTitle: L10n.text("Terminate")
            ) else { return }
            model.setConversationTerminated(true)
        case "resume":
            model.setConversationTerminated(false)
        default:
            break
        }
    }

    private func applyPermissionMode(_ mode: String) {
        model.updatePermissionMode(mode)
    }

    private func prompt(title: String, message: String, fields: [(String, String)]) -> [String]? {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = message
        alert.alertStyle = .informational
        alert.addButton(withTitle: L10n.text("OK"))
        alert.addButton(withTitle: L10n.text("Cancel"))

        let stack = NSStackView()
        stack.orientation = .vertical
        stack.spacing = 8
        stack.alignment = .leading
        var controls = [NSTextField]()
        for field in fields {
            let label = WorkbenchUI.label(field.0, font: .systemFont(ofSize: 11, weight: .medium))
            let control = NSTextField(string: field.1)
            control.widthAnchor.constraint(equalToConstant: 360).isActive = true
            control.setAccessibilityLabel(field.0)
            stack.addArrangedSubview(label)
            stack.addArrangedSubview(control)
            controls.append(control)
        }
        alert.accessoryView = stack
        guard alert.runModal() == .alertFirstButtonReturn else { return nil }
        return controls.map { $0.stringValue.trimmingCharacters(in: .whitespacesAndNewlines) }
    }

    private func confirm(
        title: String,
        message: String,
        destructive: Bool,
        confirmTitle: String = L10n.text("Continue")
    ) -> Bool {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = message
        alert.alertStyle = destructive ? .warning : .informational
        alert.addButton(withTitle: confirmTitle)
        alert.addButton(withTitle: L10n.text("Cancel"))
        return alert.runModal() == .alertFirstButtonReturn
    }

    private func makeShell() -> NSViewController {
        let shell = NSViewController()
        shell.view = NSView()
        shell.addChild(taskSurface)
        shell.addChild(devices)
        rail.enableLayerBackground(WorkbenchPalette.railBackground)
        let logo = WorkbenchUI.label("i", font: .systemFont(ofSize: 28, weight: .bold))
        logo.alignment = .center
        logo.setAccessibilityLabel("ACTOVO")
        let top = WorkbenchUI.stack(.vertical, spacing: 4)
        top.addArrangedSubview(logo)
        top.addArrangedSubview(railButton("list.bullet.rectangle", title: L10n.text("Tasks"), action: #selector(openTasks)))
        top.addArrangedSubview(railButton("square.stack.3d.up", title: L10n.text("Extensions"), action: #selector(openManager)))
        top.addArrangedSubview(railButton("point.3.connected.trianglepath.dotted", title: L10n.text("Devices and Recall"), action: #selector(openDevices)))
        let bottom = railButton("gearshape", title: L10n.text("Settings"), action: #selector(openCoreSettings))
        rail.addSubview(top)
        rail.addSubview(bottom)
        top.translatesAutoresizingMaskIntoConstraints = false
        bottom.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            top.leadingAnchor.constraint(equalTo: rail.leadingAnchor, constant: 8),
            top.topAnchor.constraint(equalTo: rail.safeAreaLayoutGuide.topAnchor, constant: 8),
            bottom.leadingAnchor.constraint(equalTo: rail.leadingAnchor, constant: 8),
            bottom.bottomAnchor.constraint(equalTo: rail.bottomAnchor, constant: -8),
            rail.widthAnchor.constraint(equalToConstant: 56)
        ])
        let surface = NSView()
        let columns = WorkbenchUI.stack(.horizontal, spacing: 0)
        columns.addArrangedSubview(rail)
        columns.addArrangedSubview(surface)
        shell.view.addSubview(columns)
        columns.pinEdges(to: shell.view)
        rail.heightAnchor.constraint(equalTo: columns.heightAnchor).isActive = true
        surface.heightAnchor.constraint(equalTo: columns.heightAnchor).isActive = true
        for page in [taskSurface.view, devices.view] {
            surface.addSubview(page)
            page.pinEdges(to: surface)
        }
        devices.view.isHidden = true
        return shell
    }

    private func railButton(_ symbol: String, title: String, action: Selector) -> NSButton {
        let button = WorkbenchUI.button(title, target: self, action: action)
        if let image = NSImage(systemSymbolName: symbol, accessibilityDescription: title) {
            button.image = image
            button.imagePosition = .imageOnly
        }
        button.toolTip = title
        button.setAccessibilityLabel(title)
        button.widthAnchor.constraint(equalToConstant: 40).isActive = true
        button.heightAnchor.constraint(equalToConstant: 40).isActive = true
        return button
    }

    @objc private func openTasks() {
        devices.stop()
        devices.view.isHidden = true
        taskSurface.view.isHidden = false
    }

    @objc private func openDevices() {
        taskSurface.view.isHidden = true
        devices.view.isHidden = false
        devices.show()
    }

    @objc private func openCoreSettings() { settingsEditor.present() }
    @objc private func openManager() {
        manager.onAgentProfiles = onOpenAgentProfiles
        manager.presentExtensions()
    }
    @objc private func openPolicy() {
        policyEditor.present(workspaceID: model.snapshot.selectedConversation?.workspaceID ?? "")
    }
    @objc private func refreshToolbar(_ sender: Any?) { model.refresh() }
    @objc private func cycleTheme(_ sender: Any?) { WorkbenchAppearance.shared.cycle() }
    @objc private func openSettings(_ sender: Any?) { onOpenSettings?() }
    @objc private func openPermissions(_ sender: Any?) { onOpenPermissions?() }
}

private extension NSToolbarItem.Identifier {
    static let refresh = NSToolbarItem.Identifier("workbench.refresh")
    static let manager = NSToolbarItem.Identifier("workbench.manager")
    static let policy = NSToolbarItem.Identifier("workbench.policy")
    static let theme = NSToolbarItem.Identifier("workbench.theme")
    static let settings = NSToolbarItem.Identifier("workbench.settings")
    static let permissions = NSToolbarItem.Identifier("workbench.permissions")
}

enum WorkbenchScreenshotError: LocalizedError {
    case missingWindow
    case captureFailed
    case encodingFailed

    var errorDescription: String? {
        switch self {
        case .missingWindow: return "Workbench window is unavailable."
        case .captureFailed: return "Could not allocate a bitmap for the Workbench window."
        case .encodingFailed: return "Could not encode the Workbench screenshot as PNG."
        }
    }
}
