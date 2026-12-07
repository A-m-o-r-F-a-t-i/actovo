import AppKit

@MainActor
final class WorkbenchTimelineViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate, NSTextViewDelegate {
    var onCallSelected: ((String) -> Void)?
    var onInsertionSelected: ((WorkbenchInsertion) -> Void)?
    var onSendInsertion: ((String) -> Void)?
    var onCheckInsertion: (() -> Void)?
    var onDraftChanged: ((String) -> Void)?
    var onLoadOlder: (() -> Void)?

    private let titleLabel = WorkbenchUI.label(L10n.text("Select a conversation"), font: .systemFont(ofSize: 20, weight: .semibold), lines: 2)
    private let metadataLabel = WorkbenchUI.label("", font: .systemFont(ofSize: 11.5), color: WorkbenchPalette.secondaryText, lines: 2)
    private let taskBadge = WorkbenchUI.label("", font: .systemFont(ofSize: 11, weight: .medium), color: WorkbenchPalette.accent)
    private let statusBanner = WorkbenchUI.label("", font: .systemFont(ofSize: 11.5), color: WorkbenchPalette.secondaryText, lines: 2)
    private let table = NSTableView()
    private let scroll = NSScrollView()
    private let loadOlderButton = NSButton()
    private let composerScroll: NSScrollView
    private let composer: NSTextView
    private let composerHint = WorkbenchUI.label(L10n.text("Select an active conversation to insert a supplement."), font: .systemFont(ofSize: 10.5), color: WorkbenchPalette.secondaryText, lines: 2)
    private let sendButton = NSButton()
    private let checkInsertionButton = NSButton()
    private lazy var fileEditsOnly = NSButton(checkboxWithTitle: L10n.text("File edits only"), target: self, action: #selector(toggleFileEdits))
    private var entries = [WorkbenchTimelineEntry]()
    private var groups = [WorkbenchTimelineEntry]()
    private var expandedCalls = Set<String>()
    private var beforeFileFilter: NSPoint?
    private var selectedEntryID = ""
    private var suppressSelection = false
    private var eligibilityHint = ""
    private var insertionBusy = false

    init() {
        let composerPair = WorkbenchUI.scrollableText(editable: true)
        composerScroll = composerPair.0
        composer = composerPair.1
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { nil }

    override func loadView() {
        let root = NSView()
        root.enableLayerBackground(WorkbenchPalette.windowBackground)

        taskBadge.enableLayerBackground(WorkbenchPalette.accent.withAlphaComponent(0.12), radius: 6)
        taskBadge.alignment = .center
        taskBadge.cell?.lineBreakMode = .byTruncatingTail

        statusBanner.enableLayerBackground(WorkbenchPalette.surface, radius: 7)
        statusBanner.alignment = .left

        let heading = WorkbenchUI.stack(.vertical, spacing: 4)
        heading.addArrangedSubview(titleLabel)
        heading.addArrangedSubview(metadataLabel)
        heading.addArrangedSubview(taskBadge)
        heading.addArrangedSubview(fileEditsOnly)
        taskBadge.widthAnchor.constraint(lessThanOrEqualToConstant: 430).isActive = true

        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("timeline"))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.headerView = nil
        table.intercellSpacing = NSSize(width: 0, height: 8)
        table.rowSizeStyle = .custom
        table.selectionHighlightStyle = .regular
        table.allowsMultipleSelection = false
        table.dataSource = self
        table.delegate = self
        table.setAccessibilityIdentifier("workbench.timeline")
        table.setAccessibilityLabel(L10n.text("Call and user-supplement timeline"))

        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        scroll.borderType = .noBorder

        loadOlderButton.title = L10n.text("Load earlier records")
        loadOlderButton.bezelStyle = .inline
        loadOlderButton.target = self
        loadOlderButton.action = #selector(loadOlder(_:))
        loadOlderButton.setAccessibilityLabel(L10n.text("Load earlier call records"))

        composer.delegate = self
        composer.setAccessibilityIdentifier("workbench.insertion.editor")
        composer.setAccessibilityLabel(L10n.text("Insert user supplement"))
        composerScroll.heightAnchor.constraint(equalToConstant: 86).isActive = true

        sendButton.title = L10n.text("Insert into conversation")
        sendButton.bezelStyle = .rounded
        sendButton.keyEquivalent = "\r"
        sendButton.keyEquivalentModifierMask = [.command]
        sendButton.target = self
        sendButton.action = #selector(sendInsertion(_:))
        sendButton.setAccessibilityIdentifier("workbench.insertion.send")
        checkInsertionButton.title = L10n.text("Check insertion status")
        checkInsertionButton.bezelStyle = .inline
        checkInsertionButton.target = self
        checkInsertionButton.action = #selector(checkInsertion(_:))
        checkInsertionButton.isHidden = true

        let composerFooter = WorkbenchUI.stack(.horizontal, spacing: 10)
        composerFooter.addArrangedSubview(composerHint)
        composerFooter.addArrangedSubview(NSView())
        composerFooter.addArrangedSubview(checkInsertionButton)
        composerFooter.addArrangedSubview(sendButton)
        composerHint.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        let composerBox = WorkbenchUI.stack(.vertical, spacing: 7)
        composerBox.addArrangedSubview(composerScroll)
        composerBox.addArrangedSubview(composerFooter)
        composerBox.enableLayerBackground(WorkbenchPalette.surface, radius: 9)

        let stack = WorkbenchUI.stack(.vertical, spacing: 12)
        stack.alignment = .leading
        stack.addArrangedSubview(heading)
        stack.addArrangedSubview(statusBanner)
        stack.addArrangedSubview(scroll)
        stack.addArrangedSubview(loadOlderButton)
        stack.addArrangedSubview(composerBox)
        root.addSubview(stack)
        stack.pinEdges(to: root, insets: NSEdgeInsets(top: 18, left: 18, bottom: 14, right: 18))
        heading.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        statusBanner.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        statusBanner.heightAnchor.constraint(greaterThanOrEqualToConstant: 32).isActive = true
        scroll.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        scroll.heightAnchor.constraint(greaterThanOrEqualToConstant: 260).isActive = true
        composerBox.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        scroll.setContentHuggingPriority(.defaultLow, for: .vertical)
        scroll.setContentCompressionResistancePriority(.defaultLow, for: .vertical)

        view = root
    }

    func render(_ model: WorkbenchViewModel, selectedInsertionID: String?) {
        checkInsertionButton.isHidden = true
        insertionBusy = false
        let snapshot = model.snapshot
        let conversation = snapshot.selectedConversation
        titleLabel.stringValue = conversation?.title ?? L10n.text("Select a conversation")
        metadataLabel.stringValue = conversation?.metadataText ?? L10n.text("Select a conversation in the left workspace pane to inspect its tasks, calls, approvals and supplements.")
        if let task = snapshot.task {
            taskBadge.stringValue = L10n.format("Task · %@ · %@", String(describing: task.title), String(describing: WorkbenchFormatting.state(task.status))) + " · " + task.progressText
            taskBadge.isHidden = false
        } else if let conversation, !conversation.activeTaskID.isEmpty {
            taskBadge.stringValue = L10n.format("Task · %@", String(describing: conversation.activeTaskID))
            taskBadge.isHidden = false
        } else {
            taskBadge.stringValue = ""
            taskBadge.isHidden = true
        }

        statusBanner.stringValue = snapshot.message
        statusBanner.textColor = snapshot.stale ? WorkbenchPalette.warning : WorkbenchPalette.secondaryText
        statusBanner.toolTip = snapshot.lastLoadedAt.map { L10n.format("Last synchronized: %@", String(describing: WorkbenchFormatting.shortDate($0))) }

        let nextSelection = selectedInsertionID.map { "insertion:\($0)" }
            ?? snapshot.selectedCall.map { "call:\($0.id)" }
            ?? ""
        renderEntries(calls: snapshot.calls.calls, insertions: snapshot.insertions.items, selection: nextSelection)
        loadOlderButton.isHidden = !snapshot.calls.hasMore
        loadOlderButton.isEnabled = !model.isOperating && !model.isRefreshing

        let canCompose: Bool
        if let conversation {
            canCompose = !conversation.terminated && !conversation.trashed && !conversation.id.isEmpty && conversation.insertionEligible == true && !snapshot.stale
            if conversation.insertionEligible == true {
                composerHint.stringValue = L10n.text("Insertion is eligible. Original expiry is 300 seconds; the receipt wait starts after successful attachment and lasts 30 seconds.")
            } else if conversation.insertionEligible == false {
                composerHint.stringValue = conversation.insertionEligibilityReason.isEmpty
                    ? L10n.text("Outside the 180-second insertion window.")
                    : conversation.insertionEligibilityReason
            } else {
                composerHint.stringValue = L10n.text("Core has not confirmed insertion eligibility. Refresh before submitting.")
            }
        } else {
            canCompose = false
            composerHint.stringValue = L10n.text("Select an active conversation to insert a supplement.")
        }
        composer.isEditable = canCompose && !model.isOperating
        eligibilityHint = composerHint.stringValue
        updateComposerValidation()
    }

    var draftText: String {
        get { composer.string }
        set {
            composer.string = newValue
            updateComposerValidation()
        }
    }

    func renderPeer(title: String, device: String, task: String = "", plan: [String] = [], calls: [WorkbenchCall], insertions: [WorkbenchInsertion] = [], hasOlder: Bool, canInsert: Bool) {
        checkInsertionButton.isHidden = true
        titleLabel.stringValue = title
        metadataLabel.stringValue = device
        taskBadge.stringValue = task
        taskBadge.isHidden = task.isEmpty
        statusBanner.stringValue = plan.prefix(2).joined(separator: "\n")
        statusBanner.toolTip = plan.isEmpty ? nil : plan.joined(separator: "\n")
        statusBanner.textColor = WorkbenchPalette.secondaryText
        statusBanner.isHidden = plan.isEmpty
        loadOlderButton.isHidden = !hasOlder
        renderEntries(calls: calls, insertions: insertions, selection: selectedEntryID)
        composer.isEditable = canInsert
        eligibilityHint = canInsert ? "" : L10n.text("Insertion unavailable")
        updateComposerValidation()
    }

    func updatePeerInsertion(message: String, busy: Bool, hasSubmission: Bool) {
        insertionBusy = busy
        checkInsertionButton.isHidden = !hasSubmission
        checkInsertionButton.isEnabled = !busy
        eligibilityHint = message
        updateComposerValidation()
    }

    @objc private func checkInsertion(_ sender: Any?) { onCheckInsertion?() }

    private func renderEntries(calls: [WorkbenchCall], insertions: [WorkbenchInsertion], selection nextSelection: String) {
        groups = Self.timeline(calls: calls, insertions: insertions)
        let selectionChanged = selectedEntryID != nextSelection
        selectedEntryID = nextSelection
        if selectionChanged, let group = groups.first(where: { entry in
            entry.calls.contains(where: { "call:\($0.id)" == nextSelection })
        }) {
            expandedCalls.formUnion(group.calls.map(\.id))
        }
        refreshVisibleTimeline(preserveScroll: !selectionChanged)
    }

    private func refreshVisibleTimeline(preserveScroll: Bool) {
        let nextEntries = groups.flatMap { entry -> [WorkbenchTimelineEntry] in
            let calls = fileEditsOnly.state == .on ? entry.calls.filter { $0.raw["file_mutation"].boolValue == true } : entry.calls
            if fileEditsOnly.state == .on && calls.isEmpty { return [] }
            let header = calls.count == entry.calls.count ? entry : WorkbenchTimelineEntry(kind: .group(calls))
            guard isExpanded(entry) else { return [header] }
            return [header] + calls.map { WorkbenchTimelineEntry(kind: .call($0), grouped: true) }
        }
        if nextEntries != entries {
            let origin = scroll.contentView.bounds.origin
            entries = nextEntries
            suppressSelection = true; table.reloadData(); suppressSelection = false
            restoreSelection()
            if preserveScroll { scroll.contentView.scroll(to: origin); scroll.reflectScrolledClipView(scroll.contentView) }
        } else if !preserveScroll { restoreSelection() }
    }

    @objc private func toggleFileEdits() {
        if fileEditsOnly.state == .on { beforeFileFilter = scroll.contentView.bounds.origin }
        refreshVisibleTimeline(preserveScroll: true)
        if fileEditsOnly.state == .off, let origin = beforeFileFilter {
            beforeFileFilter = nil
            scroll.contentView.scroll(to: origin)
            scroll.reflectScrolledClipView(scroll.contentView)
        }
    }

    func numberOfRows(in tableView: NSTableView) -> Int { entries.count }

    func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        guard entries.indices.contains(row) else { return 60 }
        if entries[row].grouped { return 42 }
        if case .group = entries[row].kind { return 60 }
        return 82
    }

