import AppKit

@MainActor
final class CoreSettingsWindowController: NSWindowController {
    private let client: WorkbenchAPIClient
    private let text = NSTextView()
    private let location = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let message = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private var revision = ""
    private var request: Task<Void, Never>?
    private lazy var save = WorkbenchUI.button(L10n.text("Save changes"), target: self, action: #selector(write))
    private lazy var reload = WorkbenchUI.button(L10n.text("Reload"), target: self, action: #selector(read))

    init(client: WorkbenchAPIClient) {
        self.client = client
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 840, height: 620),
                              styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.title = L10n.text("Core configuration")
        window.minSize = NSSize(width: 600, height: 430)
        super.init(window: window)
        configure(window)
    }

    required init?(coder: NSCoder) { nil }

    private func configure(_ window: NSWindow) {
        let root = NSView()
        root.enableLayerBackground(WorkbenchPalette.windowBackground)
        let stack = WorkbenchUI.stack(.vertical, spacing: 12)
        stack.addArrangedSubview(location)
        text.isRichText = false
        text.isAutomaticQuoteSubstitutionEnabled = false
        text.isAutomaticDashSubstitutionEnabled = false
        text.isAutomaticTextReplacementEnabled = false
        text.isVerticallyResizable = true
        text.autoresizingMask = [.width]
        text.textContainer?.widthTracksTextView = true
        text.textContainerInset = NSSize(width: 12, height: 12)
        text.font = .monospacedSystemFont(ofSize: 13, weight: .regular)
        text.setAccessibilityLabel(L10n.text("TOML configuration"))
        let scroll = NSScrollView()
        scroll.borderType = .bezelBorder
        scroll.hasVerticalScroller = true
        scroll.documentView = text
        stack.addArrangedSubview(scroll)
        let controls = WorkbenchUI.stack(.horizontal, spacing: 8)
        controls.addArrangedSubview(message)
        controls.addArrangedSubview(NSView())
        controls.addArrangedSubview(reload)
        controls.addArrangedSubview(save)
        stack.addArrangedSubview(controls)
        root.addSubview(stack)
        stack.pinEdges(to: root, insets: NSEdgeInsets(top: 24, left: 24, bottom: 24, right: 24))
        for item in [location as NSView, scroll, controls] {
            item.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        scroll.heightAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
        scroll.setContentHuggingPriority(.defaultLow, for: .vertical)
        window.contentView = root
        save.isEnabled = false
    }

    func present() {
        if window?.isVisible != true { read() }
        showWindow(nil)
        window?.makeKeyAndOrderFront(nil)
    }

    @objc private func read() { load(writing: false) }
    @objc private func write() { load(writing: true) }

    private func load(writing: Bool) {
        guard request == nil else { return }
        reload.isEnabled = false
        save.isEnabled = false
        text.isEditable = false
        request = Task { [weak self] in
            guard let self else { return }
            defer {
                request = nil
                reload.isEnabled = true
                save.isEnabled = !revision.isEmpty
                text.isEditable = true
            }
            do {
                let response: WorkbenchJSON
                if writing {
                    response = try await client.put("/v1/config", body: .object([
                        "expected_revision": .string(revision), "toml": .string(text.string)
                    ]))
                } else {
                    response = try await client.get("/v1/config")
                }
                revision = response.text("revision")
                location.stringValue = response.text("path")
                text.string = response.text("toml")
                message.stringValue = writing ? L10n.text("Saved. Peer settings are active.") : ""
            } catch {
                message.stringValue = error.localizedDescription
            }
        }
    }
}
