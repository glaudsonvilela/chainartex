package storage

import "chainartex/internal/graph"

// ListQuestEvents returns a bounded operator-facing history, newest first.
// Events describe recorded transitions, never independent verification.
func (s *Store) ListQuestEvents(auditID string, limit int) ([]graph.QuestEvent, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT seq,quest_id,event_kind,previous_status,status,attempts,result,recorded_at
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