    private func isExpanded(_ entry: WorkbenchTimelineEntry) -> Bool {
        entry.calls.contains(where: { expandedCalls.contains($0.id) })
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        guard entries.indices.contains(row) else { return nil }
        let entry = entries[row]
        if case let .group(calls) = entry.kind {
            let preferred = calls.first(where: { $0.needsApproval || $0.status == "failed" }) ?? calls[0]
            let expanded = isExpanded(entry)
            let status = WorkbenchFormatting.state(preferred.status)
            let times = [calls.last?.createdAt, calls.first?.createdAt].compactMap { $0?.formatted(date: .omitted, time: .shortened) }
            let time = times.first == times.last ? times.first ?? "" : times.joined(separator: " – ")
            let sourceTool = preferred.raw["continuation_page"].text("source_tool")
            let title = sourceTool.isEmpty ? preferred.title : sourceTool
            let stats = L10n.format(sourceTool.isEmpty ? "%@ calls" : "%@ page reads", String(calls.count))
            let button = WorkbenchUI.button("\(expanded ? "▾" : "▸")  ACTOVO  ·  \(time)  ·  \(status)\n\(title)  ·  \(stats)", target: self, action: #selector(toggleExecutionGroup(_:)))
            button.alignment = .left
            button.cell?.wraps = true
            button.identifier = NSUserInterfaceItemIdentifier(entry.identity)
            button.setAccessibilityValue(expanded ? L10n.text("Expanded") : L10n.text("Collapsed"))
            return button
        }
        let identifier = NSUserInterfaceItemIdentifier("TimelineCell")
        let cell = (tableView.makeView(withIdentifier: identifier, owner: self) as? WorkbenchTimelineCellView)
            ?? WorkbenchTimelineCellView(identifier: identifier)
        cell.render(entry)
        return cell
    }

    @objc private func toggleExecutionGroup(_ sender: NSButton) {
        guard let shown = entries.first(where: { $0.identity == sender.identifier?.rawValue }), let member = shown.calls.first,
              let entry = groups.first(where: { $0.calls.contains(where: { $0.id == member.id }) }) else { return }
        let ids = entry.calls.map(\.id)
        if isExpanded(entry) { expandedCalls.subtract(ids) }
        else {
            if expandedCalls.count >= 4096 { expandedCalls = expandedCalls.intersection(groups.flatMap { $0.calls.map(\.id) }) }
            expandedCalls.formUnion(ids)
        }
        refreshVisibleTimeline(preserveScroll: true)
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        guard entries.indices.contains(row) else { return false }
        if case .group = entries[row].kind { return false }
        return true
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !suppressSelection, entries.indices.contains(table.selectedRow) else { return }
        switch entries[table.selectedRow].kind {
        case let .call(call): onCallSelected?(call.id)
        case let .insertion(insertion): onInsertionSelected?(insertion)
        case .group: break
        }
    }

    func textDidChange(_ notification: Notification) {
        onDraftChanged?(composer.string)
        updateComposerValidation()
    }

    private func updateComposerValidation() {
        let text = composer.string.trimmingCharacters(in: .whitespacesAndNewlines)
        let count = text.utf8.count
        let valid = count <= WorkbenchInsertionInput.maximumBytes
        sendButton.isEnabled = composer.isEditable && !insertionBusy && !text.isEmpty && valid
        let countText = L10n.format("%@ / %@ UTF-8 bytes", String(count), String(WorkbenchInsertionInput.maximumBytes))
        let hint = valid ? eligibilityHint : L10n.text("A supplement must contain 1–8192 UTF-8 bytes.")
        composerHint.stringValue = hint.isEmpty ? countText : hint + "\n" + countText
    }

    @objc private func sendInsertion(_ sender: Any?) {
        let value = composer.string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard sendButton.isEnabled, !value.isEmpty else { return }
        onSendInsertion?(value)
        // Preserve the draft while the submission outcome is unknown.
    }

    @objc private func loadOlder(_ sender: Any?) { onLoadOlder?() }

    private func restoreSelection() {
        guard !selectedEntryID.isEmpty else {
            suppressSelection = true
            table.deselectAll(nil)
            suppressSelection = false
            return
        }
        if let row = entries.firstIndex(where: { $0.identity == selectedEntryID }) {
            suppressSelection = true
            table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
            table.scrollRowToVisible(row)
            suppressSelection = false
        }
    }

    private static func timeline(calls: [WorkbenchCall], insertions: [WorkbenchInsertion]) -> [WorkbenchTimelineEntry] {
        let insertionIDs = Set(insertions.map(\.id))
        var values = calls.filter { !($0.isInsertion && insertionIDs.contains($0.id)) }
            .map { WorkbenchTimelineEntry(kind: .call($0)) }
        values.append(contentsOf: insertions.map { WorkbenchTimelineEntry(kind: .insertion($0)) })
        values.sort {
            if $0.date == $1.date { return $0.sequence == $1.sequence ? $0.identity < $1.identity : $0.sequence < $1.sequence }
            return ($0.date ?? .distantPast) < ($1.date ?? .distantPast)
        }
        var items = [WorkbenchTimelineEntry]()
        var batch = [WorkbenchCall]()
        let chained = calls.filter { !$0.raw["continuation_page"].text("chain_id").isEmpty }
        let chains = Dictionary(grouping: chained, by: { $0.raw["continuation_page"].text("chain_id") })
        var shownChains = Set<String>()
        func flush() {
            if !batch.isEmpty { items.append(WorkbenchTimelineEntry(kind: .group(Array(batch.reversed())))) }
            batch.removeAll(keepingCapacity: true)
        }
        for value in values {
            if case let .call(call) = value.kind, !call.isInsertion {
                let chain = call.raw["continuation_page"].text("chain_id")
                if let pages = chains[chain] {
                    flush()
                    if shownChains.insert(chain).inserted {
                        items.append(WorkbenchTimelineEntry(kind: .group(pages.sorted { a, b in
                            a.sequence == b.sequence ? a.id > b.id : a.sequence > b.sequence
                        })))
                    }
                    continue
                }
                if let previous = batch.last, !sharesGroup(previous, call) { flush() }
                batch.append(call)
            } else {
                flush()
                items.append(value)
            }
        }
        flush()
        return Array(items.reversed())
    }

    private static func sharesGroup(_ previous: WorkbenchCall, _ next: WorkbenchCall) -> Bool {
        guard previous.conversationID == next.conversationID, previous.taskID == next.taskID,
              previous.threadID == next.threadID, !previous.needsApproval, !next.needsApproval else { return false }
        let group = previous.raw.text("execution_group_id")
        let nextGroup = next.raw.text("execution_group_id")
        if !group.isEmpty || !nextGroup.isEmpty { return group == nextGroup }
        guard let old = previous.createdAt ?? previous.updatedAt, let new = next.createdAt ?? next.updatedAt else { return false }
        return new.timeIntervalSince(old) <= 300
    }
}

private struct WorkbenchTimelineEntry: Equatable {
    enum Kind: Equatable {
        case call(WorkbenchCall)
        case insertion(WorkbenchInsertion)
        case group([WorkbenchCall])
    }

