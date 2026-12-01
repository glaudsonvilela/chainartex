package storage

import "chainartex/internal/graph"

// ListQuestEvents returns a bounded operator-facing history, newest first.
// Events describe recorded transitions, never independent verification.
func (s *Store) ListQuestEvents(auditID string, limit int) ([]graph.QuestEvent, error) {
	return listCampaignQuestEvents(s.db, auditID, limit)
}

func listCampaignQuestEvents(db campaignQuestReader, auditID string, limit int) ([]graph.QuestEvent, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	rows, err := db.Query(`SELECT seq,quest_id,event_kind,previous_status,status,attempts,result,recorded_at
		FROM campaign_quest_events WHERE audit_id=? ORDER BY seq DESC LIMIT ?`, auditID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []graph.QuestEvent{}
	for rows.Next() {
		var ev graph.QuestEvent
		if err := rows.Scan(&ev.Sequence, &ev.QuestID, &ev.Kind, &ev.PreviousStatus, &ev.Status, &ev.Attempts, &ev.Result, &ev.RecordedAt); err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}

// QuestHistoryMetrics uses the full recorded history, not the paginated UI
// sample. A migration baseline is not counted as an observed lifecycle event.
func (s *Store) QuestHistoryMetrics(auditID string) (graph.QuestHistoryMetrics, error) {
	return readQuestHistoryMetrics(s.db, auditID)
}

func readQuestHistoryMetrics(db campaignQuestReader, auditID string) (graph.QuestHistoryMetrics, error) {
	var m graph.QuestHistoryMetrics
	err := db.QueryRow(`SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN event_kind='created' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='baseline' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='transition' AND previous_status='queued' AND status='investigating' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='transition' AND previous_status='investigating' AND status IN ('evidence_ready','refuted','retryable','handed_off','blocked','deferred') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='transition' AND previous_status='investigating' AND status='queued' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='transition' AND previous_status='investigating' AND status IN ('retryable','blocked','deferred') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event_kind='transition' AND previous_status='validated' AND status IN ('evidence_ready','refuted') THEN 1 ELSE 0 END),0)
		FROM campaign_quest_events WHERE audit_id=?`, auditID).Scan(
		&m.Events, &m.Created, &m.LegacyBaselines, &m.Claims, &m.Released, &m.Recovered, &m.ReturnedIncomplete, &m.ReviewRevocations)
	return m, err
}
