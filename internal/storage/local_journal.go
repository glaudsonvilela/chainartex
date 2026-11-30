package storage

import (
	"chainartex/internal/graph"
	"context"
	"fmt"
	"github.com/google/uuid"
	"time"
)

// ClaimLocalCheckpoint atomically rejects both duplicate call keys and an
// unresolved operation with the same canonical identity. The INSERT ... SELECT
// is one SQLite write statement, so concurrent workers cannot both claim it.
func (s *Store) ClaimLocalCheckpoint(ctx context.Context, auditID string, turn int, action, key, hash string, mutating bool) (graph.MissionCheckpoint, error) {
	now := time.Now().UTC()
	cp := graph.MissionCheckpoint{ID: uuid.NewString(), AuditID: auditID, Turn: turn, Action: action, IdempotencyKey: key, ArgsHash: hash, Status: "started", CreatedAt: now, UpdatedAt: now}
	result, err := s.db.ExecContext(ctx, `INSERT INTO mission_checkpoints
 (id,audit_id,turn,action,idempotency_key,args_hash,status,result_summary,created_at,updated_at)
 SELECT ?,?,?,?,?,?,'started','',?,?
 WHERE NOT EXISTS (SELECT 1 FROM mission_checkpoints WHERE audit_id=? AND idempotency_key=?)
 AND NOT EXISTS (SELECT 1 FROM mission_checkpoints WHERE ? AND audit_id=? AND args_hash=? AND status IN ('started','interrupted'))`,
		cp.ID, auditID, turn, action, key, hash, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), auditID, key, mutating, auditID, hash)
	if err != nil {
		return graph.MissionCheckpoint{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return graph.MissionCheckpoint{}, err
	}
	if n != 1 {
		return graph.MissionCheckpoint{}, fmt.Errorf("duplicate call or unresolved local operation; reconcile existing evidence before retrying")
	}
	return cp, nil
}
