package peer

import "time"

const Version = 1

const (
	ScopeMonitor = "peer.monitor"
	ScopeDetail  = "peer.detail"
	ScopeInsert  = "peer.interact.insert"
	ScopeStop    = "peer.interact.stop"
)

type Identity struct {
	DeviceID        string `json:"device_id"`
	DisplayName     string `json:"display_name"`
	Platform        string `json:"platform"`
	Architecture    string `json:"architecture"`
	PublicKey       string `json:"public_key"`
	ProtocolVersion int    `json:"protocol_version"`
}

type Summary struct {
	Identity
	CoreVersion string    `json:"core_version"`
	TaskCount   int       `json:"task_count"`
	ActiveCount int       `json:"active_count"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Task struct {
	DeviceID       string    `json:"device_id"`
	TaskID         string    `json:"task_id"`
	ConversationID string    `json:"conversation_id,omitempty"`
	WorkspaceID    string    `json:"workspace_id,omitempty"`
	Title          string    `json:"title"`
	Project        string    `json:"project,omitempty"`
	PlanCompleted  int       `json:"plan_completed,omitempty"`
	PlanTotal      int       `json:"plan_total,omitempty"`
	Status         string    `json:"status"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type TaskPage struct {
	Tasks      []Task `json:"tasks"`
	Snapshot   string `json:"snapshot"`
	NextCursor string `json:"next_cursor,omitempty"`
	Platform   string `json:"platform,omitempty"`
}

type DirectoryTask struct {
	Task
	Freshness  string `json:"freshness,omitempty"`
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
}

type DirectoryCoverage struct {
	SourceID   string    `json:"source_id"`
	SourceName string    `json:"source_name"`
	State      string    `json:"state"`
	Platform   string    `json:"platform,omitempty"`
	FetchedAt  time.Time `json:"fetched_at,omitzero"`
	Reason     string    `json:"reason,omitempty"`
	NextStep   string    `json:"next_step,omitempty"`
}

type DirectoryCoverageTotals struct {
	Requested   int `json:"requested"`
	Completed   int `json:"completed"`
	Unavailable int `json:"unavailable"`
	Denied      int `json:"denied"`
	Partial     int `json:"partial"`
	Cached      int `json:"cached"`
}

type DirectoryPage struct {
	QueryRevision  string                  `json:"query_revision"`
	Tasks          []DirectoryTask         `json:"tasks"`
	Coverage       []DirectoryCoverage     `json:"coverage"`
	CoverageTotals DirectoryCoverageTotals `json:"coverage_totals,omitzero"`
	NextCursor     string                  `json:"next_cursor,omitempty"`
}

type Conversation struct {
	DeviceID          string     `json:"device_id,omitempty"`
	CanInsert         bool       `json:"can_insert,omitempty"`
	CanCheckInsertion bool       `json:"can_check_insertion,omitempty"`
	ID                string     `json:"conversation_id"`
	Title             string     `json:"title"`
	TaskID            string     `json:"task_id,omitempty"`
	ThreadID          string     `json:"thread_id,omitempty"`
	WorkspaceID       string     `json:"-"`
	WorkspaceName     string     `json:"workspace_name,omitempty"`
	TaskTitle         string     `json:"task_title,omitempty"`
	SummaryTaskID     string     `json:"summary_task_id,omitempty"`
	TaskStatus        string     `json:"task_status,omitempty"`
	RunStatus         string     `json:"run_status,omitempty"`
	Plan              []PlanStep `json:"plan,omitempty"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type PlanStep struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

type Call struct {
	ID           string            `json:"id"`
	Tool         string            `json:"tool"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Sequence     uint64            `json:"sequence"`
	StartedAt    time.Time         `json:"started_at,omitzero"`
	ElapsedMS    int64             `json:"elapsed_ms,omitempty"`
	Server       string            `json:"server,omitempty"`
	ToolRoute    string            `json:"tool_route,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
	FileMutation bool              `json:"file_mutation,omitempty"`
	Continuation *ContinuationPage `json:"continuation_page,omitempty"`
}

type ContinuationPage struct {
	ChainID      string `json:"chain_id"`
	OriginCallID string `json:"origin_call_id"`
	SourceTool   string `json:"source_tool"`
	ItemIndex    int    `json:"item_index"`
	ByteOffset   int    `json:"byte_offset"`
}

type ConversationCalls struct {
	Calls      []Call       `json:"calls"`
	Insertions []Supplement `json:"insertions,omitempty"`
	NextBefore uint64       `json:"next_before,omitempty"`
	Latest     uint64       `json:"latest"`
	HasMore    bool         `json:"has_more"`
}

type Supplement struct {
	ID          string    `json:"insertion_id"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	ReceiptType string    `json:"receipt_type,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Insertion struct {
	TargetDeviceID string `json:"target_device_id,omitempty"`
	SubmissionID   string `json:"submission_id"`
	ConversationID string `json:"conversation_id"`
	ThreadID       string `json:"thread_id"`
	Text           string `json:"text"`
}

type InsertionReceipt struct {
	ID     string `json:"insertion_id,omitempty"`
	Status string `json:"status"`
}
