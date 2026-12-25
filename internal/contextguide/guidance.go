// Package contextguide owns context acquisition and revision reuse guidance.
package contextguide

const TaskUsageGuidance = "For work with multiple meaningful steps, several files, builds or external waits, or work that might be interrupted, reuse the current task binding or load_tool_bundle with task-lifecycle. Find a matching task and use task__resume before creating a new one with a goal, steps and completion conditions. Maintain update_plan when progress changes. Use task__checkpoint at milestones and before waiting, recording completed work, the next action, relevant revisions and blockers. Record a genuine blocker with task__block. Check completion conditions with task__final_review before task__complete. Keep one-step questions and routine reads outside task tracking."

const Reuse = "Call workspace_context when the device, workspace or required rules are missing or changed. The first-page Bootstrap supports routing; use the exact continuation cursor only for needed details. Reuse the delivered context_revision. After context loss use force_refresh."
const Description = "Get workspace rules, Git state, tasks and available capabilities. The first page keeps workspace and tool routes. Follow next_cursor for needed details; omitting cursor never advances an existing page sequence; unrelated work may continue. Omitted workdir inherits the conversation workspace."
