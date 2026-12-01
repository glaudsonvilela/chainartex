package storage

import (
	"context"
	"sort"

	"chainartex/internal/graph"
)

// CampaignSnapshot is an operator-facing read model. Its components are
// collected inside one SQLite snapshot, so concurrent writers cannot cause the
// queue, graph, history and counts to describe different database revisions.
type CampaignSnapshot struct {
	Graph   graph.AuditSnapshot
	Quests  []graph.Quest
	Events  []graph.QuestEvent
	Metrics graph.QuestHistoryMetrics
	Attempts []graph.QuestAttemptRecord
	AttemptMetrics graph.QuestAttemptMetrics
	AttemptCoverage graph.QuestAttemptCoverage
}

func (s *Store) CampaignSnapshot(ctx context.Context, auditID string, eventLimit int) (CampaignSnapshot, error) {
	var out CampaignSnapshot
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	view, err := readExplorationView(ctx, tx, auditID)
	if err != nil {
		return CampaignSnapshot{}, err
	}
	// Preserve the previous campaign's chronological graph ordering.
	sort.SliceStable(view.Nodes, func(i, j int) bool {
		return view.Nodes[i].CreatedAt.Before(view.Nodes[j].CreatedAt)
	})
	out.Graph = graph.AuditSnapshot{Session: graph.AuditSession{ID: auditID}, AssetNodes: view.AssetNodes, AssetEdges: view.AssetEdges, ExplorationNodes: view.Nodes, ExplorationEdges: view.Edges}
	if out.Quests, err = listCampaignQuests(tx, auditID); err != nil {
		return CampaignSnapshot{}, err
	}
	if out.Events, err = listCampaignQuestEvents(tx, auditID, eventLimit); err != nil {
		return CampaignSnapshot{}, err
	}
	if out.Metrics, err = readQuestHistoryMetrics(tx, auditID); err != nil {
		return CampaignSnapshot{}, err
	}
	if out.Attempts, err = listQuestAttemptRecords(tx, auditID, eventLimit); err != nil {
		return CampaignSnapshot{}, err
	}
	if out.AttemptMetrics, err = readQuestAttemptMetrics(tx, auditID); err != nil {
		return CampaignSnapshot{}, err
	}
	if out.AttemptCoverage, err = readQuestAttemptCoverage(tx, auditID); err != nil {
		return CampaignSnapshot{}, err
	}
	if err = tx.Commit(); err != nil {
		return CampaignSnapshot{}, err
	}
	return out, nil
}
