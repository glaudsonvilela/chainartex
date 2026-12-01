package storage

import (
	"fmt"
	"strings"

	"chainartex/internal/graph"
)

// saveQuestAttemptObservation runs in the same transaction that releases
// ownership. A missing observation is allowed for pre-worker failures and
// legacy callers; no historical counter is fabricated.
func saveQuestAttemptObservation(db campaignQuestExecutor, auditID, questID string, attempt int, disposition, recordedAt string, observations []graph.QuestAttemptObservation) error {
	if len(observations) == 0 {
		return nil
	}
	if len(observations) != 1 {
		return fmt.Errorf("expected one attempt observation")
	}
	o := observations[0]
	reason := strings.TrimSpace(o.TerminalReason)
	if o.Attempt != attempt || attempt < 1 || o.Steps < 0 || o.DurationMS < 0 || reason == "" || len(reason) > 256 {
		return fmt.Errorf("invalid or stale attempt observation")
	}
	_, err := db.Exec(`INSERT INTO campaign_quest_attempt_observations(audit_id,quest_id,attempt,steps,duration_ms,terminal_reason,disposition,recorded_at) VALUES(?,?,?,?,?,?,?,?)`, auditID, questID, attempt, o.Steps, o.DurationMS, reason, disposition, recordedAt)
	return err
}

func listQuestAttemptRecords(db campaignQuestReader, auditID string, limit int) ([]graph.QuestAttemptRecord, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	rows, err := db.Query(`SELECT quest_id,attempt,steps,duration_ms,terminal_reason,disposition,recorded_at FROM campaign_quest_attempt_observations WHERE audit_id=? ORDER BY recorded_at DESC,quest_id,attempt DESC LIMIT ?`, auditID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []graph.QuestAttemptRecord{}
	for rows.Next() {
		var r graph.QuestAttemptRecord
		if err := rows.Scan(&r.QuestID,&r.Attempt,&r.Steps,&r.DurationMS,&r.TerminalReason,&r.Disposition,&r.RecordedAt); err != nil {
			return nil, err
		}
		records = append(records,r)
	}
	return records, rows.Err()
}

func readQuestAttemptMetrics(db campaignQuestReader, auditID string) (graph.QuestAttemptMetrics, error) {
	var m graph.QuestAttemptMetrics
	err := db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(steps),0),COALESCE(SUM(duration_ms),0) FROM campaign_quest_attempt_observations WHERE audit_id=?`, auditID).Scan(&m.Recorded,&m.Steps,&m.DurationMS)
	return m,err
}
