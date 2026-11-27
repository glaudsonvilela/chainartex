package agent

import (
	"sort"

	"chainartex/internal/llm"
)

type LLMActivity struct {
	Active      bool                `json:"active"`
	Requests    []llm.RequestStatus `json:"requests"`
	LastFailure *llm.RequestStatus  `json:"last_failure,omitempty"`
}

func (e *Engine) recordLLMStatus(auditID string, status llm.RequestStatus) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.llmRequests[auditID] == nil {
		e.llmRequests[auditID] = make(map[string]llm.RequestStatus)
	}
	switch status.Stage {
	case "failed":
		e.llmFailures[auditID] = status
		delete(e.llmRequests[auditID], status.ID)
	case "succeeded", "cancelled":
		delete(e.llmRequests[auditID], status.ID)
	default:
		e.llmRequests[auditID][status.ID] = status
	}
	if len(e.llmRequests[auditID]) == 0 {
		delete(e.llmRequests, auditID)
	}
}

// The activity endpoint can be inspected without loading the mission transcript.
func (e *Engine) LLMActivity(auditID string) LLMActivity {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := LLMActivity{Active: e.activeRuns[auditID], Requests: []llm.RequestStatus{}}
	for _, status := range e.llmRequests[auditID] {
		result.Requests = append(result.Requests, status)
	}
	if failure, ok := e.llmFailures[auditID]; ok {
		result.LastFailure = &failure
	}
	sort.Slice(result.Requests, func(i, j int) bool {
		return result.Requests[i].StartedAt.Before(result.Requests[j].StartedAt)
	})
	return result
}
