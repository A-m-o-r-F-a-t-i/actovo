import AppKit

@MainActor
private final class DeviceGraphView: NSView {
    var links: [(CGPoint, CGPoint)] = [] { didSet { needsDisplay = true } }
    override var isFlipped: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        WorkbenchPalette.separator.setStroke()
        let path = NSBezierPath()
        for (start, end) in links {
            path.move(to: start)
            path.line(to: end)
        }
        path.stroke()
    }

    override func mouseDragged(with event: NSEvent) {
        guard let scroll = enclosingScrollView else { return }
        let clip = scroll.contentView
        let origin = clip.bounds.origin
        clip.scroll(to: CGPoint(x: origin.x - event.deltaX / scroll.magnification,
                                y: origin.y - event.deltaY / scroll.magnification))
        scroll.reflectScrolledClipView(clip)
    }
}

@MainActor
final class WorkbenchDevicesViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate {
    private struct Row {
        let id: String
        let title: String
        let detail: String
        var sourceID = ""
        var taskID = ""
        var identity = ""
        var fromRecall = false
        var platform = ""
        var recallHost = false
    }

    private struct TaskScope: Hashable {
        let device: String
        let recall: Bool
    }

    private struct TaskPage {
        let rows: [Row]
        let query: String
        let snapshot: String
        let cursor: String
        let coverage: String
        let coverageDetail: String?
        let fetchedAt: Date
    }

    private struct InsertionScope: Hashable {
        let device: String
        let identity: String
        let conversation: String
        let task: String
    }

    private struct InsertionTarget: Hashable {
        let scope: InsertionScope
        let thread: String
    }

    private struct Draft {
        let text: String
        let submission: String
    }

    var onOpenLocalConversation: ((String) -> Void)?

