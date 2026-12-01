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

// QuestHistoryMetrics counts observed lifecycle events across the full mission
// history. Legacy baselines are reported separately rather than reconstructed.
type QuestHistoryMetrics struct {
	Events             int `json:"events"`
	Created            int `json:"created"`
	LegacyBaselines    int `json:"legacy_baselines"`
	Claims             int `json:"claims"`
	Released           int `json:"released"`
	Recovered          int `json:"recovered"`
	ReturnedIncomplete int `json:"returned_incomplete"`
	ReviewRevocations  int `json:"review_revocations"`
}

// QuestAttemptObservation contains runtime counters for an actually returned
// worker attempt. Steps use the worker's existing counter; duration is wall
// time spent in that worker call. It is not a proof or a token/cost estimate.
type QuestAttemptObservation struct {
	Attempt        int    `json:"attempt"`
	Steps          int    `json:"steps"`
	DurationMS     int64  `json:"duration_ms"`
	TerminalReason string `json:"terminal_reason"`
}

type QuestAttemptRecord struct {
	QuestID string `json:"quest_id"`
	QuestAttemptObservation
	Disposition string `json:"disposition"`
	RecordedAt  string `json:"recorded_at"`
}

type QuestAttemptMetrics struct {
	Recorded   int   `json:"recorded"`
	Steps      int64 `json:"steps"`
	DurationMS int64 `json:"duration_ms"`
}

// QuestAttemptCoverage reconciles persisted counters with observed returns.
// Missing observations are neither zero-effort attempts nor proof failures.
type QuestAttemptCoverage struct {
	Claims                  int64 `json:"claims"`
	Observed                int64 `json:"observed"`
	Active                  int64 `json:"active"`
	Unobserved              int64 `json:"unobserved"`
	InconsistentTasks       int64 `json:"inconsistent_tasks"`
	RecordsOutsideCounter   int64 `json:"records_outside_counter"`
}
