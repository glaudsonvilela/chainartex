"use client";

import React, { useMemo } from "react";
import {
  ReactFlow,
  Background,
  Controls,
  MiniMap,
  BackgroundVariant,
  MarkerType,
  type Node,
  type Edge,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";

export type GraphNodeItem = {
  id: string;
  label: string;
  sublabel?: string;
  group: string;
  severity?: string;
  covered?: boolean;
  details?: Record<string, unknown>;
};

export type GraphEdgeItem = {
  id: string;
  from: string;
  to: string;
  label: string;
};

type Props = {
  title: string;
  nodes: GraphNodeItem[];
  edges: GraphEdgeItem[];
  onSelectNode?: (node: GraphNodeItem) => void;
  selectedId?: string;
};

const STYLE_MAP: Record<string, { bg: string; border: string; tag: string; color: string }> = {
  contract: { bg: "#101622", border: "#38bdf8", tag: "CONTRACT", color: "#7dd3fc" },
  interface: { bg: "#141422", border: "#818cf8", tag: "INTERFACE", color: "#a5b4fc" },
  library: { bg: "#171426", border: "#a78bfa", tag: "LIBRARY", color: "#c4b5fd" },
  oracle: { bg: "#22121e", border: "#f472b6", tag: "ORACLE", color: "#f9a8d4" },
  token: { bg: "#0d1f1b", border: "#10b981", tag: "VALUE FLOW", color: "#34d399" },
  role: { bg: "#21190e", border: "#f59e0b", tag: "ROLE", color: "#fbbf24" },
  goal: { bg: "#0d211b", border: "#10b981", tag: "GOAL", color: "#34d399" },
  planner: { bg: "#101a28", border: "#38bdf8", tag: "PLANNER", color: "#7dd3fc" },
  intent: { bg: "#0f1b24", border: "#06b6d4", tag: "INTENT", color: "#22d3ee" },
  fact: { bg: "#0f1e1c", border: "#14b8a6", tag: "FACT", color: "#2dd4bf" },
  hint: { bg: "#21190e", border: "#f59e0b", tag: "HINT", color: "#fbbf24" },
  discarded: { bg: "#16161a", border: "#52525b", tag: "DISCARDED", color: "#a1a1aa" },
  recon: { bg: "#0f1c24", border: "#22d3ee", tag: "RECON", color: "#67e8f9" },
  tool_run: { bg: "#181426", border: "#a78bfa", tag: "TOOL", color: "#c4b5fd" },
  test_run: { bg: "#0f2018", border: "#34d399", tag: "FOUNDRY", color: "#6ee7b7" },
  invariant_run: { bg: "#241219", border: "#fb7185", tag: "PROOF", color: "#fda4af" },
  hypothesis: { bg: "#131926", border: "#60a5fa", tag: "HYPOTHESIS", color: "#93c5fd" },
  finding: { bg: "#291013", border: "#ef4444", tag: "FINDING", color: "#fca5a5" },
};

function styleFor(n: GraphNodeItem) {
  if (n.group === "finding") {
    const s = (n.severity || "").toLowerCase();
    if (s === "critical") return { bg: "#2b1013", border: "#ef4444", tag: "CRITICAL", color: "#fca5a5" };
    if (s === "high") return { bg: "#28160d", border: "#f97316", tag: "HIGH", color: "#fdba74" };
    if (s === "medium") return { bg: "#261f0c", border: "#eab308", tag: "MEDIUM", color: "#fde047" };
    return { bg: "#0f2116", border: "#22c55e", tag: "LOW", color: "#86efac" };
  }
  const base = STYLE_MAP[n.group] || { bg: "#141418", border: "#52525b", tag: n.group.toUpperCase(), color: "#d4d4d8" };
  if (n.covered) return { ...base, border: "#10b981" };
  return base;
}

export default function InteractiveGraph({ title, nodes, edges, onSelectNode, selectedId }: Props) {
  const itemById = useMemo(() => {
    const m = new Map<string, GraphNodeItem>();
    for (const n of nodes) m.set(n.id, n);
    return m;
  }, [nodes]);

  const { rfNodes, rfEdges } = useMemo(() => {
    const limited = nodes.slice(0, 120);
    const idSet = new Set(limited.map((n) => n.id));
    const colMap: Record<string, number> = {
      goal: 0,
      planner: 0,
      contract: 0,
      interface: 0,
      library: 0,
      intent: 1,
      hypothesis: 1,
      recon: 1,
      tool_run: 1,
      role: 1,
      oracle: 1,
      test_run: 1,
      token: 2,
      fact: 2,
      hint: 2,
      invariant_run: 2,
      discarded: 2,
      finding: 2,
    };

    const buckets: Record<number, GraphNodeItem[]> = { 0: [], 1: [], 2: [] };
    for (const n of limited) {
      buckets[colMap[n.group] ?? 1].push(n);
    }

    const rfNodes: Node[] = [];
    [0, 1, 2].forEach((col) => {
      buckets[col].forEach((n, idx) => {
        const st = styleFor(n);
        const isSel = n.id === selectedId;
        rfNodes.push({
          id: n.id,
          position: { x: col * 340 + 24, y: idx * 96 + 24 },
          data: {
            label: (
              <div style={{ textAlign: "left", lineHeight: 1.35 }}>
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 4 }}>
                  <span
                    style={{
                      fontSize: 9.5,
                      fontWeight: 700,
                      letterSpacing: "0.06em",
                      color: st.color,
                      fontFamily: "var(--font-mono), monospace",
                    }}
                  >
                    {st.tag}
                  </span>
                  {n.covered && (
                    <span
                      style={{
                        width: 7,
                        height: 7,
                        borderRadius: "50%",
                        background: "#10b981",
                        boxShadow: "0 0 8px #10b981",
                      }}
                    />
                  )}
                </div>
                <div style={{ fontSize: 12.5, fontWeight: 600, color: "#fafafa", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                  {n.label}
                </div>
                {n.sublabel && (
                  <div style={{ fontSize: 10.5, color: "#a1a1aa", fontFamily: "var(--font-mono), monospace", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", marginTop: 2 }}>
                    {n.sublabel}
                  </div>
                )}
              </div>
            ),
          },
          style: {
            width: 260,
            padding: "9px 12px",
            borderRadius: 10,
            background: st.bg,
            border: isSel ? `2px solid #fafafa` : `1px solid ${st.border}`,
            boxShadow: isSel ? `0 0 0 3px rgba(250,250,250,0.18)` : `0 4px 18px rgba(0,0,0,0.35)`,
            color: "#fafafa",
          },
        });
      });
    });

    const rfEdges: Edge[] = edges
      .filter((e) => idSet.has(e.from) && idSet.has(e.to))
      .slice(0, 180)
      .map((e) => ({
        id: e.id,
        source: e.from,
        target: e.to,
        label: e.label,
        animated: e.label === "spawns" || e.label === "proves" || e.label === "upgrades_to",
        style: { stroke: "#3f3f46", strokeWidth: 1.5 },
        labelStyle: { fill: "#a1a1aa", fontSize: 10, fontFamily: "var(--font-mono), monospace" },
        labelBgStyle: { fill: "#09090b", fillOpacity: 0.9 },
        markerEnd: { type: MarkerType.ArrowClosed, color: "#52525b" },
      }));

    return { rfNodes, rfEdges };
  }, [nodes, edges, selectedId]);

  return (
    <div className="graph-shell">
      <div className="graph-toolbar">
        <div className="mono" style={{ fontSize: 11.5, color: "#e4e4e7" }}>
          {title} <span style={{ color: "#71717a" }}>— {nodes.length} nodes / {edges.length} edges</span>
        </div>
        <div className="muted" style={{ fontSize: 11 }}>Drag nodes • Scroll to zoom • Click to inspect</div>
      </div>

      <div style={{ flex: 1, width: "100%", height: "calc(100vh - 108px)", minHeight: 520 }}>
        <ReactFlow
          nodes={rfNodes}
          edges={rfEdges}
          fitView
          fitViewOptions={{ padding: 0.2 }}
          onNodeClick={(_, node) => {
            const found = itemById.get(node.id);
            if (found) onSelectNode?.(found);
          }}
          proOptions={{ hideAttribution: true }}
        >
          <Background variant={BackgroundVariant.Dots} gap={20} size={1} color="#27272a" />
          <Controls
            style={{
              background: "#141418",
              border: "1px solid #27272a",
              borderRadius: 8,
            }}
          />
          <MiniMap
            style={{ background: "#0c0c0f", border: "1px solid #27272a", borderRadius: 8 }}
            nodeColor="#10b981"
            maskColor="rgba(9, 9, 11, 0.72)"
          />
        </ReactFlow>
      </div>
    </div>
  );
}
