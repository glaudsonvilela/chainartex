package graph

// Quest is a durable unit of cooperative investigation. Credit is derived from
// reviewed graph evidence, never from an agent-supplied score.
type Quest struct {
	ID        string `json:"id"`
	AuditID   string `json:"audit_id"`
	ParentID  string `json:"parent_id"`
	TargetDir string `json:"target_dir"`
	File      string `json:"file"`
	Title     string `json:"title"`
	Focus     string `json:"focus"`
	Category  string `json:"category"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	Attempts  int    `json:"attempts"`
	Owner     string `json:"owner"`
	Result    string `json:"result"`
	UpdatedAt string `json:"updated_at"`
}

// QuestEvent is a persisted observation of a task state change, not evidence
// of the correctness of the underlying investigation.
type QuestEvent struct {
	Sequence       int64  `json:"sequence"`
	QuestID        string `json:"quest_id"`
	Kind           string `json:"kind"`
	PreviousStatus string `json:"previous_status"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	Result         string `json:"result"`
	RecordedAt     string `json:"recorded_at"`
}
