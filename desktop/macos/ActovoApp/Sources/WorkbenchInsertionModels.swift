import Foundation

struct WorkbenchInsertion: Equatable, Identifiable, Sendable {
    let id: String
    var text: String
    var status: String
    var attempts: Int
    var receiptState: String
    var receiptType: String
    var manualRetryAvailable: Bool
    var automaticAttemptsRemaining: Int?
    var totalAttemptsRemaining: Int?
    var nextRetryAt: Date?
    var terminalReason: String
    var createdAt: Date?
    var expiresAt: Date?
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        id = json.firstText("insertion_id", "id")
        text = json.firstText("text", "message")
        status = json.text("status", fallback: "unknown")
        attempts = Int(max(json.integer("attempts"), json.integer("delivery_attempts")))
        receiptState = json.firstText("receipt_state", "ack_state", "delivery_state")
        receiptType = json.text("receipt_type")
        manualRetryAvailable = json.flag("manual_retry_available")
        automaticAttemptsRemaining = json["automatic_attempts_remaining"].int64Value.map(Int.init)
        totalAttemptsRemaining = json["total_attempts_remaining"].int64Value.map(Int.init)
        nextRetryAt = json.date("next_retry_at")
        terminalReason = json.firstText("delivery_reason", "terminal_reason", "reason", "error")
        createdAt = json.date("created_at")
        expiresAt = json.date("expires_at") ?? json.date("deadline")
        raw = json
    }

    var terminal: Bool {
        ["acknowledged", "failed", "expired", "cancelled", "canceled"].contains(status)
    }

    var receiptDescription: String {
        switch receiptType {
        case "receiver_receipt": return L10n.text("Receiver receipt (not model-context confirmation)")
        case "outer_forwarded": return L10n.text("Host forwarded (model context unconfirmed)")
        case "host_context_committed": return L10n.text("Host confirmed model-context commit (not execution completion)")
        case "", "none": return L10n.text("Receipt unconfirmed")
        default: return L10n.format("Unknown receipt type: %@", String(describing: receiptType))
        }
    }

    var detailText: String {
        var values = [WorkbenchFormatting.state(status), receiptDescription]
        if !receiptState.isEmpty { values.append(L10n.format("Receipt: %@", String(describing: receiptState))) }
        if attempts > 0 { values.append(L10n.format("Attempts: %@", String(describing: attempts))) }
        if let automaticAttemptsRemaining { values.append(L10n.format("Automatic attempts remaining: %@", String(describing: automaticAttemptsRemaining))) }
        if let totalAttemptsRemaining { values.append(L10n.format("Total attempts remaining: %@", String(describing: totalAttemptsRemaining))) }
        if let nextRetryAt { values.append(L10n.format("Eligible retry time: %@", String(describing: WorkbenchFormatting.clock(nextRetryAt)))) }
        if let expiresAt { values.append(L10n.format("Expires: %@", String(describing: WorkbenchFormatting.clock(expiresAt)))) }
        if !terminalReason.isEmpty { values.append(terminalReason) }
        return values.joined(separator: " · ")
    }
}

struct WorkbenchInsertionPage: Equatable, Sendable {
    var serverNow: Date?
    var items: [WorkbenchInsertion]
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON) {
        serverNow = json.date("server_now")
        items = json.values("insertions").map(WorkbenchInsertion.init)
        raw = json
    }

    static let empty = WorkbenchInsertionPage(json: .object(["insertions": .array([])]))
}
