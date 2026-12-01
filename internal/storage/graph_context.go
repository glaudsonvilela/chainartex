package storage

import (
	"chainartex/internal/graph"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// ExplorationView reads nodes and edges from one SQLite snapshot. It never reads
// chat messages/events. Invalid evidence fails closed rather than disappearing.
func (s *Store) ExplorationView(ctx context.Context, auditID string) (graph.ExplorationView, error) {
	var out graph.ExplorationView
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = readExplorationView(ctx, tx, auditID)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func readExplorationView(ctx context.Context, tx *sql.Tx, auditID string) (graph.ExplorationView, error) {
	var out graph.ExplorationView
	var existingID string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM audits WHERE id = ?", auditID).Scan(&existingID); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,audit_id,parent_id,anchor_asset_id,worker,kind,title,description,status,severity,category,confidence,evidence_json,remediation,created_at,updated_at FROM exploration_nodes WHERE audit_id=? ORDER BY id`, auditID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var n graph.ExplorationNode
		var evidence, created, updated string
		if err = rows.Scan(&n.ID, &n.AuditID, &n.ParentID, &n.AnchorAssetID, &n.Worker, &n.Kind, &n.Title, &n.Description, &n.Status, &n.Severity, &n.Category, &n.Confidence, &evidence, &n.Remediation, &created, &updated); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal([]byte(evidence), &n.Evidence); err != nil {
			rows.Close()
			return out, fmt.Errorf("invalid stored evidence for node %s: %w", n.ID, err)
		}
		n.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			rows.Close()
			return out, err
		}
		n.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			rows.Close()
			return out, err
		}
		out.Nodes = append(out.Nodes, n)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT id,audit_id,from_id,to_id,relation FROM exploration_edges WHERE audit_id=? ORDER BY id`, auditID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var edge graph.ExplorationEdge
		if err = rows.Scan(&edge.ID, &edge.AuditID, &edge.FromID, &edge.ToID, &edge.Relation); err != nil {
			rows.Close()
			return out, err
		}
		out.Edges = append(out.Edges, edge)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT id,audit_id,type,name,file_path,line,metadata_json FROM asset_nodes WHERE audit_id=? ORDER BY id`, auditID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var n graph.AssetNode
		var metadata string
		if err = rows.Scan(&n.ID, &n.AuditID, &n.Type, &n.Name, &n.FilePath, &n.Line, &metadata); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal([]byte(metadata), &n.Metadata); err != nil {
			rows.Close()
			return out, fmt.Errorf("invalid stored asset metadata for %s: %w", n.ID, err)
		}
		out.AssetNodes = append(out.AssetNodes, n)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT id,audit_id,source_id,target_id,relation FROM asset_edges WHERE audit_id=? ORDER BY id`, auditID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var edge graph.AssetEdge
		if err = rows.Scan(&edge.ID, &edge.AuditID, &edge.SourceID, &edge.TargetID, &edge.Relation); err != nil {
			rows.Close()
			return out, err
		}
		out.AssetEdges = append(out.AssetEdges, edge)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	return out, nil
}

// EvidenceSnapshot is a graph-only snapshot for verifiers. Session contains
// only its host-selected ID; no conversation or event payload is loaded.
func (s *Store) EvidenceSnapshot(ctx context.Context, auditID string) (graph.AuditSnapshot, error) {
	view, err := s.ExplorationView(ctx, auditID)
	if err != nil {
		return graph.AuditSnapshot{}, err
	}
	return graph.AuditSnapshot{Session: graph.AuditSession{ID: auditID}, AssetNodes: view.AssetNodes, AssetEdges: view.AssetEdges, ExplorationNodes: view.Nodes, ExplorationEdges: view.Edges}, nil
}
