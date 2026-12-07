import Foundation

struct WorkbenchTaskSummary: Equatable, Sendable {
    var id: String
    var title: String
    var status: String
    var outcome: String
    var summary: String
    var workspaceID: String
    var activeThreadID: String
    var steps: [String]
    var conditions: [String]
    var review: String
    var threads: [String]
    var raw: WorkbenchJSON

    init(json: WorkbenchJSON, threads threadJSON: WorkbenchJSON = .null) {
        let task = json["task"].isNull ? json : json["task"]
        id = task.firstText("id", "task_id")
        title = task.text("title", fallback: L10n.text("Task"))
        status = task.text("status", fallback: "unknown")
        outcome = task.text("outcome")
        summary = task.text("summary")
        workspaceID = task.text("workspace_id")
        activeThreadID = task.text("active_thread_id", fallback: "main")
        steps = task.values("steps").map { step in
            let title = step.text("title", fallback: step.prettyPrinted)
            return "\(WorkbenchFormatting.state(step.text("status")))  \(title)"
        }
        let conditionValues = task.values("conditions").isEmpty ? task.values("completion_conditions") : task.values("conditions")
        conditions = conditionValues.map { $0.stringValue ?? $0.text("text", fallback: $0.prettyPrinted) }
        let finalReview = task["final_review"]
        review = [finalReview.text("status"), finalReview.text("summary")].filter { !$0.isEmpty }.joined(separator: " · ")
        threads = threadJSON.values("threads").map { thread in
            let title = thread.text("title", fallback: thread.firstText("id", "thread_id"))
            return "\(title) · \(WorkbenchFormatting.state(thread.text("status")))"
        }
        raw = json
    }

    var progressText: String {
        let task = raw["task"].isNull ? raw : raw["task"]
        let rows = task.values("steps")
        let total = task["step_count"].int64Value.map(Int.init) ?? rows.count
        let completed = task["completed_step_count"].int64Value.map(Int.init)
            ?? task["completed_steps"].int64Value.map(Int.init)
            ?? rows.filter { $0.text("status") == "completed" }.count
        return L10n.format("Steps: %@ / %@", String(completed), String(total))
    }

    var detailText: String {
        var sections = [String]()
        sections.append(L10n.format("State: %@", String(describing: WorkbenchFormatting.state(status))))
        if !outcome.isEmpty { sections.append(L10n.format("Outcome: %@", String(describing: outcome))) }
        if !summary.isEmpty { sections.append("\n\(summary)") }
        if !steps.isEmpty { sections.append(L10n.text("\nSteps\n") + steps.joined(separator: "\n")) }
        if !conditions.isEmpty { sections.append(L10n.text("\nAcceptance criteria\n") + conditions.map { "• \($0)" }.joined(separator: "\n")) }
        if !threads.isEmpty { sections.append(L10n.text("\nThreads\n") + threads.joined(separator: "\n")) }
        if !review.isEmpty { sections.append(L10n.format("\nReview\n%@", String(describing: review))) }
        return sections.joined(separator: "\n")
    }
}
