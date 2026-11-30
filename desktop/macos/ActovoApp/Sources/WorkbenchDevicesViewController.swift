import AppKit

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
    }

    private struct InsertionTarget: Hashable {
        let device: String
        let conversation: String
        let task: String
        let thread: String
    }

    private struct Draft {
        let text: String
        let submission: String
    }

    var onOpenLocalConversation: ((String) -> Void)?

    private let client: WorkbenchAPIClient
    private let devices = NSTableView()
    private let results = NSTableView()
    private let query = NSSearchField()
    private let status = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let authority = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let detail = NSTextView()
    private let composer = WorkbenchUI.stack(.horizontal, spacing: 8)
    private let review = WorkbenchUI.stack(.horizontal, spacing: 8)
    private let composerText = NSTextField()
    private let composerReceipt = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 1)
    private lazy var composerSend = WorkbenchUI.button(L10n.text("Send supplement"), target: self, action: #selector(sendInsertion))
    private var insertionTarget: InsertionTarget?
    private var drafts: [InsertionTarget: Draft] = [:]
    private var loadingDevices = false
    private let tabs = NSSegmentedControl(labels: [L10n.text("Tasks"), L10n.text("Connection"), "Recall", L10n.text("Recall tasks"), L10n.text("Capture Inbox")], trackingMode: .selectOne, target: nil, action: nil)
    private lazy var search = WorkbenchUI.button(L10n.text("Search"), target: self, action: #selector(searchCurrent))
    private lazy var more = WorkbenchUI.button(L10n.text("More"), target: self, action: #selector(loadMore))
    private lazy var resultsScroll = scroll(for: results)
    private var endpoints: [Row] = []
    private var rows: [Row] = []
    private var request: Task<Void, Never>?
    private let coverage = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 1)
    private var snapshot = ""
    private var nextCursor = ""
    private var activeQuery = ""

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
        let deviceHeading = WorkbenchUI.label(L10n.text("Devices"), font: .systemFont(ofSize: 22, weight: .semibold))
        let devicesScroll = scroll(for: devices)
        side.addArrangedSubview(deviceHeading)
        side.addArrangedSubview(devicesScroll)
        sidebar.addSubview(side)
        side.pinEdges(to: sidebar, insets: NSEdgeInsets(top: 22, left: 16, bottom: 16, right: 16))
        devicesScroll.widthAnchor.constraint(equalTo: side.widthAnchor).isActive = true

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

        let input = WorkbenchUI.stack(.horizontal, spacing: 8)
        query.placeholderString = L10n.text("Search")
        query.target = self
        query.action = #selector(searchCurrent)
        query.widthAnchor.constraint(greaterThanOrEqualToConstant: 160).isActive = true
        input.addArrangedSubview(query)
        input.addArrangedSubview(search)
        input.addArrangedSubview(more)
        stack.addArrangedSubview(input)
        stack.addArrangedSubview(coverage)
        stack.addArrangedSubview(resultsScroll)
        resultsScroll.heightAnchor.constraint(equalToConstant: 170).isActive = true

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
        composerText.placeholderString = L10n.text("Supplement the remote task")
        composerText.setAccessibilityLabel(L10n.text("Supplement the remote task"))
        composer.addArrangedSubview(composerText)
        composer.addArrangedSubview(composerSend)
        stack.addArrangedSubview(composer)
        stack.addArrangedSubview(composerReceipt)
        composer.isHidden = true
        composerReceipt.isHidden = true
        review.addArrangedSubview(WorkbenchUI.button(L10n.text("Accept capture"), target: self, action: #selector(acceptCapture)))
        review.addArrangedSubview(WorkbenchUI.button(L10n.text("Discard capture"), target: self, action: #selector(discardCapture)))
        review.isHidden = true
        stack.addArrangedSubview(review)
        body.addSubview(stack)
        stack.pinEdges(to: body, insets: NSEdgeInsets(top: 22, left: 28, bottom: 20, right: 28))
        for arranged in [header as NSView, status, authority, resultsScroll, detailScroll, composer] {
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
        configure(results, name: L10n.text("Results"))
        view = root
        updateControls()
    }

    @objc func reload() {
        run { [weak self] in
            guard let self else { return }
            let previous = selected(devices, in: endpoints)?.id
            let value = try await client.get("/v1/peers")
            try Task.checkCancellation()
            endpoints = [Row(id: "", title: L10n.text("All devices"), detail: "")] + (value["peers"].arrayValue ?? []).map {
                Row(id: $0.text("id"), title: $0.text("display_name", fallback: $0.text("id")), detail: "")
            }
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
        request?.cancel()
        request = nil
    }

    private func run(_ operation: @escaping @MainActor () async throws -> Void) {
        stop()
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
        tableView === devices ? endpoints.count : rows.count
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let item = (tableView === devices ? endpoints : rows)[row]
        return WorkbenchUI.label(item.title, font: .systemFont(ofSize: 14))
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard let table = notification.object as? NSTableView else { return }
        if table === devices {
            if !loadingDevices { tabChanged() }
        } else if let row = selected(results, in: rows) {
            switch tabs.selectedSegment {
            case 2: openRecall(row)
            case 4: openCapture(row)
            default: openTask(row)
            }
        } else {
            review.isHidden = true
        }
    }

    @objc private func tabChanged() {
        stop()
        status.stringValue = ""
        authority.stringValue = ""
        detail.string = ""
        query.stringValue = ""
        clearResults()
        updateControls()
        switch tabs.selectedSegment {
        case 1: loadConnection()
        case 2: loadAuthority()
        case 4: loadInbox()
        default: loadTasks(append: false)
        }
    }

    private func clearResults() {
        rows.removeAll()
        snapshot = ""
        nextCursor = ""
        showComposer(for: nil)
        review.isHidden = true
        coverage.stringValue = ""
        coverage.toolTip = nil
        results.reloadData()
    }

    private func updateControls() {
        let connection = tabs.selectedSegment == 1
        let inbox = tabs.selectedSegment == 4
        authority.isHidden = tabs.selectedSegment != 2 && !inbox
        coverage.isHidden = tabs.selectedSegment != 0 && tabs.selectedSegment != 3
        query.isHidden = connection || inbox
        search.isHidden = connection || inbox
        resultsScroll.isHidden = connection
        more.isHidden = coverage.isHidden || nextCursor.isEmpty
    }

    @objc private func searchCurrent() {
        detail.string = ""
        clearResults()
        if tabs.selectedSegment == 2 { loadRecallResults() } else { loadTasks(append: false) }
    }

    @objc private func loadMore() { loadTasks(append: true) }

    private func loadTasks(append: Bool) {
        let recall = tabs.selectedSegment == 3
        let deviceID = selected(devices, in: endpoints)?.id ?? ""
        if !append { activeQuery = query.stringValue }
        let all = recall || deviceID.isEmpty
        let path = recall ? "/v1/recall/tasks" : all ? "/v1/peer-tasks" : "/v1/peers/\(segment(deviceID))/tasks"
        var items = [URLQueryItem(name: "limit", value: "50")]
        if append {
            items.append(URLQueryItem(name: "cursor", value: nextCursor))
            if !all { items.append(URLQueryItem(name: "snapshot", value: snapshot)) }
        }
        if !all || !append { items.append(URLQueryItem(name: "query", value: activeQuery)) }
        run { [weak self] in
            guard let self else { return }
            let response = try await client.get(route(path, items))
            try Task.checkCancellation()
            let localRecall = recall && response.text("connection") == "host"
            let value = recall ? response["task_directory"] : response
            if recall && value.objectValue == nil {
                coverage.stringValue = L10n.text("Recall is disabled.")
                return
            }
            rows += (value["tasks"].arrayValue ?? []).map {
                var sourceID = $0.text("source_id", fallback: deviceID)
                if localRecall && sourceID == "self" { sourceID = "" }
                let name = sourceID.isEmpty ? L10n.text("This device") : $0.text("source_name")
                var location = all ? "   ·   " + name : ""
                if $0.text("freshness") == "cached" { location += "   ·   " + L10n.text("Offline cache") }
                return Row(id: $0.text("conversation_id"), title: $0.text("title") + "   ·   " + $0.text("status") + location, detail: "", sourceID: sourceID, taskID: $0.text("task_id"),
                    identity: $0.text("device_id"), fromRecall: recall)
            }
            if all {
                let sources = value["coverage"].arrayValue ?? []
                let complete = sources.filter { $0.text("state") == "completed" }.count
                coverage.stringValue = L10n.format("%d of %d devices loaded", complete, sources.count)
                coverage.toolTip = sources.filter { $0.text("state") != "completed" }.map { source in
                    let label: String
                    switch source.text("state") {
                    case "partial": label = L10n.text("Partial results")
                    case "cached": label = L10n.text("Offline cache")
                    case "denied": label = L10n.text("Access denied")
                    default: label = L10n.text("Unavailable")
                    }
                    return source.text("source_name") + "   ·   " + label
                }.joined(separator: "\n")
            }
            snapshot = value.text("snapshot")
            nextCursor = value.text("next_cursor")
            results.reloadData()
            updateControls()
        }
    }

    private func loadConnection() {
        guard let device = selected(devices, in: endpoints), !device.id.isEmpty else { return }
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/peers/\(segment(device.id))/summary")
            try Task.checkCancellation()
            detail.string = [
                value.text("display_name", fallback: device.title),
                value.text("platform") + " / " + value.text("architecture"),
                "ACTOVO " + value.text("core_version"),
                "\(L10n.text("Tasks"))  \(value["task_count"].int64Value ?? 0)"
            ].joined(separator: "\n")
        }
    }

    private func openTask(_ row: Row) {
        showComposer(for: nil)
        guard !row.id.isEmpty else {
            detail.string = L10n.text("This task has no linked conversation.")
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
                    detail.string = L10n.text("Connect to the device that owns this task.")
                    return
                }
                let target = try await client.get("/v1/peers/\(segment(row.sourceID))/summary")
                try Task.checkCancellation()
                guard target.text("device_id") == row.identity else {
                    detail.string = L10n.text("Connect to the device that owns this task.")
                    return
                }
            }
            let path = "/v1/peers/\(segment(row.sourceID))/conversations/\(segment(row.id))"
            let conversation = try await client.get(path)
            let calls = try await client.get(path + "/calls")
            try Task.checkCancellation()
            if conversation["can_insert"].boolValue == true && conversation.text("task_id") == row.taskID {
                showComposer(for: InsertionTarget(device: row.sourceID, conversation: row.id,
                    task: row.taskID, thread: conversation.text("thread_id")))
            }
            detail.string = conversation.text("title") + "\n\n" + (calls["calls"].arrayValue ?? []).map {
                $0.text("tool") + "   ·   " + $0.text("status")
            }.joined(separator: "\n")
        }
    }

    private func showComposer(for target: InsertionTarget?) {
        if let previous = insertionTarget {
            let text = composerText.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
            if text.isEmpty {
                drafts.removeValue(forKey: previous)
            } else if drafts[previous]?.text != text {
                drafts[previous] = Draft(text: text, submission: UUID().uuidString)
            }
        }
        insertionTarget = target
        composerText.stringValue = target.flatMap { drafts[$0]?.text } ?? ""
        composer.isHidden = target == nil
        composerReceipt.stringValue = ""
        composerReceipt.isHidden = true
    }

    @objc private func sendInsertion() {
        guard let target = insertionTarget else { return }
        let text = composerText.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        let draft = drafts[target].flatMap { $0.text == text ? $0 : nil } ?? Draft(text: text, submission: UUID().uuidString)
        drafts[target] = draft
        composerSend.isEnabled = false
        run { [weak self] in
            guard let self else { return }
            defer { composerSend.isEnabled = true }
            let path = "/v1/peers/\(segment(target.device))/tasks/\(segment(target.task))/insertions"
            let result = try await client.post(path, body: .object([
                "submission_id": .string(draft.submission), "conversation_id": .string(target.conversation),
                "thread_id": .string(target.thread), "text": .string(draft.text)
            ]))
            try Task.checkCancellation()
            drafts.removeValue(forKey: target)
            guard insertionTarget == target else { return }
            if composerText.stringValue.trimmingCharacters(in: .whitespacesAndNewlines) == draft.text {
                composerText.stringValue = ""
            }
            composerReceipt.stringValue = L10n.format("Submitted · %@", result.text("status"))
            composerReceipt.isHidden = false
        }
    }

    private func loadAuthority() {
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/recall/authority")
            try Task.checkCancellation()
            authority.stringValue = value.text("connection") == "disabled" ? L10n.text("Recall is disabled.") :
                "\(value.text("authority_device_name"))  ·  \(value.text("connection"))  ·  \(value["store_revision"].int64Value ?? 0)"
            if value["frozen"].boolValue == true { authority.stringValue += "  ·  " + L10n.text("Read-only archive") }
        }
    }

    private func loadRecallResults() {
        let items = [URLQueryItem(name: "query", value: query.stringValue)]
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(route("/v1/recall/search", items))
            try Task.checkCancellation()
            rows = (value["entries"].arrayValue ?? []).map {
                Row(id: $0.text("path"), title: $0.text("title") + "   ·   " + $0.text("scope"), detail: $0.text("snippet"))
            }
            results.reloadData()
        }
    }

    private func openRecall(_ row: Row) {
        detail.string = row.detail
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(route("/v1/recall/entry", [URLQueryItem(name: "path", value: row.id)]))
            try Task.checkCancellation()
            detail.string = value["entry"].text("content")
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
