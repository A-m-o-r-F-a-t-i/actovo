import AppKit
import Foundation

@MainActor
final class FirstRunSetup: NSObject {
    private struct Inspection: Decodable {
        struct Category: Decodable {
            let id: String
            let selectedByDefault: Bool
            let files: Int
            let bytes: Int64
        }
        let sourceProduct: String
        let source: String
        let destination: String
        let categories: [Category]
        let activeWrites: Bool
    }

    private struct Selection: Encodable, Sendable {
        var categories: [String]
        var artifacts: [String]
    }

    private struct Report: Decodable {
        let committed: Bool
        let imported: [String: Int]
        let requiresReview: [String]?
    }

    private static let completedKey = "ACTOVOFirstRunCompleted"
    private let paths: AppPaths
    private var artifactRoot: URL?
    private var artifacts: [String] = []

    init(paths: AppPaths) {
        self.paths = paths
    }

    func prepare(interactive: Bool) async -> Bool {
        let defaults = UserDefaults.standard
        if defaults.bool(forKey: Self.completedKey) ||
            FileManager.default.fileExists(atPath: paths.stateDirectory.appendingPathComponent("config.toml").path) {
            return true
        }
        guard interactive else { return false }
        NSApp.activate(ignoringOtherApps: true)

        while true {
            let start = NSAlert()
            start.messageText = L10n.text("Set up ACTOVO")
            start.informativeText = L10n.format("Store ACTOVO data in %@.", paths.stateDirectory.path)
            start.addButton(withTitle: L10n.text("Start fresh"))
            start.addButton(withTitle: L10n.text("Import from AgentDock Workbench…"))
            start.addButton(withTitle: L10n.text("Quit"))
            switch start.runModal() {
            case .alertFirstButtonReturn:
                defaults.set(true, forKey: Self.completedKey)
                return true
            case .alertSecondButtonReturn:
                guard let source = selectSource() else { continue }
                do {
                    guard try await importData(from: source) else { continue }
                    defaults.set(true, forKey: Self.completedKey)
                    return true
                } catch {
                    showMessage(L10n.text("Import could not finish"), detail: error.localizedDescription)
                }
            default:
                return false
            }
        }
    }

    private func selectSource() -> URL? {
        let panel = NSOpenPanel()
        panel.title = L10n.text("Choose the AgentDock data folder")
        panel.prompt = L10n.text("Inspect folder")
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.showsHiddenFiles = true
        let suggested = paths.home.appendingPathComponent(".agentdock", isDirectory: true)
        panel.directoryURL = FileManager.default.fileExists(atPath: suggested.path) ? suggested : paths.home
        return panel.runModal() == .OK ? panel.url : nil
    }

    private func importData(from source: URL) async throws -> Bool {
        let destination = paths.stateDirectory.path
        let inspectionOutput = try await callHelper(
            ["inspect", "-source", source.path, "-destination", destination],
            message: L10n.text("Inspecting AgentDock data…")
        )
        let inspection = try decode(Inspection.self, output: inspectionOutput)
        if inspection.activeWrites {
            showMessage(
                L10n.text("AgentDock is writing data"),
                detail: L10n.text("Stop AgentDock Workbench and select the folder again to import a consistent copy.")
            )
            return false
        }
        guard let selection = selectCategories(inspection) else { return false }
        let output = try await callHelper(
            ["import", "-source", inspection.source, "-destination", inspection.destination],
            selection: selection,
            message: L10n.text("Importing selected data…")
        )
        let report = try decode(Report.self, output: output)
        guard report.committed else {
            throw ValidationError(L10n.text("The selected data was not committed."))
        }
        let total = report.imported.values.reduce(0, +)
        let reviewed = report.requiresReview ?? []
        let summary = L10n.format("Imported %@ items into %@.", String(total), inspection.destination)
        let completion = NSAlert()
        completion.messageText = L10n.text("Import complete")
        completion.informativeText = ([summary] + reviewed).joined(separator: "\n\n")
        completion.addButton(withTitle: L10n.text("Continue to ACTOVO"))
        completion.addButton(withTitle: L10n.text("Open import report"))
        if completion.runModal() == .alertSecondButtonReturn {
            let reportFile = URL(fileURLWithPath: inspection.destination)
                .appendingPathComponent("import-report.json")
            NSWorkspace.shared.open(reportFile)
        }
        return true
    }

