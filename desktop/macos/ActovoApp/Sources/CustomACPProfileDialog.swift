import AppKit

@MainActor
final class CustomACPProfileDialog: NSObject, NSWindowDelegate {
    struct Result {
        let name: String
        let command: String
        let arguments: [String]
        let deleteRequested: Bool
    }

    func show(existing: ACPProfileConfiguration?, name: String, parent: NSWindow?, onError: (String) -> Void) -> Result? {
        let editing = existing != nil
        let panel = NSPanel(
            contentRect: NSRect(x: 0, y: 0, width: 520, height: 252),
            styleMask: [.titled, .closable],
            backing: .buffered,
            defer: false
        )
        panel.title = L10n.text(editing ? "Edit custom ACP" : "Add custom ACP")
        panel.isReleasedWhenClosed = false

        let nameField = NSTextField(string: name)
        nameField.placeholderString = L10n.text("Agent name")
        let commandField = NSTextField(string: existing?.command ?? "")
        commandField.placeholderString = "/absolute/path/to/acp-adapter"
        let argsField = NSTextField(string: (try? ACPDesktopConfiguration.encodeArguments(existing?.args ?? [])) ?? "[]")
        argsField.placeholderString = "[]"

        let form = NSGridView(views: [
            [NSTextField(labelWithString: L10n.text("Name")), nameField],
            [NSTextField(labelWithString: L10n.text("Command")), commandField],
            [NSTextField(labelWithString: L10n.text("Args JSON")), argsField],
        ])
        form.rowSpacing = 10
        form.columnSpacing = 12
        form.column(at: 0).xPlacement = .leading
        form.column(at: 0).width = 72
        form.column(at: 1).xPlacement = .fill
        for field in [nameField, commandField, argsField] {
            field.widthAnchor.constraint(equalToConstant: 360).isActive = true
        }

        let confirmButton = NSButton(title: L10n.text(editing ? "Save" : "Add"), target: nil, action: nil)
        confirmButton.bezelStyle = .rounded
        confirmButton.keyEquivalent = "\r"
        let dialogCancelButton = NSButton(title: L10n.text("Cancel"), target: nil, action: nil)
        dialogCancelButton.bezelStyle = .rounded
        dialogCancelButton.keyEquivalent = "\u{1b}"
        let deleteButton = editing ? NSButton(title: L10n.text("Delete"), target: nil, action: nil) : nil
        deleteButton?.bezelStyle = .rounded

        let spacer = NSView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)
        spacer.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        let buttons = NSStackView()
        buttons.orientation = .horizontal
        buttons.alignment = .centerY
        buttons.spacing = 8
        if let deleteButton {
            buttons.addArrangedSubview(deleteButton)
        }
        buttons.addArrangedSubview(spacer)
        buttons.addArrangedSubview(dialogCancelButton)
        buttons.addArrangedSubview(confirmButton)

        form.translatesAutoresizingMaskIntoConstraints = false
        buttons.translatesAutoresizingMaskIntoConstraints = false
        guard let contentView = panel.contentView else { return nil }
        contentView.addSubview(form)
        contentView.addSubview(buttons)
        NSLayoutConstraint.activate([
            form.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 24),
            form.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 24),
            form.trailingAnchor.constraint(lessThanOrEqualTo: contentView.trailingAnchor, constant: -24),
            buttons.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 24),
            buttons.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -24),
            buttons.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -18),
        ])

        let deleteResponse = NSApplication.ModalResponse(rawValue: 1001)
        confirmButton.target = self
        confirmButton.action = #selector(confirmCustomACPDialog(_:))
        dialogCancelButton.target = self
        dialogCancelButton.action = #selector(cancelCustomACPDialog(_:))
        if let deleteButton {
            deleteButton.target = self
            deleteButton.action = #selector(deleteCustomACPDialog(_:))
        }
        panel.delegate = self

        if let parentWindow = parent {
            let parentFrame = parentWindow.frame
            let panelFrame = panel.frame
            panel.setFrameOrigin(NSPoint(
                x: parentFrame.midX - panelFrame.width / 2,
                y: parentFrame.midY - panelFrame.height / 2
            ))
        } else {
            panel.center()
        }
        panel.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        let response = NSApp.runModal(for: panel)
        panel.delegate = nil
        panel.orderOut(nil)

        if editing, response == deleteResponse {
            return Result(name: "", command: "", arguments: [], deleteRequested: true)
        }
        guard response == .OK else { return nil }

        let submittedName = nameField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !submittedName.isEmpty else {
            onError(L10n.text("Agent name cannot be empty."))
            return nil
        }
        let arguments: [String]
        do {
            arguments = try ACPDesktopConfiguration.decodeArguments(argsField.stringValue)
        } catch {
            onError(error.localizedDescription)
            return nil
        }
        return Result(
            name: submittedName,
            command: commandField.stringValue.trimmingCharacters(in: .whitespacesAndNewlines),
            arguments: arguments,
            deleteRequested: false
        )
    }

    @objc private func confirmCustomACPDialog(_ sender: Any?) {
        NSApp.stopModal(withCode: .OK)
    }

    @objc private func cancelCustomACPDialog(_ sender: Any?) {
        NSApp.stopModal(withCode: .cancel)
    }

    @objc private func deleteCustomACPDialog(_ sender: Any?) {
        NSApp.stopModal(withCode: NSApplication.ModalResponse(rawValue: 1001))
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        NSApp.stopModal(withCode: .cancel)
        return false
    }
}
