import AppKit

@MainActor
final class WorkbenchDevicesViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate {
    private struct Row {
        let id: String
        let title: String
        let detail: String
    }

    private let client: WorkbenchAPIClient
    private let devices = NSTableView()
    private let results = NSTableView()
    private let query = NSSearchField()
    private let status = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let authority = WorkbenchUI.label("", font: .systemFont(ofSize: 13), color: WorkbenchPalette.secondaryText, lines: 2)
    private let detail = NSTextView()
    private let tabs = NSSegmentedControl(labels: [L10n.text("Tasks"), L10n.text("Connection"), "Recall"], trackingMode: .selectOne, target: nil, action: nil)
    private lazy var search = WorkbenchUI.button(L10n.text("Search"), target: self, action: #selector(searchCurrent))
    private lazy var more = WorkbenchUI.button(L10n.text("More"), target: self, action: #selector(loadMore))
    private lazy var resultsScroll = scroll(for: results)
    private var endpoints: [Row] = []
    private var rows: [Row] = []
    private var request: Task<Void, Never>?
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
        body.addSubview(stack)
        stack.pinEdges(to: body, insets: NSEdgeInsets(top: 22, left: 28, bottom: 20, right: 28))
        for arranged in [header as NSView, status, authority, resultsScroll, detailScroll] {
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
            endpoints = (value["peers"].arrayValue ?? []).map {
                Row(id: $0.text("id"), title: $0.text("display_name", fallback: $0.text("id")), detail: "")
            }
            devices.reloadData()
            if let index = endpoints.firstIndex(where: { $0.id == previous }) {
                devices.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
            } else {
                devices.deselectAll(nil)
            }
            if value["enabled"].boolValue != true {
                detail.string = L10n.text("Peer monitoring is disabled.")
            } else if endpoints.isEmpty {
                detail.string = L10n.text("No remote devices are configured.")
            }
            if tabs.selectedSegment == 2 { loadAuthority() }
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
            tabChanged()
        } else if let row = selected(results, in: rows) {
            if tabs.selectedSegment == 2 { openRecall(row) } else { openTask(row) }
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
        default: loadTasks(append: false)
        }
    }

    private func clearResults() {
        rows.removeAll()
        snapshot = ""
        nextCursor = ""
        results.reloadData()
    }

    private func updateControls() {
        let connection = tabs.selectedSegment == 1
        authority.isHidden = tabs.selectedSegment != 2
        query.isHidden = connection
        search.isHidden = connection
        resultsScroll.isHidden = connection
        more.isHidden = tabs.selectedSegment != 0 || nextCursor.isEmpty
    }

    @objc private func searchCurrent() {
        detail.string = ""
        clearResults()
        if tabs.selectedSegment == 2 { loadRecallResults() } else { loadTasks(append: false) }
    }

    @objc private func loadMore() { loadTasks(append: true) }

    private func loadTasks(append: Bool) {
        guard let device = selected(devices, in: endpoints) else { return }
        if !append { activeQuery = query.stringValue }
        let items = [URLQueryItem(name: "limit", value: "50"), URLQueryItem(name: "query", value: activeQuery)]
            + (append ? [URLQueryItem(name: "snapshot", value: snapshot), URLQueryItem(name: "cursor", value: nextCursor)] : [])
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get(route("/v1/peers/\(segment(device.id))/tasks", items))
            try Task.checkCancellation()
            rows += (value["tasks"].arrayValue ?? []).map {
                Row(id: $0.text("conversation_id"), title: $0.text("title") + "   ·   " + $0.text("status"), detail: "")
            }
            snapshot = value.text("snapshot")
            nextCursor = value.text("next_cursor")
            results.reloadData()
            updateControls()
        }
    }

    private func loadConnection() {
        guard let device = selected(devices, in: endpoints) else { return }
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
        guard let device = selected(devices, in: endpoints) else { return }
        guard !row.id.isEmpty else {
            detail.string = L10n.text("This task has no linked conversation.")
            return
        }
        run { [weak self] in
            guard let self else { return }
            let path = "/v1/peers/\(segment(device.id))/conversations/\(segment(row.id))"
            let conversation = try await client.get(path)
            let calls = try await client.get(path + "/calls")
            try Task.checkCancellation()
            detail.string = conversation.text("title") + "\n\n" + (calls["calls"].arrayValue ?? []).map {
                $0.text("tool") + "   ·   " + $0.text("status")
            }.joined(separator: "\n")
        }
    }

    private func loadAuthority() {
        run { [weak self] in
            guard let self else { return }
            let value = try await client.get("/v1/recall/authority")
            try Task.checkCancellation()
            authority.stringValue = value.text("connection") == "disabled" ? L10n.text("Recall is disabled.") :
                "\(value.text("authority_device_name"))  ·  \(value.text("connection"))  ·  \(value["store_revision"].int64Value ?? 0)"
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
