package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"chainartex/internal/graph"
	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=ON")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS audits (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		target_path TEXT NOT NULL,
		objective TEXT NOT NULL,
		status TEXT NOT NULL,
		current_turn INTEGER NOT NULL DEFAULT 0,
		max_turns INTEGER NOT NULL DEFAULT 14,
		tokens_used INTEGER NOT NULL DEFAULT 0,
		max_token_budget INTEGER NOT NULL DEFAULT 120000,
		require_approval INTEGER NOT NULL DEFAULT 0,
		llm_provider TEXT NOT NULL,
		llm_model TEXT NOT NULL,
		summary TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS asset_nodes (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		type TEXT NOT NULL,
		name TEXT NOT NULL,
		file_path TEXT NOT NULL DEFAULT '',
		line INTEGER NOT NULL DEFAULT 0,
		metadata_json TEXT NOT NULL DEFAULT '{}',
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS asset_edges (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		source_id TEXT NOT NULL,
		target_id TEXT NOT NULL,
		relation TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS exploration_nodes (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		parent_id TEXT NOT NULL DEFAULT '',
		anchor_asset_id TEXT NOT NULL DEFAULT '',
		worker TEXT NOT NULL,
		kind TEXT NOT NULL,
		title TEXT NOT NULL,
		description TEXT NOT NULL,
		status TEXT NOT NULL,
		severity TEXT NOT NULL DEFAULT 'info',
		category TEXT NOT NULL DEFAULT 'logic',
		confidence REAL NOT NULL DEFAULT 0.5,
		evidence_json TEXT NOT NULL DEFAULT '{}',
		remediation TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS exploration_edges (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		from_id TEXT NOT NULL,
		to_id TEXT NOT NULL,
		relation TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS chat_messages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		audit_id TEXT NOT NULL,
		role TEXT NOT NULL,
		agent TEXT NOT NULL,
		kind TEXT NOT NULL DEFAULT 'text',
		title TEXT NOT NULL DEFAULT '',
		content TEXT NOT NULL,
		metadata_json TEXT NOT NULL DEFAULT '{}',
		timestamp TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		audit_id TEXT NOT NULL,
		timestamp TEXT NOT NULL,
		agent TEXT NOT NULL,
		type TEXT NOT NULL,
		message TEXT NOT NULL,
		payload_json TEXT NOT NULL DEFAULT '{}',
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_asset_nodes_audit ON asset_nodes(audit_id);
	CREATE INDEX IF NOT EXISTS idx_exploration_nodes_audit ON exploration_nodes(audit_id);
	CREATE INDEX IF NOT EXISTS idx_chat_messages_audit ON chat_messages(audit_id);
	CREATE INDEX IF NOT EXISTS idx_events_audit ON events(audit_id);

	CREATE TABLE IF NOT EXISTS mission_checkpoints (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		turn INTEGER NOT NULL DEFAULT 0,
		action TEXT NOT NULL,
		idempotency_key TEXT NOT NULL,
		args_hash TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		result_summary TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE,
		UNIQUE(audit_id, idempotency_key)
	);
	CREATE INDEX IF NOT EXISTS idx_checkpoints_audit ON mission_checkpoints(audit_id);

	CREATE TABLE IF NOT EXISTS protocol_registry (
		id TEXT PRIMARY KEY,
		protocol_name TEXT NOT NULL,
		slug TEXT NOT NULL DEFAULT '',
		chain TEXT NOT NULL DEFAULT '',
		chain_id INTEGER NOT NULL DEFAULT 0,
		address TEXT NOT NULL,
		role TEXT NOT NULL DEFAULT '',
		proxy_type TEXT NOT NULL DEFAULT '',
		implementation TEXT NOT NULL DEFAULT '',
		source_provider TEXT NOT NULL DEFAULT '',
		repo_url TEXT NOT NULL DEFAULT '',
		commit_ref TEXT NOT NULL DEFAULT '',
		verified INTEGER NOT NULL DEFAULT 0,
		provenance_url TEXT NOT NULL DEFAULT '',
		metadata_json TEXT NOT NULL DEFAULT '{}',
		updated_at TEXT NOT NULL,
		UNIQUE(chain_id, address)
	);
	CREATE INDEX IF NOT EXISTS idx_registry_name ON protocol_registry(protocol_name);

	CREATE TABLE IF NOT EXISTS evidence_records (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL,
		contract_name TEXT NOT NULL DEFAULT '',
		contract_address TEXT NOT NULL DEFAULT '',
		hypothesis_id TEXT NOT NULL DEFAULT '',
		block_number INTEGER NOT NULL DEFAULT 0,
		version_tag TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		title TEXT NOT NULL,
		summary TEXT NOT NULL,
		artifact_path TEXT NOT NULL DEFAULT '',
		confidence REAL NOT NULL DEFAULT 0.5,
		created_at TEXT NOT NULL,
		FOREIGN KEY(audit_id) REFERENCES audits(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_evidence_audit ON evidence_records(audit_id);
	CREATE INDEX IF NOT EXISTS idx_evidence_contract ON evidence_records(audit_id, contract_name);

	CREATE TABLE IF NOT EXISTS bytecode_fingerprints (
		fingerprint TEXT PRIMARY KEY,
		code_size INTEGER NOT NULL DEFAULT 0,
		template_family TEXT NOT NULL DEFAULT '',
		verdict TEXT NOT NULL DEFAULT 'custom_defi',
		sample_address TEXT NOT NULL DEFAULT '',
		chain TEXT NOT NULL DEFAULT '',
		times_seen INTEGER NOT NULL DEFAULT 1,
		notes TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS adversarial_lessons (
		id TEXT PRIMARY KEY,
		audit_id TEXT NOT NULL DEFAULT '',
		pattern_key TEXT NOT NULL,
		lesson_type TEXT NOT NULL,
		strategy_tried TEXT NOT NULL,
		outcome TEXT NOT NULL,
		next_creative_mutation TEXT NOT NULL DEFAULT '',
		times_applied INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		UNIQUE(pattern_key, strategy_tried)
	);
	CREATE INDEX IF NOT EXISTS idx_lessons_pattern ON adversarial_lessons(pattern_key);
	CREATE INDEX IF NOT EXISTS idx_lessons_type ON adversarial_lessons(lesson_type);
	`
	_, err := s.db.Exec(schema + questSchema)
	if err != nil {
		return err
	}
	// Non-destructive migration for existing SQLite databases created before anchor_asset_id
	_, _ = s.db.Exec(`ALTER TABLE exploration_nodes ADD COLUMN anchor_asset_id TEXT NOT NULL DEFAULT ''`)
	// Check the schema before altering so reopening an existing database is safe.
	rows, err := s.db.Query(`PRAGMA table_info(audits)`)
	if err != nil {
		return err
	}
	hasHuntMode := false
	for rows.Next() {
		var cid, notNull, primary int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			rows.Close()
			return err
		}
		if name == "hunt_mode" {
			hasHuntMode = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !hasHuntMode {
		// Existing missions keep their historical setting; new missions choose it explicitly.
		if _, err = s.db.Exec(`ALTER TABLE audits ADD COLUMN hunt_mode INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateAudit(a graph.AuditSession) error {
	now := time.Now().UTC()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	reqApp := 0
	if a.RequireApproval {
		reqApp = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO audits (
			id, name, target_path, objective, status, current_turn, max_turns,
			tokens_used, max_token_budget, require_approval, llm_provider, llm_model,
			summary, created_at, updated_at, hunt_mode
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Name, a.TargetPath, a.Objective, string(a.Status), a.CurrentTurn, a.MaxTurns,
		a.TokensUsed, a.MaxTokenBudget, reqApp, a.LLMProvider, a.LLMModel,
		a.Summary, a.CreatedAt.Format(time.RFC3339Nano), a.UpdatedAt.Format(time.RFC3339Nano), a.HuntMode,
	)
	return err
}

func (s *Store) UpdateAudit(a graph.AuditSession) error {
	a.UpdatedAt = time.Now().UTC()
	reqApp := 0
	if a.RequireApproval {
		reqApp = 1
	}
	_, err := s.db.Exec(`
		UPDATE audits SET
			status = ?, current_turn = ?, max_turns = ?, tokens_used = ?, max_token_budget = ?,
			require_approval = ?, summary = ?, updated_at = ?, objective = ?, hunt_mode = ?
		WHERE id = ?`,
		string(a.Status), a.CurrentTurn, a.MaxTurns, a.TokensUsed, a.MaxTokenBudget,
		reqApp, a.Summary, a.UpdatedAt.Format(time.RFC3339Nano), a.Objective, a.HuntMode, a.ID,
	)
	return err
}

func (s *Store) GetAudit(id string) (graph.AuditSession, error) {
	row := s.db.QueryRow(`
		SELECT id, name, target_path, objective, status, current_turn, max_turns,
		       tokens_used, max_token_budget, require_approval, llm_provider, llm_model,
		       summary, created_at, updated_at, hunt_mode
		FROM audits WHERE id = ?`, id)
	return scanAudit(row)
}

// DeleteAudit removes the session and its related history via foreign-key cascades.
// Target repositories and workspace files are left untouched.
func (s *Store) DeleteAudit(id string) error {
	result, err := s.db.Exec(`DELETE FROM audits WHERE id = ?`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListAudits() ([]graph.AuditSession, error) {
	rows, err := s.db.Query(`
		SELECT id, name, target_path, objective, status, current_turn, max_turns,
		       tokens_used, max_token_budget, require_approval, llm_provider, llm_model,
		       summary, created_at, updated_at, hunt_mode
		FROM audits ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]graph.AuditSession, 0)
	for rows.Next() {
		a, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAudit(sc scanner) (graph.AuditSession, error) {
	var a graph.AuditSession
	var status, createdAt, updatedAt string
	var reqApp int
	err := sc.Scan(
		&a.ID, &a.Name, &a.TargetPath, &a.Objective, &status, &a.CurrentTurn, &a.MaxTurns,
		&a.TokensUsed, &a.MaxTokenBudget, &reqApp, &a.LLMProvider, &a.LLMModel,
		&a.Summary, &createdAt, &updatedAt, &a.HuntMode,
	)
	if err != nil {
		return a, err
	}
	a.Status = graph.AuditStatus(status)
	a.RequireApproval = reqApp == 1
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	a.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return a, nil
}

func (s *Store) UpsertAssetNode(n graph.AssetNode) error {
	meta, _ := json.Marshal(n.Metadata)
	if len(meta) == 0 || string(meta) == "null" {
		meta = []byte("{}")
	}
	_, err := s.db.Exec(`
		INSERT INTO asset_nodes (id, audit_id, type, name, file_path, line, metadata_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			type = excluded.type,
			name = excluded.name,
			file_path = excluded.file_path,
			line = excluded.line,
			metadata_json = excluded.metadata_json`,
		n.ID, n.AuditID, n.Type, n.Name, n.FilePath, n.Line, string(meta),
	)
	return err
}

func (s *Store) UpsertAssetEdge(e graph.AssetEdge) error {
	_, err := s.db.Exec(`
		INSERT INTO asset_edges (id, audit_id, source_id, target_id, relation)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`,
		e.ID, e.AuditID, e.SourceID, e.TargetID, e.Relation,
	)
	return err
}

func (s *Store) UpsertExplorationNode(n graph.ExplorationNode) error {
	now := time.Now().UTC()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	n.UpdatedAt = now
	ev, _ := json.Marshal(n.Evidence)
	if len(ev) == 0 || string(ev) == "null" {
		ev = []byte("{}")
	}
	_, err := s.db.Exec(`
		INSERT INTO exploration_nodes (
			id, audit_id, parent_id, anchor_asset_id, worker, kind, title, description, status,
			severity, category, confidence, evidence_json, remediation, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			anchor_asset_id = excluded.anchor_asset_id,
			status = excluded.status,
			severity = excluded.severity,
			confidence = excluded.confidence,
			description = excluded.description,
			evidence_json = excluded.evidence_json,
			remediation = excluded.remediation,
			updated_at = excluded.updated_at`,
		n.ID, n.AuditID, n.ParentID, n.AnchorAssetID, n.Worker, n.Kind, n.Title, n.Description, n.Status,
		n.Severity, n.Category, n.Confidence, string(ev), n.Remediation,
		n.CreatedAt.Format(time.RFC3339Nano), n.UpdatedAt.Format(time.RFC3339Nano),
	)
	return err
}

func (s *Store) UpsertExplorationEdge(e graph.ExplorationEdge) error {
	_, err := s.db.Exec(`
		INSERT INTO exploration_edges (id, audit_id, from_id, to_id, relation)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`,
		e.ID, e.AuditID, e.FromID, e.ToID, e.Relation,
	)
	return err
}

func (s *Store) AppendChatMessage(m graph.ChatMessage) (graph.ChatMessage, error) {
	if m.Timestamp.IsZero() {
		m.Timestamp = time.Now().UTC()
	}
	if m.Kind == "" {
		m.Kind = "text"
	}
	meta, _ := json.Marshal(m.Metadata)
	if len(meta) == 0 || string(meta) == "null" {
		meta = []byte("{}")
	}
	res, err := s.db.Exec(`
		INSERT INTO chat_messages (audit_id, role, agent, kind, title, content, metadata_json, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.AuditID, m.Role, m.Agent, m.Kind, m.Title, m.Content, string(meta), m.Timestamp.Format(time.RFC3339Nano),
	)
	if err != nil {
		return m, err
	}
	m.ID, _ = res.LastInsertId()
	return m, nil
}

func (s *Store) AppendEvent(e graph.AuditEvent) (graph.AuditEvent, error) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	payload, _ := json.Marshal(e.Payload)
	if len(payload) == 0 || string(payload) == "null" {
		payload = []byte("{}")
	}
	res, err := s.db.Exec(`
		INSERT INTO events (audit_id, timestamp, agent, type, message, payload_json)
		VALUES (?, ?, ?, ?, ?, ?)`,
		e.AuditID, e.Timestamp.Format(time.RFC3339Nano), e.Agent, e.Type, e.Message, string(payload),
	)
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

func (s *Store) GetAuditSnapshot(auditID string) (graph.AuditSnapshot, error) {
	var snap graph.AuditSnapshot
	sess, err := s.GetAudit(auditID)
	if err != nil {
		return snap, err
	}
	snap.Session = sess
	snap.AssetNodes = make([]graph.AssetNode, 0)
	snap.AssetEdges = make([]graph.AssetEdge, 0)
	snap.ExplorationNodes = make([]graph.ExplorationNode, 0)
	snap.ExplorationEdges = make([]graph.ExplorationEdge, 0)
	snap.Messages = make([]graph.ChatMessage, 0)
	snap.Events = make([]graph.AuditEvent, 0)

	// Asset nodes
	rows, err := s.db.Query(`SELECT id, audit_id, type, name, file_path, line, metadata_json FROM asset_nodes WHERE audit_id = ?`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var n graph.AssetNode
		var meta string
		if err := rows.Scan(&n.ID, &n.AuditID, &n.Type, &n.Name, &n.FilePath, &n.Line, &meta); err != nil {
			rows.Close()
			return snap, err
		}
		_ = json.Unmarshal([]byte(meta), &n.Metadata)
		snap.AssetNodes = append(snap.AssetNodes, n)
	}
	rows.Close()

	// Asset edges
	rows, err = s.db.Query(`SELECT id, audit_id, source_id, target_id, relation FROM asset_edges WHERE audit_id = ?`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var e graph.AssetEdge
		if err := rows.Scan(&e.ID, &e.AuditID, &e.SourceID, &e.TargetID, &e.Relation); err != nil {
			rows.Close()
			return snap, err
		}
		snap.AssetEdges = append(snap.AssetEdges, e)
	}
	rows.Close()

	// Exploration nodes
	rows, err = s.db.Query(`
		SELECT id, audit_id, parent_id, anchor_asset_id, worker, kind, title, description, status,
		       severity, category, confidence, evidence_json, remediation, created_at, updated_at
		FROM exploration_nodes WHERE audit_id = ? ORDER BY created_at ASC`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var n graph.ExplorationNode
		var ev, createdAt, updatedAt string
		if err := rows.Scan(
			&n.ID, &n.AuditID, &n.ParentID, &n.AnchorAssetID, &n.Worker, &n.Kind, &n.Title, &n.Description,
			&n.Status, &n.Severity, &n.Category, &n.Confidence, &ev, &n.Remediation,
			&createdAt, &updatedAt,
		); err != nil {
			rows.Close()
			return snap, err
		}
		_ = json.Unmarshal([]byte(ev), &n.Evidence)
		n.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		n.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		snap.ExplorationNodes = append(snap.ExplorationNodes, n)
	}
	rows.Close()

	// Exploration edges
	rows, err = s.db.Query(`SELECT id, audit_id, from_id, to_id, relation FROM exploration_edges WHERE audit_id = ?`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var e graph.ExplorationEdge
		if err := rows.Scan(&e.ID, &e.AuditID, &e.FromID, &e.ToID, &e.Relation); err != nil {
			rows.Close()
			return snap, err
		}
		snap.ExplorationEdges = append(snap.ExplorationEdges, e)
	}
	rows.Close()

	// Chat messages
	rows, err = s.db.Query(`
		SELECT id, audit_id, role, agent, kind, title, content, metadata_json, timestamp
		FROM chat_messages WHERE audit_id = ? ORDER BY id ASC`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var m graph.ChatMessage
		var meta, ts string
		if err := rows.Scan(&m.ID, &m.AuditID, &m.Role, &m.Agent, &m.Kind, &m.Title, &m.Content, &meta, &ts); err != nil {
			rows.Close()
			return snap, err
		}
		_ = json.Unmarshal([]byte(meta), &m.Metadata)
		m.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		snap.Messages = append(snap.Messages, m)
	}
	rows.Close()

	// Events
	rows, err = s.db.Query(`SELECT id, audit_id, timestamp, agent, type, message, payload_json FROM events WHERE audit_id = ? ORDER BY id ASC`, auditID)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var ev graph.AuditEvent
		var ts, payload string
		if err := rows.Scan(&ev.ID, &ev.AuditID, &ts, &ev.Agent, &ev.Type, &ev.Message, &payload); err != nil {
			rows.Close()
			return snap, err
		}
		ev.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		_ = json.Unmarshal([]byte(payload), &ev.Payload)
		snap.Events = append(snap.Events, ev)
	}
	rows.Close()

	return snap, nil
}
