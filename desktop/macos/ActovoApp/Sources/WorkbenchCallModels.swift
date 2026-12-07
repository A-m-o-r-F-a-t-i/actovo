import Foundation

struct WorkbenchCall: Equatable, Identifiable, Sendable {
    let id: String
    var conversationID: String
    var taskID: String
    var threadID: String
    var parentCallID: String
    var approvalID: String
    var toolName: String
    var title: String
    var kind: String
    var status: String
    var sequence: UInt64
    var createdAt: Date?
    var updatedAt: Date?
    var command: String
    var workdir: String
    var summary: String
    var requestText: String
    var responseText: String
    var outputPayloadSource: String
    var progressText: String
    var timingText: String
    var fileEditText: String
    var toolExecutionText: String
    var isInsertion: Bool
    var canStop: Bool
    var needsApproval: Bool
    var canRetry: Bool
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        let insertionID = json.text("insertion_id")
        let callID = json.text("call_id")
        id = insertionID.isEmpty ? callID : insertionID
        conversationID = json.text("conversation_id")
        taskID = json.text("task_id")
        threadID = json.text("thread_id")
        parentCallID = json.text("parent_call_id")
        approvalID = json.text("approval_id")
        toolName = json.text("tool_name")
        kind = json.text("kind")
        status = json.text("status", fallback: "unknown")
        sequence = max(json.unsigned("updated_seq"), json.unsigned("created_seq"))
        createdAt = json.date("created_at") ?? json.date("started_at")
        updatedAt = json.date("last_activity_at") ?? json.date("completed_at")
        command = json.text("display_command")
        workdir = json.text("workdir")
        let outputStates: [String?] = [
            json["operation"]["ok"].boolValue == false ? L10n.text("Operation failed") : nil,
            json["capture"]["complete"].boolValue == false ? L10n.text("Source capture incomplete") : nil,
            json["projection"]["complete"].boolValue == false ? L10n.text("Partial model preview") : nil,
            json["delivery"]["continuation_required"].boolValue == true ? L10n.text("Required context has more pages") : nil
        ]
        summary = ([json.firstText("summary", "message"), Self.executionSummary(json["tool_execution"])] + outputStates.compactMap { $0 }).filter { !$0.isEmpty }.joined(separator: " · ")
        isInsertion = !insertionID.isEmpty || kind.hasPrefix("insertion.") || toolName == "conversation.insertion"
        let originalTitle = json.firstText("display_title", "activity_label", "title")
        if isInsertion {
            title = L10n.text("User supplement")
        } else if !originalTitle.isEmpty {
            title = originalTitle
        } else if !toolName.isEmpty {
            title = WorkbenchFormatting.toolTitle(toolName)
        } else {
            title = L10n.text("Execution record")
        }
        requestText = Self.payloadText(json["request"])
        outputPayloadSource = json["output_source"].isNull ? "response" : "source"
        let response = outputPayloadSource == "source" ? json["output_source"] : json["response"]
        responseText = Self.payloadText(response)
        let stdout = json.text("output_preview")
        let stderr = json.text("stderr_preview")
        progressText = stdout + (stderr.isEmpty ? "" : (stdout.isEmpty ? "" : "\n\n") + "[stderr]\n" + stderr)
        if responseText.isEmpty { responseText = progressText }
        timingText = Self.timing(json)
        fileEditText = Self.fileEdit(json["file_edit"])
        toolExecutionText = Self.executionDetails(json)
        canStop = !isInsertion && ["created", "running", "pending_approval"].contains(status)
        needsApproval = !isInsertion && status == "pending_approval" && !approvalID.isEmpty
        canRetry = !isInsertion && ["failed", "cancelled"].contains(status)
        raw = json
    }

    private static func executionSummary(_ detail: WorkbenchJSON) -> String {
        guard !detail.isNull else { return "" }
        var fields = [String]()
        let catalog = detail.text("catalog_state")
        if !catalog.isEmpty && catalog != "fresh" { fields.append("catalog_state: \(catalog)") }
        let route = detail.text("route_status")
        if ["blocked", "incomplete", "ambiguous"].contains(route) { fields.append("route_status: \(route)") }
        let next = detail["required_action"].text("tool")
        if !next.isEmpty { fields.append("required_action: \(next)") }
        let recovery = detail["recovery"].text("state")
        if !recovery.isEmpty { fields.append("recovery: \(recovery)") }
        if detail.flag("host_refresh_required") { fields.append("host_refresh_required: true") }
        return fields.joined(separator: " · ")
    }

    // Technical identifiers stay verbatim; absence in a historical record is
    // not converted into a successful result or a zero-valued measurement.
    private static func executionDetails(_ call: WorkbenchJSON) -> String {
        let detail = call["tool_execution"]
        var fields = [String]()
        for key in ["server", "qualified_name", "catalog_revision", "catalog_state", "match_kind", "route_status", "operation_status", "effect_state", "error_kind", "origin_call_id"] {
            let text = detail.text(key)
            if !text.isEmpty { fields.append("\(key): \(text)") }
        }
        for key in ["execution_performed", "retry_safe", "host_refresh_required"] {
            if let flag = detail[key].boolValue { fields.append("\(key): \(flag)") }
        }
        if detail["origin_call_id"].isNull && !call.text("retry_of_call_id").isEmpty {
            fields.append("origin_call_id: \(call.text("retry_of_call_id"))")
        }
        if let count = detail["repeat_count"].int64Value, count > 1 { fields.append("repeat_count: \(count)") }
        let action = detail["required_action"]
        for key in ["category", "tool", "reason_code", "arguments"] {
            let text = action.text(key)
            if !text.isEmpty && text != "null" { fields.append("required_action.\(key): \(text)") }
        }
        if action.flag("arguments_truncated") { fields.append("required_action.arguments_truncated: true") }
        let recovery = detail["recovery"]
        for key in ["state", "call_id", "retry_call_id", "skill_ref", "expires_at", "claimed_at", "consumed_at"] {
            let text = recovery.text(key)
            if !text.isEmpty { fields.append("recovery.\(key): \(text)") }
        }
        if call.flag("routine_observation") { fields.append("routine_observation: true") }
        return fields.joined(separator: "\n")
    }

    private static func payloadText(_ value: WorkbenchJSON) -> String {
        if value.isNull { return "" }
        if let text = value.stringValue { return text }
        if let inline = value.optionalText("inline") { return inline }
        if let text = value.optionalText("text") { return text }
        if let reference = value.optionalText("ref") {
            let bytes = value.integer("bytes")
            return bytes > 0 ? L10n.format("External payload: %@ · %@ bytes", String(describing: reference), String(describing: bytes)) : L10n.format("External payload: %@", String(describing: reference))
        }
        // Retained payloads often include a large preview beside their stable
        // reference. The detail pane must not expand that preview eagerly.
        if let preview = value.optionalText("preview") { return preview }
        return value.prettyPrinted
    }

    private static func timing(_ value: WorkbenchJSON) -> String {
        let rows: [(String, Int64)] = [
            ("RPC", value.integer("rpc_elapsed_ms", fallback: -1)),
            (L10n.text("Execution"), value.integer("execution_elapsed_ms", fallback: -1)),
            (L10n.text("Wait"), value.integer("wait_elapsed_ms", fallback: -1)),
            (L10n.text("Operation"), value.integer("operation_elapsed_ms", fallback: -1)),
            (L10n.text("Process"), value.integer("process_elapsed_ms", fallback: -1)),
            (L10n.text("Total"), value.integer("elapsed_ms", fallback: -1))
        ]
        let available = rows.filter { $0.1 >= 0 }
        if available.isEmpty { return L10n.text("Timing was not recorded.") }
        return available.map { "\($0.0)：\(String(format: "%.3f s", Double($0.1) / 1000))" }.joined(separator: "\n")
    }

    private static func fileEdit(_ value: WorkbenchJSON) -> String {
        guard !value.isNull else { return L10n.text("File-change details were not recorded.") }
        var lines = [String]()
        let action = value.text("action")
        let path = value.text("path")
        if !action.isEmpty { lines.append(L10n.format("Operation: %@", String(describing: action))) }
        if !path.isEmpty { lines.append(L10n.format("Target: %@", String(describing: path))) }
        if let changed = value.optionalFlag("changed") { lines.append(L10n.format("Actually changed: %@", String(describing: changed ? L10n.text("Yes") : L10n.text("No")))) }
        if value.optionalText("stats_state") != nil { lines.append(L10n.format("Statistics: %@", String(describing: value.text("stats_state")))) }
        if !value["insertions"].isNull || !value["deletions"].isNull {
            lines.append(L10n.format("Added/deleted: %@ / %@", value["insertions"].int64Value.map(String.init) ?? "—", value["deletions"].int64Value.map(String.init) ?? "—"))
        }
        for file in value.values("affected_files") {
            lines.append("• \(file.text("path"))  +\(file["insertions"].int64Value.map(String.init) ?? "—") −\(file["deletions"].int64Value.map(String.init) ?? "—")")
        }
        for key in ["operation_status", "effect_state", "phase", "error_kind"] {
            let text = value.text(key)
            if !text.isEmpty { lines.append("\(key): \(text)") }
        }
        if let safe = value["retry_safe"].boolValue { lines.append("retry_safe: \(safe)") }
        let diff = value.text("diff_preview")
        if !diff.isEmpty { lines.append("\n" + diff) }
        return lines.isEmpty ? value.prettyPrinted : lines.joined(separator: "\n")
    }

    var stateText: String { WorkbenchFormatting.state(status) }

    var metadataText: String {
        var values = [stateText]
        if let createdAt { values.append(WorkbenchFormatting.clock(createdAt)) }
        if !toolName.isEmpty { values.append(toolName) }
        return values.joined(separator: " · ")
    }

    var technicalRecordText: String {
        var lines = [String]()
        for key in ["call_id", "conversation_id", "parent_call_id", "request_id", "tool_name", "status", "error_code"] {
            let value = raw.text(key)
            if !value.isEmpty { lines.append("\(key): \(value)") }
        }
        for (label, payload) in [("request", raw["request"]), ("response", raw["response"]), ("output_source", raw["output_source"])] {
            if let reference = payload.optionalText("ref") {
                let bytes = payload.integer("bytes")
                lines.append(bytes > 0 ? "\(label): \(reference) · \(bytes) bytes" : "\(label): \(reference)")
            } else if let text = payload.stringValue {
                lines.append("\(label): inline · \(text.count) characters")
            } else if !payload.isNull {
                lines.append("\(label): inline")
            }
        }
        for key in ["operation", "capture", "projection", "delivery"] {
            let value = raw[key]
            if !value.isNull { lines.append("\(key): \(value.prettyPrinted)") }
        }
        return lines.joined(separator: "\n")
    }
}

struct WorkbenchCallPage: Equatable, Sendable {
    var calls: [WorkbenchCall]
    var hasMore: Bool
    var nextBefore: UInt64
    var latestSequence: UInt64
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        calls = json.values("calls").map(WorkbenchCall.init)
        hasMore = json.flag("has_more")
        nextBefore = json.unsigned("next_before")
        latestSequence = max(json.unsigned("latest_seq"), json.unsigned("cursor"))
        raw = json
    }

    static let empty = WorkbenchCallPage(json: .object(["calls": .array([])]))
}
