package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chainartex/internal/graph"
	"github.com/google/uuid"
)

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return err
	}
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func (s *Store) ListAuditsByStatus(status graph.AuditStatus) ([]graph.AuditSession, error) {
	rows, err := s.db.Query(`
		SELECT id, name, target_path, objective, status, current_turn, max_turns,
		       tokens_used, max_token_budget, require_approval, llm_provider, llm_model,
		       summary, created_at, updated_at, hunt_mode
		FROM audits WHERE status = ? ORDER BY updated_at DESC`, string(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.AuditSession
	for rows.Next() {
		a, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAuditDelta fetches only messages and events newer than the given cursors,
// plus counts and current exploration nodes, preventing full-snapshot reloads on every UI tick.
func (s *Store) GetAuditDelta(auditID string, sinceMsgID, sinceEventID int64) (graph.AuditDelta, error) {
	var delta graph.AuditDelta
	sess, err := s.GetAudit(auditID)
	if err != nil {
		return delta, err
	}
	delta.Session = sess
	delta.Messages = make([]graph.ChatMessage, 0)
	delta.Events = make([]graph.AuditEvent, 0)

	rows, err := s.db.Query(`
		SELECT id, audit_id, role, agent, kind, title, content, metadata_json, timestamp
		FROM chat_messages WHERE audit_id = ? AND id > ? ORDER BY id ASC`, auditID, sinceMsgID)
	if err != nil {
		return delta, err
	}
	for rows.Next() {
		var m graph.ChatMessage
		var meta, ts string
		if err := rows.Scan(&m.ID, &m.AuditID, &m.Role, &m.Agent, &m.Kind, &m.Title, &m.Content, &meta, &ts); err != nil {
			rows.Close()
			return delta, err
		}
		_ = json.Unmarshal([]byte(meta), &m.Metadata)
		m.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		delta.Messages = append(delta.Messages, m)
	}
	rows.Close()

	rows, err = s.db.Query(`
		SELECT id, audit_id, timestamp, agent, type, message, payload_json
		FROM events WHERE audit_id = ? AND id > ? ORDER BY id ASC`, auditID, sinceEventID)
	if err != nil {
		return delta, err
	}
	for rows.Next() {
		var ev graph.AuditEvent
		var ts, payload string
		if err := rows.Scan(&ev.ID, &ev.AuditID, &ts, &ev.Agent, &ev.Type, &ev.Message, &payload); err != nil {
			rows.Close()
			return delta, err
		}
		ev.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		_ = json.Unmarshal([]byte(payload), &ev.Payload)
		delta.Events = append(delta.Events, ev)
	}
	rows.Close()

	_ = s.db.QueryRow(`SELECT COUNT(*) FROM asset_nodes WHERE audit_id = ?`, auditID).Scan(&delta.AssetNodeCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM asset_edges WHERE audit_id = ?`, auditID).Scan(&delta.AssetEdgeCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM exploration_nodes WHERE audit_id = ?`, auditID).Scan(&delta.ExplorationCount)

	// Return exploration nodes/edges when messages/events changed or running state needs live node status
	if len(delta.Messages) > 0 || len(delta.Events) > 0 || sinceMsgID == 0 {
		expRows, err := s.db.Query(`
			SELECT id, audit_id, parent_id, anchor_asset_id, worker, kind, title, description, status,
			       severity, category, confidence, evidence_json, remediation, created_at, updated_at
			FROM exploration_nodes WHERE audit_id = ? ORDER BY created_at ASC`, auditID)
		if err == nil {
			for expRows.Next() {
				var n graph.ExplorationNode
				var ev, createdAt, updatedAt string
				if err := expRows.Scan(&n.ID, &n.AuditID, &n.ParentID, &n.AnchorAssetID, &n.Worker, &n.Kind, &n.Title, &n.Description,
					&n.Status, &n.Severity, &n.Category, &n.Confidence, &ev, &n.Remediation, &createdAt, &updatedAt); err == nil {
					_ = json.Unmarshal([]byte(ev), &n.Evidence)
					n.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
					n.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
					delta.ExplorationNodes = append(delta.ExplorationNodes, n)
				}
			}
			expRows.Close()
		}
	}
	return delta, nil
}

// --- Checkpoints & Idempotency ---

func (s *Store) GetCheckpointByKey(auditID, idempotencyKey string) (graph.MissionCheckpoint, bool, error) {
	var cp graph.MissionCheckpoint
	var cAt, uAt string
	err := s.db.QueryRow(`
		SELECT id, audit_id, turn, action, idempotency_key, args_hash, status, result_summary, created_at, updated_at
		FROM mission_checkpoints WHERE audit_id = ? AND idempotency_key = ?`, auditID, idempotencyKey).
		Scan(&cp.ID, &cp.AuditID, &cp.Turn, &cp.Action, &cp.IdempotencyKey, &cp.ArgsHash, &cp.Status, &cp.ResultSummary, &cAt, &uAt)
	if err == sql.ErrNoRows {
		return cp, false, nil
	}
	if err != nil {
		return cp, false, err
	}
	cp.CreatedAt, _ = time.Parse(time.RFC3339Nano, cAt)
	cp.UpdatedAt, _ = time.Parse(time.RFC3339Nano, uAt)
	return cp, true, nil
}

func (s *Store) BeginCheckpoint(auditID string, turn int, action, idempotencyKey, argsHash string) (graph.MissionCheckpoint, bool, error) {
	if existing, found, err := s.GetCheckpointByKey(auditID, idempotencyKey); err != nil {
		return graph.MissionCheckpoint{}, false, err
	} else if found {
		return existing, true, nil
	}
	now := time.Now().UTC()
	cp := graph.MissionCheckpoint{
		ID:             uuid.NewString(),
		AuditID:        auditID,
		Turn:           turn,
		Action:         action,
		IdempotencyKey: idempotencyKey,
		ArgsHash:       argsHash,
		Status:         "started",
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	_, err := s.db.Exec(`
		INSERT INTO mission_checkpoints (id, audit_id, turn, action, idempotency_key, args_hash, status, result_summary, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.ID, cp.AuditID, cp.Turn, cp.Action, cp.IdempotencyKey, cp.ArgsHash, cp.Status, "",
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	return cp, false, err
}

func (s *Store) CompleteCheckpoint(id, status, resultSummary string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`UPDATE mission_checkpoints SET status = ?, result_summary = ?, updated_at = ? WHERE id = ?`,
		status, resultSummary, now, id)
	return err
}

func (s *Store) MarkInterruptedCheckpoints(auditID string) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.Exec(`UPDATE mission_checkpoints SET status = 'interrupted', updated_at = ? WHERE audit_id = ? AND status = 'started'`,
		now, auditID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) ListCheckpoints(auditID string) ([]graph.MissionCheckpoint, error) {
	rows, err := s.db.Query(`
		SELECT id, audit_id, turn, action, idempotency_key, args_hash, status, result_summary, created_at, updated_at
		FROM mission_checkpoints WHERE audit_id = ? ORDER BY turn ASC, created_at ASC`, auditID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.MissionCheckpoint
	for rows.Next() {
		var cp graph.MissionCheckpoint
		var cAt, uAt string
		if err := rows.Scan(&cp.ID, &cp.AuditID, &cp.Turn, &cp.Action, &cp.IdempotencyKey, &cp.ArgsHash, &cp.Status, &cp.ResultSummary, &cAt, &uAt); err != nil {
			return nil, err
		}
		cp.CreatedAt, _ = time.Parse(time.RFC3339Nano, cAt)
		cp.UpdatedAt, _ = time.Parse(time.RFC3339Nano, uAt)
		out = append(out, cp)
	}
	return out, rows.Err()
}

// --- Persistent Protocol Registry ---

func (s *Store) UpsertProtocolRecord(r graph.ProtocolRecord) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	r.Address = strings.ToLower(strings.TrimSpace(r.Address))
	r.Slug = strings.ToLower(strings.TrimSpace(r.Slug))
	if r.Slug == "" {
		r.Slug = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(r.ProtocolName), " ", "-"))
	}
	r.UpdatedAt = time.Now().UTC()
	ver := 0
	if r.Verified {
		ver = 1
	}
	meta, _ := json.Marshal(r.Metadata)
	if len(meta) == 0 || string(meta) == "null" {
		meta = []byte("{}")
	}
	_, err := s.db.Exec(`
		INSERT INTO protocol_registry (
			id, protocol_name, slug, chain, chain_id, address, role, proxy_type, implementation,
			source_provider, repo_url, commit_ref, verified, provenance_url, metadata_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(chain_id, address) DO UPDATE SET
			protocol_name = excluded.protocol_name,
			slug = excluded.slug,
			chain = excluded.chain,
			role = CASE WHEN excluded.role != '' THEN excluded.role ELSE protocol_registry.role END,
			proxy_type = CASE WHEN excluded.proxy_type != '' THEN excluded.proxy_type ELSE protocol_registry.proxy_type END,
			implementation = CASE WHEN excluded.implementation != '' THEN excluded.implementation ELSE protocol_registry.implementation END,
			source_provider = CASE WHEN excluded.source_provider != '' THEN excluded.source_provider ELSE protocol_registry.source_provider END,
			repo_url = CASE WHEN excluded.repo_url != '' THEN excluded.repo_url ELSE protocol_registry.repo_url END,
			commit_ref = CASE WHEN excluded.commit_ref != '' THEN excluded.commit_ref ELSE protocol_registry.commit_ref END,
			verified = MAX(protocol_registry.verified, excluded.verified),
			provenance_url = CASE WHEN excluded.provenance_url != '' THEN excluded.provenance_url ELSE protocol_registry.provenance_url END,
			metadata_json = excluded.metadata_json,
			updated_at = excluded.updated_at`,
		r.ID, r.ProtocolName, r.Slug, r.Chain, r.ChainID, r.Address, r.Role, r.ProxyType, r.Implementation,
		r.SourceProvider, r.RepoURL, r.CommitRef, ver, r.ProvenanceURL, string(meta), r.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) SearchProtocolRegistry(query string, limit int) ([]graph.ProtocolRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	q := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
	rows, err := s.db.Query(`
		SELECT id, protocol_name, slug, chain, chain_id, address, role, proxy_type, implementation,
		       source_provider, repo_url, commit_ref, verified, provenance_url, metadata_json, updated_at
		FROM protocol_registry
		WHERE LOWER(protocol_name) LIKE ? OR LOWER(slug) LIKE ? OR LOWER(address) LIKE ? OR LOWER(repo_url) LIKE ?
		ORDER BY verified DESC, updated_at DESC LIMIT ?`, q, q, q, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.ProtocolRecord
	for rows.Next() {
		var r graph.ProtocolRecord
		var ver int
		var meta, uAt string
		if err := rows.Scan(&r.ID, &r.ProtocolName, &r.Slug, &r.Chain, &r.ChainID, &r.Address, &r.Role, &r.ProxyType,
			&r.Implementation, &r.SourceProvider, &r.RepoURL, &r.CommitRef, &ver, &r.ProvenanceURL, &meta, &uAt); err != nil {
			return nil, err
		}
		r.Verified = ver == 1
		_ = json.Unmarshal([]byte(meta), &r.Metadata)
		r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, uAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Structured Evidence Memory ---

func (s *Store) UpsertEvidenceRecord(ev graph.EvidenceRecord) error {
	if ev.ID == "" {
		ev.ID = uuid.NewString()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`
		INSERT INTO evidence_records (
			id, audit_id, contract_name, contract_address, hypothesis_id, block_number,
			version_tag, kind, title, summary, artifact_path, confidence, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			summary = excluded.summary,
			confidence = excluded.confidence,
			artifact_path = excluded.artifact_path`,
		ev.ID, ev.AuditID, ev.ContractName, strings.ToLower(ev.ContractAddress), ev.HypothesisID,
		ev.BlockNumber, ev.VersionTag, ev.Kind, ev.Title, ev.Summary, ev.ArtifactPath, ev.Confidence,
		ev.CreatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) QueryEvidenceRecords(auditID, contract, hypothesisID, versionTag string, blockNumber int64, limit int) ([]graph.EvidenceRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	conds := []string{"audit_id = ?"}
	args := []any{auditID}
	if strings.TrimSpace(contract) != "" {
		c := "%" + strings.ToLower(strings.TrimSpace(contract)) + "%"
		conds = append(conds, "(LOWER(contract_name) LIKE ? OR LOWER(contract_address) LIKE ?)")
		args = append(args, c, c)
	}
	if strings.TrimSpace(hypothesisID) != "" {
		conds = append(conds, "hypothesis_id = ?")
		args = append(args, strings.TrimSpace(hypothesisID))
	}
	if strings.TrimSpace(versionTag) != "" {
		conds = append(conds, "version_tag = ?")
		args = append(args, strings.TrimSpace(versionTag))
	}
	if blockNumber > 0 {
		conds = append(conds, "block_number = ?")
		args = append(args, blockNumber)
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT id, audit_id, contract_name, contract_address, hypothesis_id, block_number,
		       version_tag, kind, title, summary, artifact_path, confidence, created_at
		FROM evidence_records WHERE %s ORDER BY created_at DESC LIMIT ?`, strings.Join(conds, " AND "))

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.EvidenceRecord
	for rows.Next() {
		var r graph.EvidenceRecord
		var cAt string
		if err := rows.Scan(&r.ID, &r.AuditID, &r.ContractName, &r.ContractAddress, &r.HypothesisID,
			&r.BlockNumber, &r.VersionTag, &r.Kind, &r.Title, &r.Summary, &r.ArtifactPath, &r.Confidence, &cAt); err != nil {
			return nil, err
		}
		r.CreatedAt, _ = time.Parse(time.RFC3339Nano, cAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Online Backup & Verified Restore ---

func (s *Store) BackupTo(dstPath string) error {
	absDst, err := filepath.Abs(dstPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absDst), 0750); err != nil {
		return err
	}
	_ = os.Remove(absDst)
	escaped := strings.ReplaceAll(absDst, "'", "''")
	_, err = s.db.Exec(fmt.Sprintf(`VACUUM INTO '%s'`, escaped))
	return err
}

func RestoreFromBackup(backupPath, targetDBPath string) error {
	src, err := Open(backupPath)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer src.Close()
	var integrity string
	if err := src.db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || strings.ToLower(integrity) != "ok" {
		return fmt.Errorf("backup integrity_check failed: %s (%v)", integrity, err)
	}
	return src.BackupTo(targetDBPath)
}

// --- Cross-Mission Evolutionary Learning Ledger (Bytecode Fingerprints & Adversarial Lessons) ---

func (s *Store) UpsertBytecodeFingerprint(rec graph.BytecodeFingerprintRecord) error {
	fp := strings.TrimSpace(rec.Fingerprint)
	if fp == "" {
		return nil
	}
	if rec.Verdict == "" {
		rec.Verdict = "custom_defi"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`
		INSERT INTO bytecode_fingerprints (
			fingerprint, code_size, template_family, verdict, sample_address, chain, times_seen, notes, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT(fingerprint) DO UPDATE SET
			times_seen = bytecode_fingerprints.times_seen + 1,
			template_family = CASE WHEN excluded.template_family != '' THEN excluded.template_family ELSE bytecode_fingerprints.template_family END,
			verdict = CASE WHEN excluded.verdict = 'vulnerable_poc' OR bytecode_fingerprints.verdict != 'vulnerable_poc' THEN excluded.verdict ELSE bytecode_fingerprints.verdict END,
			notes = CASE WHEN excluded.notes != '' THEN excluded.notes ELSE bytecode_fingerprints.notes END,
			updated_at = excluded.updated_at`,
		fp, rec.CodeSize, rec.TemplateFamily, rec.Verdict, strings.ToLower(rec.SampleAddress), rec.Chain, rec.Notes, now)
	return err
}

func (s *Store) GetBytecodeFingerprint(fp string) (graph.BytecodeFingerprintRecord, bool, error) {
	var rec graph.BytecodeFingerprintRecord
	var uAt string
	err := s.db.QueryRow(`
		SELECT fingerprint, code_size, template_family, verdict, sample_address, chain, times_seen, notes, updated_at
		FROM bytecode_fingerprints WHERE fingerprint = ?`, strings.TrimSpace(fp)).
		Scan(&rec.Fingerprint, &rec.CodeSize, &rec.TemplateFamily, &rec.Verdict, &rec.SampleAddress, &rec.Chain, &rec.TimesSeen, &rec.Notes, &uAt)
	if err == sql.ErrNoRows {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, uAt)
	return rec, true, nil
}

func (s *Store) UpsertAdversarialLesson(l graph.AdversarialLesson) error {
	l.PatternKey = strings.ToLower(strings.TrimSpace(l.PatternKey))
	l.StrategyTried = strings.TrimSpace(l.StrategyTried)
	if l.PatternKey == "" || l.StrategyTried == "" {
		return nil
	}
	if l.ID == "" {
		l.ID = uuid.NewString()
	}
	if l.LessonType == "" {
		l.LessonType = "creative_pivot"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`
		INSERT INTO adversarial_lessons (
			id, audit_id, pattern_key, lesson_type, strategy_tried, outcome, next_creative_mutation, times_applied, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
		ON CONFLICT(pattern_key, strategy_tried) DO UPDATE SET
			times_applied = adversarial_lessons.times_applied + 1,
			outcome = excluded.outcome,
			next_creative_mutation = CASE WHEN excluded.next_creative_mutation != '' THEN excluded.next_creative_mutation ELSE adversarial_lessons.next_creative_mutation END`,
		l.ID, l.AuditID, l.PatternKey, l.LessonType, l.StrategyTried, l.Outcome, l.NextCreativeMutation, now)
	return err
}

func (s *Store) QueryAdversarialLessons(patternHint string, limit int) ([]graph.AdversarialLesson, error) {
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	hint := strings.ToLower(strings.TrimSpace(patternHint))
	var rows *sql.Rows
	var err error
	if hint != "" {
		q := "%" + hint + "%"
		rows, err = s.db.Query(`
			SELECT id, audit_id, pattern_key, lesson_type, strategy_tried, outcome, next_creative_mutation, times_applied, created_at
			FROM adversarial_lessons
			WHERE LOWER(pattern_key) LIKE ? OR LOWER(strategy_tried) LIKE ? OR pattern_key = 'global_evm'
			ORDER BY CASE WHEN LOWER(pattern_key) LIKE ? THEN 0 ELSE 1 END, created_at DESC LIMIT ?`, q, q, q, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT id, audit_id, pattern_key, lesson_type, strategy_tried, outcome, next_creative_mutation, times_applied, created_at
			FROM adversarial_lessons
			ORDER BY created_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.AdversarialLesson
	for rows.Next() {
		var l graph.AdversarialLesson
		var cAt string
		if err := rows.Scan(&l.ID, &l.AuditID, &l.PatternKey, &l.LessonType, &l.StrategyTried, &l.Outcome, &l.NextCreativeMutation, &l.TimesApplied, &cAt); err != nil {
			return nil, err
		}
		l.CreatedAt, _ = time.Parse(time.RFC3339Nano, cAt)
		out = append(out, l)
	}
	return out, rows.Err()
}

// ClearDerivedMissionLessons revokes generated conclusions before rebuilding
// a mission's ledger from its latest independently reviewed results.
func (s *Store) ClearDerivedMissionLessons(auditID string) error {
	_, err := s.db.Exec(`DELETE FROM adversarial_lessons WHERE audit_id=? AND lesson_type IN ('verified_exploit','state_anomaly')`, auditID)
	return err
}