    private let client: WorkbenchAPIClient
    private let devices = NSTableView()
    private let recallSections = NSTableView()
    private let sectionTitles = ["Knowledge", "Recall tasks", "Capture Inbox", "Recall host"]
    private let scopeHeading = WorkbenchUI.label(L10n.text("Devices"), font: .systemFont(ofSize: 22, weight: .semibold))
    private let results = NSTableView()
    private let query = NSSearchField()
    private let status = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let authority = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let detail = NSTextView()
    private let review = WorkbenchUI.stack(.horizontal, spacing: 8)
    private let timeline = WorkbenchTimelineViewController()
    private var insertionTarget: InsertionTarget?
    private var canSendInsertion = false
    private var drafts: [InsertionTarget: Draft] = [:]
    private var receipts: [InsertionTarget: String] = [:]
    private var submissions: [InsertionTarget: Draft] = [:]
    private var lastSubmission: [InsertionScope: InsertionTarget] = [:]
    private var sending: Set<InsertionTarget> = []
    private var peerConversation: (path: String, title: String, source: String, task: String, plan: [String])?
    private var peerCalls: [WorkbenchCall] = []
    private var peerInsertions: [WorkbenchInsertion] = []
    private var peerCallCursor: UInt64 = 0
    private var loadingDevices = false
    private let tabs = NSSegmentedControl(labels: [L10n.text("Tasks"), L10n.text("Connection"), "Recall"], trackingMode: .selectOne, target: nil, action: nil)
    private lazy var search = WorkbenchUI.button(L10n.text("Search"), target: self, action: #selector(searchCurrent))
    private lazy var more = WorkbenchUI.button(L10n.text("More"), target: self, action: #selector(loadMore))
    private lazy var draftToggle = WorkbenchUI.button(L10n.text("Local drafts"), target: self, action: #selector(toggleDrafts))
    private lazy var recallDrafts = WorkbenchRecallDraftsViewController(client: client)
    private var showsDrafts = false
    private lazy var resultsScroll = scroll(for: results)
    private lazy var devicesScroll = scroll(for: devices)
    private lazy var recallSectionsScroll = scroll(for: recallSections)
    private let hostActions = WorkbenchUI.stack(.horizontal, spacing: 8)
    private lazy var hostActionToggle = WorkbenchUI.button(L10n.text("Backup and authority transfer"), target: self, action: #selector(toggleHostTransfer))
    private lazy var hostTransfer = WorkbenchRecallHostActionsViewController(client: client)
    private lazy var credentialsToggle = WorkbenchUI.button(L10n.text("Recall clients"), target: self, action: #selector(toggleCredentials))
    private lazy var hostCredentials = WorkbenchRecallCredentialsViewController(client: client)
    private var showsHostTransfer = false
    private var showsCredentials = false
    private let hostMessage = WorkbenchUI.label("", lines: 2)
    private let hostSpace = NSView()
    private var hostAvailable = false
    private var maintainingHost = false
    private var knowledgeQuery = ""
    private var knowledgeResults: [Row] = []
    private var currentView: Int { tabs.selectedSegment == 2 ? 2 + max(0, recallSections.selectedRow) : tabs.selectedSegment }
    private let graph = DeviceGraphView()
    private lazy var graphScroll = scroll(for: graph)
    private let graphControls = WorkbenchUI.stack(.horizontal, spacing: 8)
    private lazy var zoom = NSSlider(value: 1, minValue: 0.05, maxValue: 1.75,
                                     target: self, action: #selector(zoomGraph))
    private var graphButtons: [String: NSButton] = [:]
    private var graphStates: [String: String] = [:]
    private var networkEnabled = false
    private var taskPages: [TaskScope: TaskPage] = [:]
    private var shownTaskScope: TaskScope?
    private var loadingTaskScope: TaskScope?
    private var taskQuery = ""
    private var recallTaskQuery = ""
    private let taskPageLifetime: TimeInterval = 25
    private let detailHeader = WorkbenchUI.stack(.horizontal, spacing: 12)
    private let input = WorkbenchUI.stack(.horizontal, spacing: 8)
    private var conversationOpen = false
    private var endpoints: [Row] = []
    private var rows: [Row] = []
    private var request: Task<Void, Never>?
    private let coverage = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 1)
    private var nextCursor = ""

    init(client: WorkbenchAPIClient) {
        self.client = client
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { nil }

    override func loadView() {
        let root = NSView()
        root.enableLayerBackground(WorkbenchPalette.windowBackground)
        let sidebar = NSView()
        sidebar.enableLayerBackground(WorkbenchPalette.sidebarBackground)
        let side = WorkbenchUI.stack(.vertical, spacing: 12)
        side.addArrangedSubview(scopeHeading)
        side.addArrangedSubview(devicesScroll)
        side.addArrangedSubview(recallSectionsScroll)
        sidebar.addSubview(side)
        side.pinEdges(to: sidebar, insets: NSEdgeInsets(top: 22, left: 16, bottom: 16, right: 16))
        devicesScroll.widthAnchor.constraint(equalTo: side.widthAnchor).isActive = true
        recallSectionsScroll.widthAnchor.constraint(equalTo: side.widthAnchor).isActive = true

        let body = NSView()
        let stack = WorkbenchUI.stack(.vertical, spacing: 12)
        let header = WorkbenchUI.stack(.horizontal, spacing: 12)
        header.addArrangedSubview(WorkbenchUI.label(L10n.text("Devices and Recall"), font: .systemFont(ofSize: 22, weight: .semibold)))
        header.addArrangedSubview(NSView())
        header.addArrangedSubview(WorkbenchUI.button(L10n.text("Refresh"), target: self, action: #selector(reload)))
        stack.addArrangedSubview(header)
        stack.addArrangedSubview(status)
        tabs.selectedSegment = 0
        tabs.target = self
        tabs.action = #selector(tabChanged)
        stack.addArrangedSubview(tabs)
        stack.addArrangedSubview(authority)
        hostActions.addArrangedSubview(WorkbenchUI.button(L10n.text("Create snapshot"), target: self, action: #selector(createRecallSnapshot)))
        hostActions.addArrangedSubview(WorkbenchUI.button(L10n.text("Rebuild index"), target: self, action: #selector(rebuildRecallIndex)))
        stack.addArrangedSubview(hostActions)
        stack.addArrangedSubview(hostMessage)
        let hostOptions = WorkbenchUI.stack(.horizontal, spacing: 8)
        hostOptions.addArrangedSubview(hostActionToggle)
        hostOptions.addArrangedSubview(credentialsToggle)
        stack.addArrangedSubview(hostOptions)
        addChild(hostTransfer)
        hostTransfer.didExport = { [weak self] in self?.loadAuthority() }
        stack.addArrangedSubview(hostTransfer.view)
        addChild(hostCredentials)
        stack.addArrangedSubview(hostCredentials.view)
        stack.addArrangedSubview(hostSpace)
        hostSpace.setContentHuggingPriority(.defaultLow, for: .vertical)

        graphScroll.hasHorizontalScroller = true
        graphScroll.allowsMagnification = true
        graphScroll.minMagnification = CGFloat(zoom.minValue)
        graphScroll.maxMagnification = CGFloat(zoom.maxValue)
        graphScroll.setAccessibilityLabel(L10n.text("Device connections"))
        zoom.setAccessibilityLabel(L10n.text("Zoom"))
        graphControls.addArrangedSubview(zoom)
        graphControls.addArrangedSubview(WorkbenchUI.button(L10n.text("Fit to view"), target: self, action: #selector(fitGraph)))
        stack.addArrangedSubview(graphControls)
        stack.addArrangedSubview(graphScroll)
        graphScroll.heightAnchor.constraint(equalToConstant: 220).isActive = true

        query.placeholderString = L10n.text("Search")
        query.target = self
        query.action = #selector(searchCurrent)
        query.widthAnchor.constraint(greaterThanOrEqualToConstant: 160).isActive = true
        input.addArrangedSubview(query)
        input.addArrangedSubview(search)
        input.addArrangedSubview(more)
        draftToggle.setButtonType(.pushOnPushOff)
        input.addArrangedSubview(draftToggle)
        stack.addArrangedSubview(input)
        stack.addArrangedSubview(coverage)
        stack.addArrangedSubview(resultsScroll)
        resultsScroll.setContentHuggingPriority(.defaultLow, for: .vertical)
        addChild(recallDrafts)
        stack.addArrangedSubview(recallDrafts.view)
        recallDrafts.view.setContentHuggingPriority(.defaultLow, for: .vertical)
        detailHeader.addArrangedSubview(WorkbenchUI.button(L10n.text("Back to tasks"), target: self, action: #selector(closeConversation)))
        stack.addArrangedSubview(detailHeader)
        addChild(timeline)
        stack.addArrangedSubview(timeline.view)
        timeline.onSendInsertion = { [weak self] text in self?.sendInsertion(text) }
        timeline.onCheckInsertion = { [weak self] in self?.checkInsertion() }
        timeline.onDraftChanged = { [weak self] text in self?.saveInsertionDraft(text) }
        timeline.onLoadOlder = { [weak self] in self?.loadOlderPeerCalls() }
        detailHeader.isHidden = true

        detail.isEditable = false
        detail.isRichText = false
        detail.isVerticallyResizable = true
        detail.autoresizingMask = [.width]
        detail.textContainer?.widthTracksTextView = true
        detail.textContainerInset = NSSize(width: 9, height: 9)
        detail.font = .systemFont(ofSize: 14)
        detail.setAccessibilityLabel(L10n.text("Selected result"))
        let detailScroll = scroll(for: detail)
        stack.addArrangedSubview(detailScroll)
        review.addArrangedSubview(WorkbenchUI.button(L10n.text("Accept capture"), target: self, action: #selector(acceptCapture)))
        review.addArrangedSubview(WorkbenchUI.button(L10n.text("Discard capture"), target: self, action: #selector(discardCapture)))
        review.isHidden = true
        stack.addArrangedSubview(review)
        body.addSubview(stack)
        stack.pinEdges(to: body, insets: NSEdgeInsets(top: 22, left: 28, bottom: 20, right: 28))
        for arranged in [header as NSView, status, authority, hostMessage, hostTransfer.view, hostCredentials.view, resultsScroll, recallDrafts.view, detailScroll, timeline.view, graphScroll] {
            arranged.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        detailScroll.setContentHuggingPriority(.defaultLow, for: .vertical)

        let columns = WorkbenchUI.stack(.horizontal, spacing: 0)
        columns.addArrangedSubview(sidebar)
        columns.addArrangedSubview(body)
        root.addSubview(columns)
        columns.pinEdges(to: root)
        sidebar.heightAnchor.constraint(equalTo: columns.heightAnchor).isActive = true
        body.heightAnchor.constraint(equalTo: columns.heightAnchor).isActive = true
        sidebar.widthAnchor.constraint(equalToConstant: 280).isActive = true
        configure(devices, name: L10n.text("Devices"))
        configure(recallSections, name: "Recall")
        recallSections.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
        configure(results, name: L10n.text("Results"))
        view = root
        updateControls()
    }

    func show() {
        if endpoints.isEmpty { reload() }
        else if !conversationOpen { tabChanged() }
    }

    @objc func reload() {
        closeConversation()
        taskPages.removeAll()
        shownTaskScope = nil
        run { [weak self] in
            guard let self else { return }
            let previous = selected(devices, in: endpoints)?.id
            let value = try await client.get("/v1/peers")
            try Task.checkCancellation()
            networkEnabled = value["enabled"].boolValue == true
            endpoints = [
                Row(id: "", title: L10n.text("All devices"), detail: ""),
                Row(id: "self", title: L10n.text("This device"), detail: "", platform: value["local"].text("platform"),
                    recallHost: value["local"]["recall_host"].boolValue == true),
            ] + (value["peers"].arrayValue ?? []).map {
                Row(id: $0.text("id"), title: $0.text("display_name", fallback: L10n.text("Remote device")),
                    detail: "", recallHost: $0["recall_host"].boolValue == true)
            }
            buildGraph()
            loadingDevices = true
            devices.reloadData()
            if let index = endpoints.firstIndex(where: { $0.id == previous }) {
                devices.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
            } else {
                devices.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
            }
            loadingDevices = false
            tabChanged()
        }
    }

    func stop() {
        cancelRequest()
        if isViewLoaded { recallDrafts.stop() }
    }

    private func cancelRequest() {
        request?.cancel()
        request = nil
        loadingTaskScope = nil
    }

    private func run(_ operation: @escaping @MainActor () async throws -> Void) {
        cancelRequest()
        status.stringValue = L10n.text("Loading")
        request = Task { [weak self] in
            do {
                try await operation()
                if !Task.isCancelled { self?.status.stringValue = "" }
            } catch is CancellationError {
                return
            } catch {
                if !Task.isCancelled { self?.status.stringValue = error.localizedDescription }
            }
        }
    }

    private func scroll(for document: NSView) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.documentView = document
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        return scroll
    }

    private func configure(_ table: NSTableView, name: String) {
        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier(name))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.headerView = nil
        table.rowHeight = 36
        table.selectionHighlightStyle = .regular
        table.dataSource = self
        table.delegate = self
        table.setAccessibilityLabel(name)
    }

    private func selected(_ table: NSTableView, in values: [Row]) -> Row? {
        values.indices.contains(table.selectedRow) ? values[table.selectedRow] : nil
    }

    func numberOfRows(in tableView: NSTableView) -> Int {
        if tableView === devices { return endpoints.count }
        if tableView === recallSections { return sectionTitles.count }
        return rows.count
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        if tableView === recallSections {
            return WorkbenchUI.label(L10n.text(sectionTitles[row]), font: .systemFont(ofSize: 14))
        }
        let item = (tableView === devices ? endpoints : rows)[row]
        return WorkbenchUI.label(item.title, font: .systemFont(ofSize: 14))
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard let table = notification.object as? NSTableView else { return }
        if table === devices {
            if !loadingDevices {
                updateGraphSelection()
                if conversationOpen { closeConversation() }
                if tabs.selectedSegment == 0 || tabs.selectedSegment == 1 { tabChanged() }
            }
        } else if table === recallSections {
            if tabs.selectedSegment == 2 { tabChanged() }
        } else if let row = selected(results, in: rows) {
            switch currentView {
            case 2: openRecall(row)
            case 4: openCapture(row)
            default:
                results.deselectAll(nil)
                openTask(row)
            }
        } else {
            review.isHidden = true
        }
    }

    @objc private func tabChanged() {
        let segment = currentView
        if [0, 1, 3].contains(segment) {
            recallDrafts.stop()
            updateControls()
            loadTasks(append: false, reuse: true)
            return
        }
        stop()
        shownTaskScope = nil
        detail.string = ""
        clearResults()
        if segment == 5 { hostAvailable = false }
        if segment == 2 {
            query.stringValue = knowledgeQuery
            rows = knowledgeResults
            results.reloadData()
        }
        updateControls()
        if segment == 4 { loadInbox() }
        else {
            loadAuthority()
            if segment == 2 && showsDrafts { recallDrafts.show() }
        }
    }

    private func clearResults() {
        rows.removeAll()
        nextCursor = ""
        showComposer(for: nil)
        review.isHidden = true
        coverage.stringValue = ""
        coverage.toolTip = nil
        results.reloadData()
    }

    private func updateControls() {
        let scopeIsRecall = tabs.selectedSegment == 2
        let connection = currentView == 1
        let inbox = currentView == 4
        let host = currentView == 5
        let localDrafts = currentView == 2 && showsDrafts && !conversationOpen
        let tasks = [0, 1, 3].contains(currentView)
        scopeHeading.stringValue = scopeIsRecall ? "Recall" : L10n.text("Devices")
        devicesScroll.isHidden = scopeIsRecall
        recallSectionsScroll.isHidden = !scopeIsRecall
        tabs.isHidden = conversationOpen
        detailHeader.isHidden = !conversationOpen
        timeline.view.isHidden = !conversationOpen
        graphControls.isHidden = !connection || conversationOpen
        graphScroll.isHidden = graphControls.isHidden
        authority.isHidden = (currentView != 2 && !inbox && !host) || conversationOpen
        hostActions.isHidden = !host || !hostAvailable || conversationOpen
        hostMessage.isHidden = !host || conversationOpen || hostMessage.stringValue.isEmpty
        hostActionToggle.isHidden = !host || conversationOpen
        credentialsToggle.isHidden = !host || !hostAvailable || conversationOpen
        hostTransfer.view.isHidden = !host || conversationOpen || !showsHostTransfer
        if hostTransfer.view.isHidden { hostTransfer.stop() }
        let hideCredentials = !host || !hostAvailable || conversationOpen || !showsCredentials
        if !hostCredentials.view.isHidden && hideCredentials { hostCredentials.stop() }
        if hostCredentials.view.isHidden && !hideCredentials { hostCredentials.show() }
        hostCredentials.view.isHidden = hideCredentials
        hostSpace.isHidden = !host || conversationOpen
        coverage.isHidden = !tasks || conversationOpen
        input.isHidden = inbox || host || conversationOpen
        draftToggle.isHidden = currentView != 2 || conversationOpen
        draftToggle.state = localDrafts ? .on : .off
        query.isHidden = localDrafts
        search.isHidden = localDrafts
        recallDrafts.view.isHidden = !localDrafts
        resultsScroll.isHidden = host || conversationOpen || localDrafts
        detail.enclosingScrollView?.isHidden = tasks || host || conversationOpen || localDrafts
        more.isHidden = !tasks || nextCursor.isEmpty
    }

    @objc private func toggleDrafts() {
        showsDrafts = draftToggle.state == .on
        if showsDrafts { recallDrafts.show() }
        else { recallDrafts.stop() }
        updateControls()
    }

    @objc private func searchCurrent() {
        detail.string = ""
        if currentView == 2 {
            knowledgeQuery = query.stringValue
            clearResults()
            loadRecallResults()
        } else { loadTasks(append: false) }
    }

    @objc private func loadMore() { loadTasks(append: true) }

    private func showTaskPage(_ page: TaskPage) {
        rows = page.rows
        nextCursor = page.cursor
        coverage.stringValue = page.coverage
        coverage.toolTip = page.coverageDetail
        results.reloadData()
        updateControls()
    }

    private func loadTasks(append: Bool, reuse: Bool = false) {
        let recall = currentView == 3
        let device = recall ? "" : selected(devices, in: endpoints)?.id ?? ""
        let scope = TaskScope(device: device, recall: recall)
        if reuse && scope == loadingTaskScope && request?.isCancelled == false { return }
        if !append && !reuse {
            if recall { recallTaskQuery = query.stringValue }
            else { taskQuery = query.stringValue }
        }
        let filter = recall ? recallTaskQuery : taskQuery
        if reuse { query.stringValue = filter }
        let cached = taskPages[scope]
        if reuse, let cached, cached.query == filter, Date().timeIntervalSince(cached.fetchedAt) < taskPageLifetime {
            if shownTaskScope != scope {
                stop()
                showTaskPage(cached)
                shownTaskScope = scope
                status.stringValue = ""
            }
            return
        }
        if append && (cached?.cursor.isEmpty ?? true) { return }
        if !append {
            shownTaskScope = nil
            clearResults()
            updateControls()
        }
        let all = device.isEmpty
        let local = device == "self"
        let directory = all || local
        let path = recall ? "/v1/recall/tasks" : directory ? "/v1/peer-tasks" : "/v1/peers/\(segment(device))/tasks"
        var items = [URLQueryItem(name: "limit", value: "50")]
        if append, let cached {
            items.append(URLQueryItem(name: "cursor", value: cached.cursor))
            if !directory { items.append(URLQueryItem(name: "snapshot", value: cached.snapshot)) }
        }
        if !directory || !append { items.append(URLQueryItem(name: "query", value: filter)) }
        if local && !append { items.append(URLQueryItem(name: "source", value: "self")) }
        run { [weak self] in
            guard let self else { return }
            loadingTaskScope = scope
            defer { if !Task.isCancelled { loadingTaskScope = nil } }
            let response = try await client.get(route(path, items))
            try Task.checkCancellation()
            let localRecall = recall && response.text("connection") == "host"
            let value = recall ? response["task_directory"] : response
            if recall && value.objectValue == nil {
                coverage.stringValue = L10n.text("Recall is disabled.")
                return
            }
            let tasks: [Row] = (value["tasks"].arrayValue ?? []).map { task in
                var source = task.text("source_id", fallback: device)
                if local || (localRecall && source == "self") { source = "" }
                let name = source.isEmpty ? L10n.text("This device") :
                    task.text("source_name", fallback: self.endpoints.first(where: { $0.id == source })?.title ?? "")
                let total = task["plan_total"].int64Value ?? 0
                let progress = total > 0 ? "\(task["plan_completed"].int64Value ?? 0)/\(total)" : ""
                let title = [task.text("title"), task.text("project"), name, self.taskState(task.text("status")), progress,
                    task.text("freshness") == "cached" ? L10n.text("Offline cache") : ""]
                    .filter { !$0.isEmpty }.joined(separator: "   ·   ")
                return Row(id: task.text("conversation_id"), title: title, detail: "", sourceID: source,
                    taskID: task.text("task_id"), identity: task.text("device_id"), fromRecall: recall)
            }
            let sources = value["coverage"].arrayValue ?? []
            if !recall {
                if directory {
                    for source in sources {
                        updateGraphDevice(source.text("source_id"), platform: source.text("platform"), state: source.text("state"))
                    }
                } else {
                    updateGraphDevice(device, platform: value.text("platform"), state: "completed")
                }
            }
            let complete = sources.filter { $0.text("state") == "completed" }.count
            let summary = directory ? L10n.format("%d of %d devices loaded", complete, sources.count) : ""
            let details = sources.filter { $0.text("state") != "completed" }.map {
                $0.text("source_name") + "   ·   " + self.graphStatus($0.text("state"))
            }.joined(separator: "\n")
            let page = TaskPage(rows: (append ? cached?.rows ?? [] : []) + tasks, query: filter,
                snapshot: value.text("snapshot"), cursor: value.text("next_cursor"), coverage: summary,
                coverageDetail: details, fetchedAt: (append ? cached?.fetchedAt : nil) ?? Date())
            taskPages[scope] = page
            shownTaskScope = scope
            showTaskPage(page)
        }
    }

    private func taskState(_ value: String) -> String {
        switch value {
        case "active": return L10n.text("Running")
        case "blocked": return L10n.text("Paused")
        case "completed": return L10n.text("Completed")
        default: return ""
        }
    }

    private func buildGraph() {
        let nodeSize = CGSize(width: 166, height: 48)
        let gap: CGFloat = 24
        let remoteCount = max(0, endpoints.count - 2)
        let columns = max(1, min(3, remoteCount))
        let lines = (remoteCount + columns - 1) / columns
        let width = CGFloat(columns) * (nodeSize.width + gap) + gap
        let height = CGFloat(lines + 1) * (nodeSize.height + gap) + gap
        graph.setFrameSize(CGSize(width: width, height: height))
        graphButtons.values.forEach { $0.removeFromSuperview() }
        graphButtons.removeAll()
        graphStates.removeAll()
        let center = CGPoint(x: width / 2, y: gap + nodeSize.height / 2)
        var links: [(CGPoint, CGPoint)] = []
        for (index, device) in endpoints.dropFirst().enumerated() {
            let remote = index - 1
            let point = index == 0 ? center : CGPoint(
                x: gap + nodeSize.width / 2 + CGFloat(remote % columns) * (nodeSize.width + gap),
                y: center.y + CGFloat(remote / columns + 1) * (nodeSize.height + gap))
            if index != 0 && networkEnabled { links.append((center, point)) }
            let node = NSButton(title: graphTitle(device), target: self, action: #selector(selectGraphDevice(_:)))
            node.bezelStyle = .regularSquare
            node.identifier = NSUserInterfaceItemIdentifier(device.id)
            node.setAccessibilityLabel(device.title)
            node.cell?.wraps = true
            node.frame = CGRect(x: point.x - nodeSize.width / 2, y: point.y - nodeSize.height / 2,
                                width: nodeSize.width, height: nodeSize.height)
            graph.addSubview(node)
            graphButtons[device.id] = node
        }
        graph.links = links
        updateGraphSelection()
    }

    private func graphStatus(_ state: String) -> String {
        switch state {
        case "completed": return L10n.text("Reachable")
        case "partial": return L10n.text("Partial results")
        case "cached": return L10n.text("Offline cache")
        case "denied": return L10n.text("Access denied")
        case "unavailable": return L10n.text("Unavailable")
        default: return L10n.text("Not checked")
        }
    }

    private func graphTitle(_ device: Row) -> String {
        let platform: String
        switch device.platform {
        case "windows": platform = "Windows"
        case "darwin": platform = "macOS"
        case "linux": platform = "Linux"
        case "android": platform = "Android"
        default: platform = ""
        }
        let role = device.recallHost ? "   " + L10n.text("Recall host") : ""
        let state = device.id == "self" ? L10n.text("This device") : graphStatus(graphStates[device.id] ?? "")
        return device.title + role + "\n" + [platform, state].filter { !$0.isEmpty }.joined(separator: "   ")
    }

    private func updateGraphDevice(_ id: String, platform: String, state: String) {
        let key = id.isEmpty ? "self" : id
        guard let index = endpoints.firstIndex(where: { $0.id == key }) else { return }
        if !platform.isEmpty { endpoints[index].platform = platform }
        graphStates[key] = state
        graphButtons[key]?.title = graphTitle(endpoints[index])
    }

    private func updateGraphSelection() {
        let selectedID = selected(devices, in: endpoints)?.id
        for (id, button) in graphButtons { button.contentTintColor = id == selectedID ? WorkbenchPalette.accent : nil }
    }

    @objc private func selectGraphDevice(_ sender: NSButton) {
        guard let id = sender.identifier?.rawValue, let index = endpoints.firstIndex(where: { $0.id == id }) else { return }
        devices.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
        devices.scrollRowToVisible(index)
    }

    @objc private func zoomGraph() { graphScroll.magnification = CGFloat(zoom.doubleValue) }

    @objc private func fitGraph() {
        let viewport = graphScroll.contentSize
        guard graph.bounds.width > 0, graph.bounds.height > 0 else { return }
        let fit = min(1, viewport.width / graph.bounds.width, viewport.height / graph.bounds.height)
        graphScroll.magnification = fit
        zoom.doubleValue = Double(graphScroll.magnification)
        graphScroll.contentView.scroll(to: .zero)
        graphScroll.reflectScrolledClipView(graphScroll.contentView)
    }

    @objc private func closeConversation() {
        guard conversationOpen else { return }
        stop()
        conversationOpen = false
        showComposer(for: nil)
        peerConversation = nil
        peerCalls.removeAll()
        peerCallCursor = 0
        updateControls()
    }

    private enum DeviceTaskError: LocalizedError {
        case sourceUnavailable

        var errorDescription: String? { L10n.text("Connect to the device that owns this task.") }
    }

    private func openTask(_ row: Row) {
        showComposer(for: nil)
        guard !row.id.isEmpty else {
            status.stringValue = L10n.text("This task has no linked conversation.")
            return
        }
        if row.sourceID.isEmpty {
            onOpenLocalConversation?(row.id)
            return
        }
        run { [weak self] in
            guard let self else { return }
            if row.fromRecall {
                guard row.sourceID != "self", !row.identity.isEmpty, endpoints.contains(where: { $0.id == row.sourceID }) else {
                    throw DeviceTaskError.sourceUnavailable
                }
                let target = try await client.get("/v1/peers/\(segment(row.sourceID))/summary")
                try Task.checkCancellation()
                guard target.text("device_id") == row.identity else {
                    throw DeviceTaskError.sourceUnavailable
                }
            }
            let path = "/v1/peers/\(segment(row.sourceID))/conversations/\(segment(row.id))"
            let conversation = try await client.get(path)
            let identity = conversation.text("device_id")
            guard row.identity.isEmpty || identity.isEmpty || row.identity == identity else { throw DeviceTaskError.sourceUnavailable }
            let calls = try await client.get(path + "/calls")
            try Task.checkCancellation()
            let scope = InsertionScope(device: row.sourceID, identity: identity, conversation: row.id, task: row.taskID)
            let thread = conversation.text("thread_id")
            if conversation["can_insert"].boolValue == true && conversation.text("task_id") == row.taskID && !thread.isEmpty {
                showComposer(for: InsertionTarget(scope: scope, thread: thread), canSend: true)
            } else if conversation["can_check_insertion"].boolValue == true {
                showComposer(for: lastSubmission[scope])
            }
            let device = endpoints.first(where: { $0.id == row.sourceID })?.title ?? L10n.text("Remote device")
            let source = [device, conversation.text("workspace_name")].filter { !$0.isEmpty }.joined(separator: " · ")
            let selectedTask = conversation.text("summary_task_id") == row.taskID
            let task = selectedTask ? [conversation.text("task_title"), WorkbenchFormatting.state(conversation.text("task_status"))].filter { !$0.isEmpty }.joined(separator: " · ") : ""
            let plan = selectedTask ? (conversation["plan"].arrayValue ?? []).map {
                WorkbenchFormatting.state($0.text("status")) + "  " + $0.text("title")
            } : []
            peerConversation = (path, conversation.text("title", fallback: row.title), source, task, plan)
            peerCalls = []
            peerInsertions = []
            appendPeerCalls(calls)
            conversationOpen = true
            updateControls()
        }
    }

    private func appendPeerCalls(_ value: WorkbenchJSON) {
        guard let context = peerConversation else { return }
        if let insertions = value["insertions"].arrayValue { peerInsertions = insertions.map(WorkbenchInsertion.init(json:)) }
        for call in value["calls"].arrayValue ?? [] {
            let item = WorkbenchCall(json: .object([
                "call_id": call["id"], "tool_name": call["tool"], "title": call["title"],
                "status": call["status"], "updated_seq": call["sequence"], "last_activity_at": call["updated_at"],
                "started_at": call["started_at"], "elapsed_ms": call["elapsed_ms"], "file_mutation": call["file_mutation"],
                "continuation_page": call["continuation_page"],
                "summary": .string([call.text("server"), call.text("tool_route"), call.text("outcome")].filter { !$0.isEmpty }.joined(separator: " · ")),
            ]))
            if !peerCalls.contains(where: { $0.id == item.id }) { peerCalls.append(item) }
        }
        peerCallCursor = value["has_more"].boolValue == true ? value.unsigned("next_before") : 0
        let target = insertionTarget
        timeline.renderPeer(title: context.title, device: context.source, task: context.task, plan: context.plan, calls: peerCalls, insertions: peerInsertions,
                            hasOlder: peerCallCursor > 0, canInsert: canSendInsertion)
        if let target { renderInsertion(target) }
    }

    private func loadOlderPeerCalls() {
        guard let context = peerConversation, peerCallCursor > 0 else { return }
        let path = context.path + "/calls?before=\(peerCallCursor)"
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(path)
            try Task.checkCancellation()
            appendPeerCalls(value)
        }
    }

    private func showComposer(for target: InsertionTarget?, canSend: Bool = false) {
        canSendInsertion = canSend
        guard target != insertionTarget else { return }
        saveInsertionDraft(timeline.draftText)
        insertionTarget = target
        timeline.draftText = target.flatMap { drafts[$0]?.text } ?? ""
    }

    private func saveInsertionDraft(_ text: String) {
        guard let target = insertionTarget else { return }
        if text.isEmpty {
            drafts.removeValue(forKey: target)
        } else if drafts[target]?.text != text {
            drafts[target] = Draft(text: text, submission: UUID().uuidString)
        }
    }

    private func sendInsertion(_ text: String) {
        guard canSendInsertion else { return }
        saveInsertionDraft(timeline.draftText)
        guard let target = insertionTarget, let draft = drafts[target], sending.insert(target).inserted else { return }
        submissions[target] = draft
        lastSubmission[target.scope] = target
        receipts[target] = L10n.text("Sending")
        renderInsertion(target)
        Task { [weak self] in
            guard let self else { return }
            do {
                var input: [String: WorkbenchJSON] = [
                    "submission_id": .string(draft.submission), "conversation_id": .string(target.scope.conversation),
                    "thread_id": .string(target.thread), "text": .string(text)
                ]
                if !target.scope.identity.isEmpty { input["target_device_id"] = .string(target.scope.identity) }
                let result = try await client.post(insertionPath(target), body: .object(input))
                applyInsertionReceipt(result, target: target, draft: draft)
            } catch let WorkbenchClientError.http(status, _, message) where [400, 403, 404, 409].contains(status) {
                receipts[target] = message
            } catch {
                receipts[target] = L10n.text("Send outcome unknown")
            }
            sending.remove(target)
            renderInsertion(target)
        }
    }

    private func checkInsertion() {
        guard let target = insertionTarget, let draft = submissions[target], sending.insert(target).inserted else { return }
        renderInsertion(target)
        Task { [weak self] in
            guard let self else { return }
            let query = "?conversation_id=\(segment(target.scope.conversation))&submission_id=\(segment(draft.submission))&target_device_id=\(segment(target.scope.identity))"
            do {
                let result = try await client.get(insertionPath(target) + query)
                applyInsertionReceipt(result, target: target, draft: draft)
            } catch {
                receipts[target] = L10n.text("Insertion status unavailable")
            }
            sending.remove(target)
            renderInsertion(target)
        }
    }

    private func insertionPath(_ target: InsertionTarget) -> String {
        "/v1/peers/\(segment(target.scope.device))/tasks/\(segment(target.scope.task))/insertions"
    }

    private func applyInsertionReceipt(_ result: WorkbenchJSON, target: InsertionTarget, draft: Draft) {
        if !result.text("insertion_id").isEmpty, drafts[target]?.submission == draft.submission {
            drafts.removeValue(forKey: target)
            if insertionTarget == target && timeline.draftText == draft.text {
                timeline.draftText = ""
            }
        }
        let message: String
        switch result.text("status") {
        case "pending", "queued", "reserved": message = "Insertion queued"
        case "inner_appended": message = "Insertion awaiting receipt"
        case "outer_forwarded", "delivered": message = "Insertion delivered"
        case "acknowledged": message = "Insertion acknowledged"
        case "expired": message = "Insertion expired"
        case "cancelled": message = "Cancelled"
        case "target_changed": message = "Insertion target changed"
        case "delivery_unknown": message = "Insertion delivery unknown"
        case "not_found": message = "Insertion record not found"
        default: message = "Send outcome unknown"
        }
        receipts[target] = L10n.text(message)
    }

    private func renderInsertion(_ target: InsertionTarget) {
        guard insertionTarget == target else { return }
        timeline.updatePeerInsertion(message: receipts[target] ?? "", busy: sending.contains(target), hasSubmission: submissions[target] != nil)
    }

    private func loadAuthority() {
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/recall/authority")
            try Task.checkCancellation()
            presentAuthority(value)
        }
    }

    private func presentAuthority(_ value: WorkbenchJSON) {
        let connection = value.text("connection")
        authority.stringValue = connection == "disabled" ? L10n.text("Recall is disabled.") :
            "\(value.text("authority_device_name"))  ·  \(value["store_revision"].int64Value ?? 0)"
        if value["frozen"].boolValue == true { authority.stringValue += "  ·  " + L10n.text("Read-only archive") }
        hostAvailable = connection == "host"
        if currentView == 5 { hostTransfer.setAuthority(value) }
        if currentView == 5 {
            let storage = value["storage"]
            if let bytes = storage["storage_bytes"].int64Value {
                let used = ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
                authority.stringValue += "  ·  " + L10n.text("Storage") + " " + used
                if let limit = storage["max_storage_bytes"].int64Value {
                    authority.stringValue += " / " + ByteCountFormatter.string(fromByteCount: limit, countStyle: .file)
                }
                if storage["near_limit"].boolValue == true { authority.stringValue += "  ·  " + L10n.text("Near storage limit") }
            }
            for (key, label) in [("last_snapshot", "Last snapshot"), ("last_backup", "Last backup")] {
                if let stamp = storage[key].optionalText("created_at") {
                    let formatter = ISO8601DateFormatter()
                    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
                    let date = formatter.date(from: stamp)?.formatted(date: .abbreviated, time: .shortened) ?? stamp
                    authority.stringValue += "\n" + L10n.text(label) + " " + date
                }
            }
            if let pending = storage["embedding_pending"].int64Value {
                authority.stringValue += "\n" + L10n.text("Pending semantic entries") + "  " + String(pending)
            }
            if let failure = storage.optionalText("embedding_error") {
                authority.stringValue += "\n" + L10n.text("Semantic index error") + "  " + failure
            }
        }
        updateControls()
    }

    @objc private func createRecallSnapshot() { maintainRecall("snapshot") }
    @objc private func rebuildRecallIndex() { maintainRecall("reindex") }

    @objc private func toggleHostTransfer() {
        showsHostTransfer.toggle()
        if showsHostTransfer { showsCredentials = false }
        updateControls()
    }

    @objc private func toggleCredentials() {
        showsCredentials.toggle()
        if showsCredentials { showsHostTransfer = false }
        updateControls()
    }

    private func maintainRecall(_ action: String) {
        guard hostAvailable, !maintainingHost else { return }
        maintainingHost = true
        hostActions.arrangedSubviews.compactMap { $0 as? NSButton }.forEach { $0.isEnabled = false }
        hostMessage.stringValue = L10n.text(action == "snapshot" ? "Creating snapshot" : "Rebuilding index")
        updateControls()
        run { [weak self] in
            guard let self else { return }
            defer {
                maintainingHost = false
                hostActions.arrangedSubviews.compactMap { $0 as? NSButton }.forEach { $0.isEnabled = true }
                updateControls()
            }
            do {
                _ = try await client.maintainRecall(action)
                try Task.checkCancellation()
            } catch {
                hostMessage.stringValue = ""
                throw error
            }
            hostMessage.stringValue = L10n.text(action == "snapshot" ? "Snapshot created" : "Index rebuilt")
            let updated = try await client.get("/v1/recall/authority")
            try Task.checkCancellation()
            presentAuthority(updated)
        }
    }

    private func loadRecallResults() {
        let items = [URLQueryItem(name: "query", value: query.stringValue)]
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(route("/v1/recall/search", items))
            try Task.checkCancellation()
            presentAuthority(value)
            if value.text("connection") == "offline_copy" {
                authority.stringValue += "  ·  " + L10n.text("Offline copy")
            }
            knowledgeResults = (value["entries"].arrayValue ?? []).map {
                Row(id: $0.text("path"), title: $0.text("title") + "   ·   " + $0.text("scope"), detail: $0.text("snippet"))
            }
            rows = knowledgeResults
            results.reloadData()
        }
    }

    private func openRecall(_ row: Row) {
        detail.string = row.detail
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(route("/v1/recall/entry", [URLQueryItem(name: "path", value: row.id)]))
            try Task.checkCancellation()
            let entry = value["entry"]
            detail.string = value.text("connection") == "offline_copy"
                ? L10n.text("Offline copy") + "  ·  " + L10n.text("Revision") + " " + String(entry.integer("revision")) + "\n" + entry.text("title", fallback: row.id)
                : entry.text("content")
        }
    }

    private func loadInbox() {
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/recall/inbox")
            try Task.checkCancellation()
            presentInbox(value)
        }
    }

    private func presentInbox(_ value: WorkbenchJSON) {
        review.isHidden = true
        results.deselectAll(nil)
        detail.string = ""
        authority.stringValue = value.text("connection") == "disabled" ? L10n.text("Recall is disabled.") :
            value["frozen"].boolValue == true ? L10n.text("Read-only archive") : ""
        rows = (value["inbox"].arrayValue ?? []).map {
            Row(id: $0.text("id"), title: $0["draft"].text("title", fallback: $0["draft"].text("path")), detail: "")
        }
        results.reloadData()
    }

    private func openCapture(_ row: Row) {
        review.isHidden = true
        detail.string = ""
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/recall/inbox/" + segment(row.id))
            try Task.checkCancellation()
            let draft = value["capture"]["draft"]
            detail.string = draft.text("path") + "\n\n" + draft.text("content")
            review.isHidden = value["frozen"].boolValue == true
        }
    }

    @objc private func acceptCapture() { resolveCapture("accept") }
    @objc private func discardCapture() { resolveCapture("discard") }

    private func resolveCapture(_ action: String) {
        guard !review.isHidden, let row = selected(results, in: rows) else { return }
        review.isHidden = true
        run { [weak self] in
            guard let self else { return }
            do {
                _ = try await client.post("/v1/recall/inbox/" + segment(row.id), body: .object(["action": .string(action)]))
                let value = try await client.get("/v1/recall/inbox")
                try Task.checkCancellation()
                presentInbox(value)
            } catch {
                if !Task.isCancelled && selected(results, in: rows)?.id == row.id { review.isHidden = false }
                throw error
            }
        }
    }

    private func route(_ path: String, _ items: [URLQueryItem]) -> String {
        var components = URLComponents()
        components.path = path
        components.queryItems = items
        return path + (components.percentEncodedQuery.map { "?" + $0 } ?? "")
    }

    private func segment(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-_"))) ?? ""
    }
}