    let kind: Kind
    var grouped = false

    var calls: [WorkbenchCall] {
        if case let .group(calls) = kind { return calls }
        return []
    }

    var identity: String {
        switch kind {
        case let .call(call): return "call:\(call.id)"
        case let .insertion(insertion): return "insertion:\(insertion.id)"
        case let .group(calls): return "group:\(calls.last?.id ?? "")"
        }
    }

    var date: Date? {
        switch kind {
        case let .call(call): return call.createdAt ?? call.updatedAt
        case let .insertion(insertion): return insertion.createdAt
        case let .group(calls): return calls.first?.createdAt
        }
    }

    var sequence: UInt64 {
        switch kind {
        case let .call(call): return call.sequence
        case let .group(calls): return calls.first?.sequence ?? 0
        case .insertion: return 0
        }
    }
}

private final class WorkbenchTimelineCellView: NSTableCellView {
    private let marker = NSView()
    private let titleLabel = WorkbenchUI.label("", font: .systemFont(ofSize: 13.5, weight: .semibold))
    private let metadataLabel = WorkbenchUI.label("", font: .systemFont(ofSize: 10.5), color: WorkbenchPalette.secondaryText)
    private let previewLabel = WorkbenchUI.label("", font: .systemFont(ofSize: 11.5), color: WorkbenchPalette.secondaryText, lines: 2)

