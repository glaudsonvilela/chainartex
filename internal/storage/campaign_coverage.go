package storage

import "chainartex/internal/graph"

// readQuestAttemptCoverage is read-only. It deliberately does not repair
// persisted state, schedule tasks or infer unrecorded runtime work.
func readQuestAttemptCoverage(db campaignQuestReader, auditID string) (graph.QuestAttemptCoverage, error) {
	var c graph.QuestAttemptCoverage
	err := db.QueryRow(`WITH counters AS (
		SELECT q.id, q.attempts, q.status, q.owner,
			COUNT(CASE WHEN o.attempt BETWEEN 1 AND q.attempts THEN 1 END) AS valid,
			COUNT(CASE WHEN o.attempt > q.attempts OR o.attempt < 1 THEN 1 END) AS outside,
			COUNT(CASE WHEN o.attempt = q.attempts THEN 1 END) AS current_observed
		FROM campaign_quests q
		LEFT JOIN campaign_quest_attempt_observations o ON o.quest_id=q.id AND o.audit_id=q.audit_id
		WHERE q.audit_id=?
		GROUP BY q.id,q.attempts,q.status,q.owner
	), classified AS (
		SELECT *,
			CASE WHEN status='investigating' AND attempts>0 AND current_observed=0 THEN 1 ELSE 0 END AS active,
			CASE WHEN attempts<0 OR outside>0 OR
				(status='investigating' AND (attempts<1 OR owner='' OR current_observed>0)) OR
				(status<>'investigating' AND owner<>'') THEN 1 ELSE 0 END AS inconsistent
		FROM counters
	)
	SELECT COALESCE(SUM(MAX(attempts,0)),0),
		COALESCE(SUM(valid),0),
		COALESCE(SUM(active),0),
		COALESCE(SUM(MAX(attempts-valid-active,0)),0),
		COALESCE(SUM(inconsistent),0),
		COALESCE(SUM(outside),0)
	FROM classified`, auditID).Scan(&c.Claims,&c.Observed,&c.Active,&c.Unobserved,&c.InconsistentTasks,&c.RecordsOutsideCounter)
	return c,err
}