    private func selectCategories(_ inspection: Inspection) -> Selection? {
        let alert = NSAlert()
        alert.messageText = L10n.text("Choose what to import")
        let importDetails = [
            L10n.format("Source: %@ (%@)", inspection.source, inspection.sourceProduct),
            L10n.format("Destination: %@", inspection.destination),
            L10n.text("Imported services stay disabled until you enable them. Sign in again to reconnect accounts."),
        ].joined(separator: "\n")
        alert.informativeText = importDetails
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 7
        artifacts = []
        artifactRoot = nil
        var choices: [(id: String, button: NSButton)] = []
        for category in inspection.categories where category.files > 0 && category.id != "credentials" {
            let size = ByteCountFormatter.string(fromByteCount: category.bytes, countStyle: .file)
            if category.id == "artifacts" {
                artifactRoot = URL(fileURLWithPath: inspection.source).appendingPathComponent("artifacts", isDirectory: true)
                let button = NSButton(
                    title: L10n.format("Choose attachments… (%@ available)", size),
                    target: self, action: #selector(chooseArtifacts(_:))
                )
                stack.addArrangedSubview(button)
            } else {
                let title = L10n.format("%@ — %@", categoryTitle(category.id), size)
                let button = NSButton(checkboxWithTitle: title, target: nil, action: nil)
                button.state = category.selectedByDefault ? .on : .off
                choices.append((category.id, button))
                stack.addArrangedSubview(button)
            }
        }
        stack.setFrameSize(stack.fittingSize)
        alert.accessoryView = stack
        alert.addButton(withTitle: L10n.text("Import selected data"))
        alert.addButton(withTitle: L10n.text("Back"))
        while alert.runModal() == .alertFirstButtonReturn {
            var ids = choices.filter { $0.button.state == .on }.map(\.id)
            if !artifacts.isEmpty {
                ids.append("artifacts")
            }
            if !ids.isEmpty {
                return Selection(categories: ids, artifacts: artifacts)
            }
            alert.informativeText = importDetails + "\n\n" + L10n.text("Select at least one category or attachment to import.")
        }
        return nil
    }

    @objc private func chooseArtifacts(_ sender: NSButton) {
        guard let artifactRoot else { return }
        let panel = NSOpenPanel()
        panel.title = L10n.text("Choose attachments to import")
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = true
        panel.resolvesAliases = false
        panel.directoryURL = artifactRoot
        guard panel.runModal() == .OK else { return }
        let prefix = artifactRoot.standardizedFileURL.path + "/"
        guard panel.urls.allSatisfy({ $0.standardizedFileURL.path.hasPrefix(prefix) }) else {
            showMessage(
                L10n.text("Choose attachments to import"),
                detail: L10n.text("Choose files inside the AgentDock artifacts folder.")
            )
            return
        }
        artifacts = panel.urls.map { String($0.standardizedFileURL.path.dropFirst(prefix.count)) }
        sender.title = L10n.format("Attachments selected: %@. Change…", String(artifacts.count))
    }

    private func categoryTitle(_ id: String) -> String {
        switch id {
        case "settings": return L10n.text("Basic settings")
        case "workspaces": return L10n.text("Workspaces")
        case "tasks": return L10n.text("Tasks and plans")
        case "conversations": return L10n.text("Conversations")
        case "history": return L10n.text("Execution history")
        case "skills": return L10n.text("Skills and instructions")
        case "permissions": return L10n.text("Permission rules")
        case "plugins": return L10n.text("Plugin and MCP definitions")
        default: return id
        }
    }

    private func showMessage(_ title: String, detail: String) {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = detail
        alert.addButton(withTitle: L10n.text("OK"))
        alert.runModal()
    }

    private func decode<T: Decodable>(_ type: T.Type, output: String) throws -> T {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(type, from: Data(output.utf8))
    }

    private func callHelper(_ arguments: [String], selection: Selection? = nil, message: String) async throws -> String {
        let progress = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 380, height: 100),
            styleMask: [.titled], backing: .buffered, defer: false
        )
        progress.title = L10n.text("Set up ACTOVO")
        let spinner = NSProgressIndicator()
        spinner.style = .spinning
        spinner.startAnimation(nil)
        let content = NSStackView(views: [spinner, NSTextField(labelWithString: message)])
        content.orientation = .horizontal
        content.alignment = .centerY
        content.spacing = 12
        content.edgeInsets = NSEdgeInsets(top: 24, left: 24, bottom: 24, right: 24)
        progress.contentView = content
        progress.center()
        progress.makeKeyAndOrderFront(nil)
        defer { progress.orderOut(nil) }

        let executable = paths.migrationHelper.path
        return try await Task.detached(priority: .userInitiated) {
            var arguments = arguments
            var temporaryDirectory: URL?
            defer { if let temporaryDirectory { try? FileManager.default.removeItem(at: temporaryDirectory) } }
            if let selection {
                let directory = FileManager.default.temporaryDirectory
                    .appendingPathComponent("actovo-selection-" + UUID().uuidString, isDirectory: true)
                try FileManager.default.createDirectory(
                    at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700]
                )
                temporaryDirectory = directory
                let selectionFile = directory.appendingPathComponent("selection.json")
                try JSONEncoder().encode(selection).write(to: selectionFile, options: .atomic)
                arguments += ["-selection", selectionFile.path]
            }
            let result = try runProcess(executable: executable, arguments: arguments)
            guard result.status == 0 else {
                throw ValidationError(result.output.trimmingCharacters(in: .whitespacesAndNewlines))
            }
            return result.output
        }.value
    }
}