    init(identifier: NSUserInterfaceItemIdentifier) {
        super.init(frame: .zero)
        self.identifier = identifier
        enableLayerBackground(WorkbenchPalette.surface, radius: 9)
        marker.wantsLayer = true
        marker.layer?.cornerRadius = 3
        let labels = WorkbenchUI.stack(.vertical, spacing: 3)
        labels.addArrangedSubview(titleLabel)
        labels.addArrangedSubview(metadataLabel)
        labels.addArrangedSubview(previewLabel)
        addSubview(marker)
        addSubview(labels)
        marker.translatesAutoresizingMaskIntoConstraints = false
        labels.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            marker.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            marker.topAnchor.constraint(equalTo: topAnchor, constant: 13),
            marker.widthAnchor.constraint(equalToConstant: 6),
            marker.heightAnchor.constraint(equalToConstant: 26),
            labels.leadingAnchor.constraint(equalTo: marker.trailingAnchor, constant: 10),
            labels.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12),
            labels.centerYAnchor.constraint(equalTo: centerYAnchor)
        ])
    }

    required init?(coder: NSCoder) { nil }

    func render(_ entry: WorkbenchTimelineEntry) {
        switch entry.kind {
        case let .call(call):
            titleLabel.stringValue = call.title
            metadataLabel.stringValue = call.metadataText
            previewLabel.stringValue = Self.preview(call.summary.isEmpty ? call.responseText : call.summary)
            marker.layer?.backgroundColor = Self.color(call.status).cgColor
            setAccessibilityLabel(call.title)
            setAccessibilityValue(call.metadataText)
        case let .insertion(insertion):
            titleLabel.stringValue = L10n.text("User supplement")
            metadataLabel.stringValue = insertion.detailText
            previewLabel.stringValue = Self.preview(insertion.text)
            marker.layer?.backgroundColor = WorkbenchPalette.accent.cgColor
            setAccessibilityLabel(L10n.text("User supplement"))
            setAccessibilityValue(insertion.detailText)
        case .group: break
        }
        previewLabel.isHidden = entry.grouped
    }

    private static func preview(_ value: String) -> String {
        let normalized = value.replacingOccurrences(of: "\n", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
        return normalized.isEmpty ? L10n.text("No displayable summary.") : String(normalized.prefix(220))
    }

    private static func color(_ status: String) -> NSColor {
        switch status {
        case "running", "created": return WorkbenchPalette.accent
        case "pending_approval": return WorkbenchPalette.warning
        case "succeeded", "completed": return WorkbenchPalette.success
        case "failed", "cancelled", "canceled": return WorkbenchPalette.danger
        default: return WorkbenchPalette.secondaryText
        }
    }
}
