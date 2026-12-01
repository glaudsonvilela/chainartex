package agent

import "chainartex/internal/graph"

// HypothesisStatus is an operator-facing projection, not a scheduler or a
// certification of the underlying claim. The persisted graph is not mutated.
type HypothesisStatus struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	RecordedStatus string `json:"recorded_status"`
	State          string `json:"state"`
	RelatedTasks   int    `json:"related_tasks"`
	OpenTasks      int    `json:"open_tasks"`
	Candidates     int    `json:"candidates"`
	Reviewed       int    `json:"reviewed"`
	DiscardReports int    `json:"discard_reports"`
}

func hypothesisStatuses(snap graph.AuditSnapshot, quests []graph.Quest) []HypothesisStatus {
	out := []HypothesisStatus{}
	mission := snap.Session.ID
	children := map[string][]string{}
	for _, n := range snap.ExplorationNodes {
		if n.AuditID == mission && n.ID != "" && n.ParentID != "" {
			children[n.ParentID] = append(children[n.ParentID], n.ID)
		}
	}
	for _, q := range quests {
		if q.AuditID == mission && q.ID != "" && q.ParentID != "" {
			children[q.ParentID] = append(children[q.ParentID], q.ID)
		}
	}
	for _, h := range snap.ExplorationNodes {
		if h.Kind != "hypothesis" || h.AuditID != mission || h.ID == "" {
			continue
		}
		row := HypothesisStatus{ID: h.ID, Title: h.Title, RecordedStatus: h.Status, State: "open"}
		seen := map[string]bool{h.ID: true}
		pending := append([]string(nil), children[h.ID]...)
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if seen[id] {
				continue
			}
			seen[id] = true
			pending = append(pending, children[id]...)
		}
		deferred := 0
		for _, q := range quests {
			if q.AuditID != mission || !seen[q.ID] || q.ID == h.ID {
				continue
			}
			row.RelatedTasks++
			switch q.Status {
			case "queued", "investigating", "retryable":
				row.OpenTasks++
			case "deferred", "blocked":
				deferred++
			}
		}
		for _, n := range snap.ExplorationNodes {
			if n.AuditID != mission || !seen[n.ID] || n.ID == h.ID {
				continue
			}
			switch n.Kind {
			case "discarded":
				row.DiscardReports++
			case "finding":
				switch {
				case n.Status == "refuted_by_judge" && boolFromEvidence(n.Evidence, "judge_available"):
					row.Reviewed++
				case n.Status == "confirmed" && boolFromEvidence(n.Evidence, "judge_available") && boolFromEvidence(n.Evidence, "judge_approved"):
					if valid, _, _ := ValidatePoCExecutionBinding(snap, evidenceString(n.Evidence, "poc_run_id"), n.ParentID, evidenceString(n.Evidence, "file"), evidenceString(n.Evidence, "function"), n.Title); valid {
						row.Reviewed++
					} else {
						row.Candidates++
					}
				default:
					row.Candidates++
				}
			}
		}
		switch {
		case row.OpenTasks > 0:
			row.State = "open"
		case row.Candidates > 0:
			row.State = "awaiting_review"
		case deferred > 0 || h.Status == "deferred" || h.Status == "blocked":
			row.State = "limitations_recorded"
		case row.Reviewed > 0:
			row.State = "review_recorded"
		case row.DiscardReports > 0:
			row.State = "discard_reported"
		}
		out = append(out, row)
	}
	return out
}
