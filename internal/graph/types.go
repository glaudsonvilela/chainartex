package graph

import "time"

type AuditStatus string

const (
	AuditPending         AuditStatus = "pending"
	AuditRunning         AuditStatus = "running"
	AuditWaitingApproval AuditStatus = "waiting_approval"
	AuditCompleted       AuditStatus = "completed"
	AuditFailed          AuditStatus = "failed"
	AuditPaused          AuditStatus = "paused"
	AuditWaitingInput    AuditStatus = "waiting_input"
)

type AuditSession struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	TargetPath      string      `json:"target_path"`
	Objective       string      `json:"objective"`
	Status          AuditStatus `json:"status"`
	CurrentTurn     int         `json:"current_turn"`
	MaxTurns        int         `json:"max_turns"`
	TokensUsed      int         `json:"tokens_used"`
	MaxTokenBudget  int         `json:"max_token_budget"`
	RequireApproval bool        `json:"require_approval"`
	HuntMode        bool        `json:"hunt_mode"`
	LLMProvider     string      `json:"llm_provider"`
	LLMModel        string      `json:"llm_model"`
	Summary         string      `json:"summary"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

// AssetNode represents an entity in the Protocol Asset Graph.
type AssetNode struct {
	ID       string         `json:"id"`
	AuditID  string         `json:"audit_id"`
	Type     string         `json:"type"` // contract, interface, library, role, token, oracle, function, invariant
	Name     string         `json:"name"`
	FilePath string         `json:"file_path"`
	Line     int            `json:"line"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// AssetEdge represents a relationship in the Protocol Asset Graph.
type AssetEdge struct {
	ID       string `json:"id"`
	AuditID  string `json:"audit_id"`
	SourceID string `json:"source_id"`
	TargetID string `json:"target_id"`
	Relation string `json:"relation"` // inherits, calls, uses_oracle, holds_token, guarded_by, writes_state
}

