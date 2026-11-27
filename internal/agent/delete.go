package agent

import "errors"

var ErrAuditActive = errors.New("A missão está em execução. Aguarde a conclusão antes de excluí-la.")

func (e *Engine) IsAuditActive(auditID string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeRuns[auditID]
}

// Serialize deletion with starts/resumes, including the interval before the
// execution goroutine registers its guard. Stale sessions from a previous
// process can still be removed even if their saved status says running.
func (e *Engine) DeleteAudit(auditID string) error {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activeRuns[auditID] {
		return ErrAuditActive
	}
	if err := e.store.DeleteAudit(auditID); err != nil {
		return err
	}
	delete(e.sessionKeys, auditID)
	delete(e.huntModes, auditID)
	delete(e.llmRequests, auditID)
	delete(e.llmFailures, auditID)
	return nil
}
