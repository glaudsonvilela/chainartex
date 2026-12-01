package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"chainartex/internal/graph"
)

const questSchema = `CREATE TABLE IF NOT EXISTS campaign_quests (
 id TEXT PRIMARY KEY, audit_id TEXT NOT NULL REFERENCES audits(id) ON DELETE CASCADE,
 parent_id TEXT NOT NULL, target_dir TEXT NOT NULL, file TEXT NOT NULL,
 title TEXT NOT NULL, focus TEXT NOT NULL, category TEXT NOT NULL, role TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'queued', attempts INTEGER NOT NULL DEFAULT 0,
 owner TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL
); CREATE INDEX IF NOT EXISTS idx_quests_queue ON campaign_quests(audit_id,status,attempts,updated_at);
CREATE TABLE IF NOT EXISTS campaign_quest_attempt_observations (
 audit_id TEXT NOT NULL REFERENCES audits(id) ON DELETE CASCADE,
 quest_id TEXT NOT NULL REFERENCES campaign_quests(id) ON DELETE CASCADE,
 attempt INTEGER NOT NULL CHECK(attempt>0),
 steps INTEGER NOT NULL CHECK(steps>=0),
 duration_ms INTEGER NOT NULL CHECK(duration_ms>=0),
 terminal_reason TEXT NOT NULL,
 disposition TEXT NOT NULL,
 recorded_at TEXT NOT NULL,
 PRIMARY KEY(quest_id,attempt)
);
CREATE INDEX IF NOT EXISTS idx_quest_attempt_observations_audit ON campaign_quest_attempt_observations(audit_id,recorded_at,quest_id,attempt);
CREATE TABLE IF NOT EXISTS campaign_quest_events (
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 audit_id TEXT NOT NULL REFERENCES audits(id) ON DELETE CASCADE,
 quest_id TEXT NOT NULL REFERENCES campaign_quests(id) ON DELETE CASCADE,
 event_kind TEXT NOT NULL, previous_status TEXT NOT NULL, status TEXT NOT NULL,
 attempts INTEGER NOT NULL, result TEXT NOT NULL, recorded_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quest_events_audit ON campaign_quest_events(audit_id,seq);
CREATE INDEX IF NOT EXISTS idx_quest_events_quest ON campaign_quest_events(quest_id,seq);
CREATE TRIGGER IF NOT EXISTS campaign_quest_created AFTER INSERT ON campaign_quests
BEGIN
 INSERT INTO campaign_quest_events(audit_id,quest_id,event_kind,previous_status,status,attempts,result,recorded_at)
 VALUES(NEW.audit_id,NEW.id,'created','',NEW.status,NEW.attempts,NEW.result,NEW.updated_at);
END;
CREATE TRIGGER IF NOT EXISTS campaign_quest_transition AFTER UPDATE ON campaign_quests
WHEN OLD.status<>NEW.status OR OLD.attempts<>NEW.attempts OR OLD.result<>NEW.result
BEGIN
 INSERT INTO campaign_quest_events(audit_id,quest_id,event_kind,previous_status,status,attempts,result,recorded_at)
 VALUES(NEW.audit_id,NEW.id,'transition',OLD.status,NEW.status,NEW.attempts,NEW.result,NEW.updated_at);
END;
INSERT INTO campaign_quest_events(audit_id,quest_id,event_kind,previous_status,status,attempts,result,recorded_at)
 SELECT q.audit_id,q.id,'baseline','',q.status,q.attempts,q.result,strftime('%Y-%m-%dT%H:%M:%fZ','now')
 FROM campaign_quests q
 WHERE NOT EXISTS (SELECT 1 FROM campaign_quest_events e WHERE e.quest_id=q.id);`

func (s *Store) EnqueueQuest(q graph.Quest) (string, error) {
	return enqueueCampaignQuest(s.db, q)
}

type campaignQuestExecutor interface {
	Exec(string, ...any) (sql.Result, error)
}