// ExplorationNode represents a cognitive node (goal, intent, fact, hint, hypothesis, test, finding, discarded) in the Exploration Graph.
type ExplorationNode struct {
	ID            string         `json:"id"`
	AuditID       string         `json:"audit_id"`
	ParentID      string         `json:"parent_id,omitempty"`
	AnchorAssetID string         `json:"anchor_asset_id,omitempty"` // ARTEX Anchor binding cognitive node -> AssetNode
	Worker        string         `json:"worker"`                    // planner, worker-1, worker-2, worker-3, recon, static, logic, economic, remediation
	Kind          string         `json:"kind"`                      // goal, intent, fact, hint, hypothesis, evidence, test_run, tool_run, invariant_run, finding, discarded
	Title         string         `json:"title"`
	Description   string         `json:"description"`
	Status        string         `json:"status"`   // pending, running, waiting_approval, confirmed, discarded, failed
	Severity      string         `json:"severity"` // critical, high, medium, low, info
	Category      string         `json:"category"` // logic, economic, oracle, rounding, reentrancy, access_control, accounting, invariant
	Confidence    float64        `json:"confidence"`
	Evidence      map[string]any `json:"evidence,omitempty"`
	Remediation   string         `json:"remediation,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// ExplorationEdge connects reasoning steps in the Exploration Graph.
type ExplorationEdge struct {
	ID       string `json:"id"`
	AuditID  string `json:"audit_id"`
	FromID   string `json:"from_id"`
	ToID     string `json:"to_id"`
	Relation string `json:"relation"` // decomposes, supports, refutes, verifies, remediates
}

// ChatMessage represents a message or inline autonomous tool card in the ARTEX-style chat console.
type ChatMessage struct {
	ID        int64          `json:"id"`
	AuditID   string         `json:"audit_id"`
	Role      string         `json:"role"`  // user | assistant | tool | system
	Agent     string         `json:"agent"` // user | planner | recon | static | logic | economic | remediation
	Kind      string         `json:"kind"`  // text | plan | tool_card | finding_card | approval | summary
	Title     string         `json:"title,omitempty"`
	Content   string         `json:"content"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// AuditEvent is streamed via SSE and persisted for full auditability.
type AuditEvent struct {
	ID        int64          `json:"id"`
	AuditID   string         `json:"audit_id"`
	Timestamp time.Time      `json:"timestamp"`
	Agent     string         `json:"agent"`
	Type      string         `json:"type"`
	Message   string         `json:"message"`
	Payload   map[string]any `json:"payload,omitempty"`
}

type AuditSnapshot struct {
	Session          AuditSession      `json:"session"`
	AssetNodes       []AssetNode       `json:"asset_nodes"`
	AssetEdges       []AssetEdge       `json:"asset_edges"`
	ExplorationNodes []ExplorationNode `json:"exploration_nodes"`
	ExplorationEdges []ExplorationEdge `json:"exploration_edges"`
	Messages         []ChatMessage     `json:"messages"`
	Events           []AuditEvent      `json:"events"`
}

// AuditDelta returns only messages and events created after the caller's cursors,
// avoiding full-snapshot reloads on large missions.
type AuditDelta struct {
	Session          AuditSession      `json:"session"`
	Messages         []ChatMessage     `json:"messages"`
	Events           []AuditEvent      `json:"events"`
	ExplorationNodes []ExplorationNode `json:"exploration_nodes,omitempty"`
	ExplorationEdges []ExplorationEdge `json:"exploration_edges,omitempty"`
	AssetNodeCount   int               `json:"asset_node_count"`
	AssetEdgeCount   int               `json:"asset_edge_count"`
	ExplorationCount int               `json:"exploration_count"`
}

// MissionCheckpoint persists each tool/action execution for crash recovery and idempotency.
type MissionCheckpoint struct {
	ID             string    `json:"id"`
	AuditID        string    `json:"audit_id"`
	Turn           int       `json:"turn"`
	Action         string    `json:"action"`
	IdempotencyKey string    `json:"idempotency_key"`
	ArgsHash       string    `json:"args_hash"`
	Status         string    `json:"status"` // started | completed | failed | interrupted
	ResultSummary  string    `json:"result_summary"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ProtocolRecord persists verified or candidate protocol deployments, proxies, and sources.
type ProtocolRecord struct {
	ID             string         `json:"id"`
	ProtocolName   string         `json:"protocol_name"`
	Slug           string         `json:"slug"`
	Chain          string         `json:"chain"`
	ChainID        int64          `json:"chain_id"`
	Address        string         `json:"address"`
	Role           string         `json:"role"`
	ProxyType      string         `json:"proxy_type,omitempty"`
	Implementation string         `json:"implementation,omitempty"`
	SourceProvider string         `json:"source_provider,omitempty"`
	RepoURL        string         `json:"repo_url,omitempty"`
	CommitRef      string         `json:"commit_ref,omitempty"`
	Verified       bool           `json:"verified"`
	ProvenanceURL  string         `json:"provenance_url,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// EvidenceRecord stores structured memory queryable by contract, hypothesis, block, and version.
type EvidenceRecord struct {
	ID              string    `json:"id"`
	AuditID         string    `json:"audit_id"`
	ContractName    string    `json:"contract_name"`
	ContractAddress string    `json:"contract_address"`
	HypothesisID    string    `json:"hypothesis_id"`
	BlockNumber     int64     `json:"block_number"`
	VersionTag      string    `json:"version_tag"`
	Kind            string    `json:"kind"` // onchain | code_digest | poc | judge | research | invariant
	Title           string    `json:"title"`
	Summary         string    `json:"summary"`
	ArtifactPath    string    `json:"artifact_path"`
	Confidence      float64   `json:"confidence"`
	CreatedAt       time.Time `json:"created_at"`
}

// BytecodeFingerprintRecord persists learned structural bytecode signatures across missions
// so the agent immediately recognizes previously audited templates, clones, or vulnerable families.
type BytecodeFingerprintRecord struct {
	Fingerprint    string    `json:"fingerprint"`
	CodeSize       int       `json:"code_size"`
	TemplateFamily string    `json:"template_family"`
	Verdict        string    `json:"verdict"` // safe_template | custom_defi | vulnerable_poc
	SampleAddress  string    `json:"sample_address"`
	Chain          string    `json:"chain"`
	TimesSeen      int       `json:"times_seen"`
	Notes          string    `json:"notes"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// AdversarialLesson persists cross-mission evolutionary learning: failed basic paths, compiler pitfalls,
// state anomalies observed, and creative multi-hop mutation strategies to prioritize next time.
type AdversarialLesson struct {
	ID                   string    `json:"id"`
	AuditID              string    `json:"audit_id"`
	PatternKey           string    `json:"pattern_key"`           // e.g. bytecode fingerprint, architecture tag, or selector group
	LessonType           string    `json:"lesson_type"`           // failed_basic_path | compiler_pitfall | state_anomaly | verified_exploit | creative_pivot
	StrategyTried        string    `json:"strategy_tried"`        // what path/sequence was attempted
	Outcome              string    `json:"outcome"`               // what guard blocked it or what state delta emerged
	NextCreativeMutation string    `json:"next_creative_mutation"` // concrete new path to try on similar contracts
	TimesApplied         int       `json:"times_applied"`
	CreatedAt            time.Time `json:"created_at"`
}