func enqueueCampaignQuest(db campaignQuestExecutor, q graph.Quest) (string, error) {
	normalize := func(v string) string { return strings.Join(strings.Fields(strings.ToLower(v)), " ") }
	// Scope deduplication to the mission and repository, retaining the original
	// identity across retries; a changed experiment can be queued separately.
	key := q.AuditID + "\x00" + q.TargetDir + "\x00" + q.File + "\x00" + normalize(q.Focus)
	if strings.TrimSpace(q.Focus) == "" {
		key += "\x00" + normalize(q.Title)
	}
	sum := sha256.Sum256([]byte(key))
	id := "quest-" + hex.EncodeToString(sum[:16])
	_, err := db.Exec(`INSERT OR IGNORE INTO campaign_quests(id,audit_id,parent_id,target_dir,file,title,focus,category,role,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, id, q.AuditID, q.ParentID, q.TargetDir, q.File, q.Title, q.Focus, q.Category, q.Role, time.Now().UTC().Format(time.RFC3339Nano))
	return id, err
}

const questColumns = `id,audit_id,parent_id,target_dir,file,title,focus,category,role,status,attempts,owner,result,updated_at`

func scanQuest(row interface{ Scan(...any) error }) (q graph.Quest, err error) {
	err = row.Scan(&q.ID, &q.AuditID, &q.ParentID, &q.TargetDir, &q.File, &q.Title, &q.Focus, &q.Category, &q.Role, &q.Status, &q.Attempts, &q.Owner, &q.Result, &q.UpdatedAt)
	return
}
type campaignQuestReader interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func (s *Store) ListQuests(auditID string) ([]graph.Quest, error) {
	return listCampaignQuests(s.db, auditID)
}

func listCampaignQuests(db campaignQuestReader, auditID string) ([]graph.Quest, error) {
	rows, err := db.Query(`SELECT `+questColumns+` FROM campaign_quests WHERE audit_id=? ORDER BY updated_at,id`, auditID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []graph.Quest{}
	for rows.Next() {
		q, err := scanQuest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// ClaimQuest atomically claims a task and updates its existing graph intent.
// Ownership is released after a worker completes, or by lifecycle recovery after
// all workers of the previous mission run have stopped (no wall-clock expiry race).
func (s *Store) ClaimQuest(auditID, owner string) (graph.Quest, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return graph.Quest{}, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	q, err := scanQuest(tx.QueryRow(`UPDATE campaign_quests SET status='investigating',owner=?,attempts=attempts+1,updated_at=? WHERE id=(SELECT id FROM campaign_quests WHERE audit_id=? AND status='queued' ORDER BY attempts,updated_at,id LIMIT 1) AND status='queued' RETURNING `+questColumns, owner, now, auditID))
	if err != nil {
		return graph.Quest{}, err
	}
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status='running',updated_at=? WHERE audit_id=? AND id=? AND kind='intent'`, now, q.AuditID, q.ID); err != nil {
		return graph.Quest{}, err
	}
	if err = tx.Commit(); err != nil {
		return graph.Quest{}, err
	}
	return q, nil
}
func (s *Store) FinishQuest(id, owner, status, result string, observation ...graph.QuestAttemptObservation) error {
	var intentStatus string
	switch status {
	case "evidence_ready":
		intentStatus = "evidence_ready"
	case "refuted":
		intentStatus = "refuted"
	case "retryable":
		intentStatus = "unfinished_needs_reallocation"
	case "handed_off":
		intentStatus = "handed_off"
	default:
		return fmt.Errorf("invalid worker result: %s", status)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var auditID string
	var attempt int
	err = tx.QueryRow(`UPDATE campaign_quests SET status=?,result=?,owner='',updated_at=? WHERE id=? AND owner=? AND status='investigating' RETURNING audit_id,attempts`, status, result, now, id, owner).Scan(&auditID, &attempt)
	if err != nil {
		return fmt.Errorf("finish quest %s: %w", id, err)
	}
	if err = saveQuestAttemptObservation(tx, auditID, id, attempt, status, now, observation); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status=?,updated_at=? WHERE audit_id=? AND id=? AND kind='intent'`, intentStatus, now, auditID, id); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishQuestWithHandoff atomically records a parent result and its successor.
// An obsolete owner, mismatched scope or deduplication collision cannot publish
// a handoff. The existing journal still governs replay of worker operations.
func (s *Store) FinishQuestWithHandoff(id, owner, result string, child graph.Quest, observation ...graph.QuestAttemptObservation) error {
	if strings.TrimSpace(result) == "" {
		return fmt.Errorf("missing handoff result")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Acquire the write lock before reading. A deferred SQLite transaction
	// cannot reliably upgrade a read snapshot while another worker writes.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	parent, err := scanQuest(tx.QueryRow(`UPDATE campaign_quests SET status='handed_off',result=?,owner='',updated_at=? WHERE id=? AND owner=? AND status='investigating' RETURNING `+questColumns, result, now, id, owner))
	if err != nil {
		return fmt.Errorf("quest ownership lost: %s: %w", id, err)
	}
	if child.AuditID != parent.AuditID || child.TargetDir != parent.TargetDir || child.ParentID != parent.ID || child.File != parent.File || strings.TrimSpace(child.Focus) == "" {
		return fmt.Errorf("handoff outside parent quest scope")
	}
	childID, err := enqueueCampaignQuest(tx, child)
	if err != nil {
		return err
	}
	if childID == id {
		return fmt.Errorf("handoff points to its own parent")
	}
	existing, err := scanQuest(tx.QueryRow(`SELECT `+questColumns+` FROM campaign_quests WHERE id=?`, childID))
	if err != nil {
		return err
	}
	if existing.ParentID != id || existing.Role != child.Role || existing.AuditID != child.AuditID || existing.TargetDir != child.TargetDir || existing.File != child.File {
		return fmt.Errorf("handoff identity collision")
	}
	if err = saveQuestAttemptObservation(tx, parent.AuditID, id, parent.Attempts, "handed_off", now, observation); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status='handed_off',updated_at=? WHERE audit_id=? AND id=? AND kind='intent'`, now, parent.AuditID, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RecoverQuests is called only after the engine has exclusive lifecycle ownership
// of this audit. Already concluded tasks and retryable failures remain untouched.
func (s *Store) RecoverQuests(auditID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status='queued',updated_at=? WHERE audit_id=? AND kind='intent' AND id IN (SELECT id FROM campaign_quests WHERE audit_id=? AND status='investigating')`, now, auditID, auditID); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE campaign_quests SET status='queued',owner='',result='Retomada após interrupção; evidências anteriores preservadas.',updated_at=? WHERE audit_id=? AND status='investigating'`, now, auditID); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ResolveQuest(auditID, id, action, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("informe o motivo e o próximo experimento ou a limitação")
	}
	status := "queued"
	if action == "defer" {
		status = "deferred"
	} else if action != "retry" {
		return fmt.Errorf("ação inválida")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE campaign_quests SET status=?,result=?,updated_at=? WHERE audit_id=? AND id=? AND status IN ('retryable','deferred','queued','refuted')`, status, reason, time.Now().UTC().Format(time.RFC3339Nano), auditID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return sql.ErrNoRows
	}
	nodeStatus := "queued"
	if status == "deferred" {
		nodeStatus = "deferred"
	}
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status=?,updated_at=? WHERE audit_id=? AND id=? AND kind='intent'`, nodeStatus, time.Now().UTC().Format(time.RFC3339Nano), auditID, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ReviewQuest(auditID, id, status string) error {
	if status != "validated" && status != "refuted" && status != "evidence_ready" {
		return fmt.Errorf("invalid review state")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := tx.Exec(`UPDATE campaign_quests SET status=?,updated_at=CASE WHEN status<>? THEN ? ELSE updated_at END WHERE audit_id=? AND id=? AND status IN ('evidence_ready','validated','refuted')`, status, status, now, auditID, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if _, err = tx.Exec(`UPDATE exploration_nodes SET status=?,updated_at=CASE WHEN status<>? THEN ? ELSE updated_at END WHERE audit_id=? AND id=? AND kind='intent'`, status, status, now, auditID, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetIntentStatus(auditID, id, status string) error {
	_, err := s.db.Exec(`UPDATE exploration_nodes SET status=?,updated_at=? WHERE audit_id=? AND id=? AND kind='intent'`, status, time.Now().UTC().Format(time.RFC3339Nano), auditID, id)
	return err
}
