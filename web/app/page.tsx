"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Bot,
  ChevronDown,
  ChevronRight,
  Cpu,
  Download,
  GitBranch,
  Layers,
  MessageSquareCode,
  Network,
  Paperclip,
  Plus,
  Radar,
  RefreshCw,
  Send,
  Settings,
  ShieldAlert,
  ShieldCheck,
  Terminal,
  Trash2,
  Wrench,
  X,
  Zap,
} from "lucide-react";
import InteractiveGraph, { GraphEdgeItem, GraphNodeItem } from "./components/InteractiveGraph";
import MarkdownMessage from "./components/MarkdownMessage";
import LLMActivity from "./components/LLMActivity";
import CampaignBoard from "./components/CampaignBoard";
import ProgressMessage, { ProgressExplanation } from "./components/ProgressMessage";

const API_BASE = process.env.NEXT_PUBLIC_API_BASE || "http://127.0.0.1:8090";

type Section = "chat" | "radar" | "exploration_graph" | "asset_graph" | "findings" | "settings";

type RadarCandidate = {
  id: string;
  chain: string;
  chain_id: number;
  rpc_url: string;
  source: string;
  category: string;
  name: string;
  symbol: string;
  contract_address: string;
  pool_address?: string;
  dex_id?: string;
  liquidity_usd: number;
  liquidity_status?: string;
  observation_status?: string;
  observation_reason?: string;
  observed_block?: string;
  reserve_evidence?: { status: string; reason: string; reserve_usdc?: string; block?: string; observed_at: string };
  quote_balances?: { token: string; raw_balance?: string; status: string; decimals: number }[];
  volume_24h_usd: number;
  fdv_usd?: number;
  created_at: string;
  age_minutes: number;
  code_size_bytes: number;
  is_proxy: boolean;
  implementation?: string;
  verified_source: boolean;
  risk_score: number;
  risk_level: string;
  risk_signals: string[];
  danger_selectors?: string[];
  explorer_url: string;
  dex_url?: string;
};

type RadarScanResult = {
  reports_found: number; inspected: number; not_inspected: number; qualified: number; excluded: Record<string, number>;
  filter: {liquidity_mode: string; min_reserve_usdc: number; min_liquidity_usd: number};
  scanned_at: string;
  duration_ms: number;
  total_discovered: number;
  candidates: RadarCandidate[];
};

type RadarAutoPilotStatus = {
  enabled: boolean;
  interval_minutes: number;
  last_scan_at?: string;
  last_audited_id?: string;
  last_target?: string;
  audited_targets: string[];
};

type ConfigInfo = {
  llm_provider: string;
  llm_model: string;
  llm_configured: boolean;
  max_turns: number;
  max_token_budget: number;
  require_approval: boolean;
  default_rpc?: string;
  tools: { foundry: boolean; slither: boolean; aderyn: boolean; heimdall?: boolean; halmos?: boolean };
};

type AuditSession = {
  id: string;
  name: string;
  target_path: string;
  objective: string;
  status: string;
  current_turn: number;
  max_turns: number;
  tokens_used: number;
  max_token_budget: number;
  llm_provider: string;
  llm_model: string;
  summary: string;
  created_at: string;
  can_delete?: boolean;
  hunt_mode: boolean;
};

type MarkdownAttachment = { name: string; content: string; size: number };

type AssetNode = { id: string; type: string; name: string; file_path: string; line: number; metadata?: Record<string, unknown> };
type AssetEdge = { id: string; source_id: string; target_id: string; relation: string };
type ExplorationNode = {
  id: string;
  anchor_asset_id?: string;
  worker: string;
  kind: string;
  title: string;
  description: string;
  status: string;
  severity: string;
  category: string;
  confidence: number;
  remediation?: string;
  evidence?: Record<string, unknown>;
};
type ExplorationEdge = { id: string; from_id: string; to_id: string; relation: string };
type ChatMessage = { metadata?: { progress?: ProgressExplanation }; id: number; role: string; agent: string; kind: string; title?: string; content: string; timestamp: string };
type AuditEvent = { id: number; timestamp: string; agent: string; type: string; message: string };

type AuditSnapshot = {
  session: AuditSession;
  asset_nodes: AssetNode[];
  asset_edges: AssetEdge[];
  exploration_nodes: ExplorationNode[];
  exploration_edges: ExplorationEdge[];
  messages: ChatMessage[];
  events: AuditEvent[];
};

type AuditDelta = {
  session: AuditSession;
  messages: ChatMessage[];
  events: AuditEvent[];
  exploration_nodes: ExplorationNode[];
  exploration_edges: ExplorationEdge[];
  asset_node_count: number;
};

export default function ArtexWeb3Console() {
  const [section, setSection] = useState<Section>("chat");
  const [cfg, setCfg] = useState<ConfigInfo | null>(null);
  const [audits, setAudits] = useState<AuditSession[]>([]);
  const [selectedId, setSelectedId] = useState<string>("");
  const [snapshot, setSnapshot] = useState<AuditSnapshot | null>(null);
  const [pendingDelete, setPendingDelete] = useState<AuditSession | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  const [missionNotice, setMissionNotice] = useState("");

  // Auto-Chat Composer State
  const [chatInput, setChatInput] = useState("");
  const [chain, setChain] = useState("auto");
  const [networkHint, setNetworkHint] = useState("");
  const [huntMode, setHuntMode] = useState(true);
  const [attachments, setAttachments] = useState<MarkdownAttachment[]>([]);
  const [readingFiles, setReadingFiles] = useState(false);
  const attachmentInputRef = useRef<HTMLInputElement | null>(null);
  const draftVersionRef = useRef(0);
  const [busy, setBusy] = useState(false);
  const [chatError, setChatError] = useState("");
  const [expandedTools, setExpandedTools] = useState<Record<number, boolean>>({});

  // Settings State
  const [llmProvider, setLlmProvider] = useState("nvidia");
  const [llmModel, setLlmModel] = useState("");
  const [llmApiKey, setLlmApiKey] = useState("");
  const [apiToken, setApiToken] = useState("");
  const [customRpc, setCustomRpc] = useState("");
  const [requireApproval, setRequireApproval] = useState(false);

  // Graph & Findings State
  const [selectedNode, setSelectedNode] = useState<GraphNodeItem | null>(null);
  const [selectedFindingId, setSelectedFindingId] = useState<string>("");
  const [assetFilter, setAssetFilter] = useState<string>("all");

  // Live EVM Radar State ($1k+ Liquidity New Contracts)
  const [radarChains, setRadarChains] = useState<string[]>(["base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"]);
  const [radarMode, setRadarMode] = useState("reserve_usdc");
  const verificationPanelRef = useRef<HTMLDivElement | null>(null);
  const [verificationLabel, setVerificationLabel] = useState("");
  const [verificationPath, setVerificationPath] = useState("");
  const [verificationAuthorized, setVerificationAuthorized] = useState(false);
  const [verificationBusy, setVerificationBusy] = useState(false);
  const [verificationError, setVerificationError] = useState("");
  useEffect(() => { if (verificationLabel) verificationPanelRef.current?.scrollIntoView({behavior:"smooth",block:"start"}); }, [verificationLabel]);
  const [radarMinLiq, setRadarMinLiq] = useState<number>(1000);
  const [radarMaxAgeHours, setRadarMaxAgeHours] = useState<number>(48);
  const [radarLoading, setRadarLoading] = useState<boolean>(false);
  const [radarError, setRadarError] = useState<string>("");
  const [radarResult, setRadarResult] = useState<RadarScanResult | null>(null);
  const [radarAutoPilot, setRadarAutoPilot] = useState<RadarAutoPilotStatus | null>(null);

  useEffect(() => {
    if (selectedId || !chatInput.trim()) { setNetworkHint(""); return; }
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const res = await fetch(`${API_BASE}/api/chat/network`, {
          method:"POST", headers:authHeaders({"Content-Type":"application/json"}), signal:controller.signal,
          body:JSON.stringify({message:chatInput,chain,rpc_url:customRpc}),
        });
        const data = await res.json();
        if (!controller.signal.aborted) setNetworkHint(res.ok ? (data.chain ? `Rede: ${data.chain}${chain === "auto" ? " (detectada)" : " (selecionada)"}` : "Rede não identificada; opcional para projeto local.") : data.error);
      } catch { if (!controller.signal.aborted) setNetworkHint("Não foi possível conferir a rede agora."); }
    }, 350);
    return () => {clearTimeout(timer);controller.abort();};
  }, [chatInput,chain,customRpc,selectedId,apiToken]);

  const didAutoSelectRef = useRef(false);
  const didChooseLLMProviderRef = useRef(false);
  const prevMsgCountRef = useRef(0);
  const lastMsgIdRef = useRef(0);
  const lastEventIdRef = useRef(0);
  const assetCountRef = useRef(0);
  const streamEndRef = useRef<HTMLDivElement | null>(null);
  const deleteDialogRef = useRef<HTMLDialogElement | null>(null);
  const selectedIdRef = useRef("");
  const listVersionRef = useRef(0);

  function authHeaders(extra?: Record<string, string>): Record<string, string> {
    const h: Record<string, string> = { ...(extra || {}) };
    if (apiToken.trim()) {
      h["X-ChainArtex-Token"] = apiToken.trim();
    }
    return h;
  }

  function selectAudit(id: string) {
    if (selectedIdRef.current === id) return;
    selectedIdRef.current = id;
    listVersionRef.current += 1;
    setSelectedId(id);
    setSnapshot(null);
    setSelectedNode(null);
    setSelectedFindingId("");
    draftVersionRef.current += 1;
    setAttachments([]);
    setChatInput("");
    setChatError("");
  }

  async function refreshList() {
    const version = listVersionRef.current;
    try {
      const [aRes, cRes] = await Promise.all([
        fetch(`${API_BASE}/api/audits`, { headers: authHeaders() }),
        fetch(`${API_BASE}/api/config`, { headers: authHeaders() }),
      ]);
      if (aRes.ok) {
        const data = await aRes.json();
        const list: AuditSession[] = Array.isArray(data.audits) ? data.audits : [];
        if (version === listVersionRef.current) {
          setAudits(list);
          if (selectedIdRef.current && !list.some((a) => a.id === selectedIdRef.current)) {
            selectAudit("");
          }
        }
      }
      if (cRes.ok) {
        const config: ConfigInfo = await cRes.json();
        setCfg(config);
        if (!didChooseLLMProviderRef.current) {
          setLlmProvider(config.llm_provider);
        }
      }
    } catch {
      // backend offline
    }
  }

  async function loadSnapshot(id: string) {
    if (!id) return;
    try {
      const res = await fetch(`${API_BASE}/api/audits/${id}`, { headers: authHeaders() });
      if (res.ok) {
        const data: AuditSnapshot = await res.json();
        if (selectedIdRef.current !== id) return;
        const msgs = Array.isArray(data.messages) ? data.messages : [];
        const evs = Array.isArray(data.events) ? data.events : [];
        const assets = Array.isArray(data.asset_nodes) ? data.asset_nodes : [];
        lastMsgIdRef.current = msgs.length > 0 ? msgs[msgs.length - 1].id : 0;
        lastEventIdRef.current = evs.length > 0 ? evs[evs.length - 1].id : 0;
        assetCountRef.current = assets.length;
        setSnapshot({
          session: data.session,
          asset_nodes: assets,
          asset_edges: Array.isArray(data.asset_edges) ? data.asset_edges : [],
          exploration_nodes: Array.isArray(data.exploration_nodes) ? data.exploration_nodes : [],
          exploration_edges: Array.isArray(data.exploration_edges) ? data.exploration_edges : [],
          messages: msgs,
          events: evs,
        });
      }
    } catch {
      // ignore
    }
  }

  async function loadDelta(id: string) {
    if (!id) return;
    if (lastMsgIdRef.current === 0 && lastEventIdRef.current === 0) {
      await loadSnapshot(id);
      return;
    }
    try {
      const res = await fetch(
        `${API_BASE}/api/audits/${id}/delta?since_msg_id=${lastMsgIdRef.current}&since_event_id=${lastEventIdRef.current}`,
        { headers: authHeaders() }
      );
      if (!res.ok) return;
      const delta: AuditDelta = await res.json();
      if (selectedIdRef.current !== id) return;
      if (typeof delta.asset_node_count === "number" && delta.asset_node_count !== assetCountRef.current) {
        await loadSnapshot(id);
        return;
      }
      const newMsgs = Array.isArray(delta.messages) ? delta.messages : [];
      const newEvs = Array.isArray(delta.events) ? delta.events : [];
      if (newMsgs.length > 0) {
        lastMsgIdRef.current = newMsgs[newMsgs.length - 1].id;
      }
      if (newEvs.length > 0) {
        lastEventIdRef.current = newEvs[newEvs.length - 1].id;
      }
      setSnapshot((prev) => {
        if (!prev || prev.session.id !== id) return prev;
        const seenMsg = new Set(prev.messages.map((m) => m.id));
        const seenEv = new Set(prev.events.map((e) => e.id));
        return {
          ...prev,
          session: delta.session || prev.session,
          exploration_nodes: Array.isArray(delta.exploration_nodes) ? delta.exploration_nodes : prev.exploration_nodes,
          exploration_edges: Array.isArray(delta.exploration_edges) ? delta.exploration_edges : prev.exploration_edges,
          messages: newMsgs.length > 0 ? [...prev.messages, ...newMsgs.filter((m) => !seenMsg.has(m.id))] : prev.messages,
          events: newEvs.length > 0 ? [...prev.events, ...newEvs.filter((e) => !seenEv.has(e.id))] : prev.events,
        };
      });
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    refreshList();
    const t = setInterval(refreshList, 5000);
    return () => clearInterval(t);
  }, []);

  useEffect(() => {
    const dialog = deleteDialogRef.current;
    if (pendingDelete && dialog && !dialog.open) dialog.showModal();
    else if (!pendingDelete && dialog?.open) dialog.close();
  }, [pendingDelete]);

  async function deleteMission() {
    if (!pendingDelete || deleting) return;
    const mission = pendingDelete;
    setDeleting(true);
    setDeleteError("");
    try {
      const res = await fetch(`${API_BASE}/api/audits/${encodeURIComponent(mission.id)}`, { method: "DELETE" });
      if (!res.ok && res.status !== 404) {
        const data = await res.json().catch(() => null);
        throw new Error(data?.error || "Não foi possível excluir a missão. Tente novamente.");
      }
      listVersionRef.current += 1;
      setAudits((current) => current.filter((a) => a.id !== mission.id));
      didAutoSelectRef.current = true;
      if (selectedIdRef.current === mission.id) {
        selectAudit("");
        setSection("chat");
        setChatInput("");
        setExpandedTools({});
      }
      setPendingDelete(null);
      setMissionNotice(`Missão “${mission.name}” excluída.`);
      await refreshList();
    } catch (error) {
      setDeleteError(error instanceof Error ? error.message : "Não foi possível excluir a missão. Verifique a conexão e tente novamente.");
    } finally {
      setDeleting(false);
    }
  }

  useEffect(() => {
    prevMsgCountRef.current = 0;
    lastMsgIdRef.current = 0;
    lastEventIdRef.current = 0;
    assetCountRef.current = 0;
    setSelectedNode(null);
    if (!selectedId) {
      setSnapshot(null);
      return;
    }
    loadSnapshot(selectedId);
    const tokenQuery = apiToken.trim() ? `?token=${encodeURIComponent(apiToken.trim())}` : "";
    const es = new EventSource(`${API_BASE}/api/audits/${selectedId}/stream${tokenQuery}`);
    es.onmessage = () => loadDelta(selectedId);
    const t = setInterval(() => loadDelta(selectedId), 3000);
    return () => {
      es.close();
      clearInterval(t);
    };
  }, [selectedId, apiToken]);

  useEffect(() => {
    const count = snapshot?.messages?.length || 0;
    if (section === "chat" && count > prevMsgCountRef.current) {
      prevMsgCountRef.current = count;
      streamEndRef.current?.scrollIntoView({ behavior: "smooth" });
    }
  }, [snapshot?.messages?.length, section]);

  async function addMarkdownFiles(files: FileList | null) {
    if (!files?.length || busy || readingFiles) return;
    const version = draftVersionRef.current;
    const selected = Array.from(files);
    setReadingFiles(true);
    setChatError("");
    try {
      if (attachments.length + selected.length > 5) throw new Error("Anexe no máximo 5 arquivos .md.");
      const total = attachments.reduce((sum, file) => sum + file.size, 0) + selected.reduce((sum, file) => sum + file.size, 0);
      if (total > 256 * 1024) throw new Error("Os anexos excedem 256 KiB no total.");
      const loaded: MarkdownAttachment[] = [];
      for (const file of selected) {
        if (!/\.md$/i.test(file.name)) throw new Error(`O arquivo ${file.name} deve ter extensão .md.`);
        if (file.size > 64 * 1024) throw new Error(`O arquivo ${file.name} excede 64 KiB.`);
        let content: string;
        try { content = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer()); }
        catch { throw new Error(`O arquivo ${file.name} precisa estar em UTF-8.`); }
        if (!content.trim() || content.includes("\0")) throw new Error(`O arquivo ${file.name} deve conter texto não vazio.`);
        loaded.push({ name: file.name, content, size: file.size });
      }
      if (version === draftVersionRef.current) setAttachments((current) => [...current, ...loaded]);
    } catch (error) {
      if (version === draftVersionRef.current) setChatError(error instanceof Error ? error.message : "Não foi possível ler o arquivo.");
    } finally {
      setReadingFiles(false);
      if (attachmentInputRef.current) attachmentInputRef.current.value = "";
    }
  }

  async function handleChatSubmit(overrideText?: string) {
    const text = (overrideText ?? chatInput).trim();
    if ((!text && !attachments.length) || busy || readingFiles) return;
    const version = draftVersionRef.current;
    const submittedAttachments = attachments.map(({ name, content }) => ({ name, content }));
    setBusy(true);
    setChatError("");
    setChatInput("");
    try {
      if (!selectedId) {
        const res = await fetch(`${API_BASE}/api/chat/start`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            message: text,
            attachments: submittedAttachments,
            chain,
            hunt_mode: huntMode,
            rpc_url: customRpc || undefined,
            require_approval: requireApproval,
            llm_provider: llmProvider,
            llm_model: llmModel || undefined,
            llm_api_key: llmApiKey || undefined,
          }),
        });
        if (!res.ok) { const body = await res.json(); throw new Error(body.error || "Não foi possível iniciar a missão."); }
        if (res.ok) {
          const created: AuditSession = await res.json();
          didAutoSelectRef.current = true;
          selectAudit(created.id);
          await refreshList();
          await loadSnapshot(created.id);
        }
      } else {
        const res = await fetch(`${API_BASE}/api/audits/${selectedId}/chat`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ message: text, attachments: submittedAttachments }),
        });
        if (!res.ok) { const body = await res.json(); throw new Error(body.error || "Não foi possível enviar a mensagem."); }
        await loadSnapshot(selectedId);
      }
      if (version === draftVersionRef.current) setAttachments([]);
    } catch (error) {
      setChatError(error instanceof Error ? error.message : "Falha de conexão.");
      if (!overrideText && version === draftVersionRef.current) setChatInput(text);
    } finally {
      setBusy(false);
    }
  }

  async function sendApproval(allow: boolean) {
    if (!selectedId) return;
    await fetch(`${API_BASE}/api/audits/${selectedId}/approve`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ allow }),
    });
    await loadSnapshot(selectedId);
  }

  async function stopCampaign() {
    if (!selectedId) return;
    await fetch(`${API_BASE}/api/audits/${selectedId}/stop`, { method: "POST" });
    await loadSnapshot(selectedId);
  }

  async function continueCampaign() {
    if (!selectedId) return;
    await fetch(`${API_BASE}/api/audits/${selectedId}/continue`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        focus: "Continue a atender ao pedido usando as evidências salvas e escolhendo as próximas ações conforme necessário.",
        extra_turns: 50,
        extra_tokens: 1200000,
      }),
    });
    await refreshList();
    await loadSnapshot(selectedId);
  }

  function toggleToolCard(msgId: number) {
    setExpandedTools((prev) => ({ ...prev, [msgId]: !prev[msgId] }));
  }

  function toggleRadarChain(ch: string) {
    setRadarResult(null);
    setRadarChains((prev) => (prev.includes(ch) ? (prev.length > 1 ? prev.filter((x) => x !== ch) : prev) : [...prev, ch]));
  }

  async function startLocalVerification() {
    if (!verificationAuthorized || !verificationPath.startsWith("/") || verificationBusy) return;
    setVerificationBusy(true); setVerificationError("");
    try {
      const res = await fetch(`${API_BASE}/api/local-verifications`, {
        method: "POST", headers: authHeaders({"Content-Type":"application/json"}),
        body: JSON.stringify({path:verificationPath, authorized:verificationAuthorized}),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "Não foi possível abrir a verificação local.");
      didAutoSelectRef.current = true;
      selectAudit(data.id); setSection("chat"); setVerificationLabel("");
      await refreshList(); await loadSnapshot(data.id);
    } catch(e) {setVerificationError(e instanceof Error ? e.message : "Falha ao abrir verificação.");}
    finally {setVerificationBusy(false);}
  }

  async function runRadarScan() {
    if (radarLoading) return;
    setRadarLoading(true);
    setRadarError("");
    try {
      const [scanRes, apRes] = await Promise.all([
        fetch(`${API_BASE}/api/radar/scan`, {
          method: "POST",
          headers: authHeaders({ "Content-Type": "application/json" }),
          body: JSON.stringify({
            chains: radarChains,
            liquidity_mode: radarMode,
            min_reserve_usdc: radarMinLiq,
            min_liquidity_usd: radarMinLiq >= 100 ? radarMinLiq : 1000,
            max_age_hours: radarMaxAgeHours,
            only_high_risk: false,
            limit: 30,
          }),
        }),
        fetch(`${API_BASE}/api/radar/autopilot`, { headers: authHeaders() }),
      ]);
      if (!scanRes.ok) {
        const errBody = await scanRes.json().catch(() => null);
        throw new Error(errBody?.error || "Falha ao escanear novos contratos EVM.");
      }
      const data: RadarScanResult = await scanRes.json();
      setRadarResult(data);
      if (apRes.ok) {
        setRadarAutoPilot(await apRes.json());
      }
    } catch (e) {
      setRadarError(e instanceof Error ? e.message : "Erro ao consultar o Live EVM Radar.");
    } finally {
      setRadarLoading(false);
    }
  }

  async function toggleRadarAutoPilot(enable: boolean) {
    try {
      const res = await fetch(`${API_BASE}/api/radar/autopilot`, {
        method: "POST",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify({
          enabled: enable,
          interval_minutes: 5,
          filter: {
            chains: radarChains,
            liquidity_mode: radarMode,
            min_reserve_usdc: radarMinLiq,
            min_liquidity_usd: radarMinLiq >= 100 ? radarMinLiq : 1000,
            max_age_hours: radarMaxAgeHours,
            only_high_risk: false,
            limit: 25,
          },
        }),
      });
      if (res.ok) {
        setRadarAutoPilot(await res.json());
        await refreshList();
      }
    } catch {
      // ignore
    }
  }

  const findings = useMemo(
    () => (snapshot?.exploration_nodes || []).filter((n) => n.kind === "finding"),
    [snapshot]
  );

  const coveredAssetIDs = useMemo(() => {
    const s = new Set<string>();
    for (const n of snapshot?.exploration_nodes || []) {
      if (n.anchor_asset_id && n.kind === "finding" && n.status === "confirmed" && n.evidence?.judge_approved === true && n.evidence?.proof_status === "VERIFIED-POC") s.add(n.anchor_asset_id);
    }
    return s;
  }, [snapshot]);

  const assetGraph = useMemo(() => {
    const raw = snapshot?.asset_nodes || [];
    const filtered = assetFilter === "all" ? raw : raw.filter((n) => n.type === assetFilter);
    const nodes: GraphNodeItem[] = filtered.map((n) => ({
      id: n.id,
      label: n.name,
      sublabel: n.file_path ? `${n.file_path}${n.line ? `:${n.line}` : ""}` : n.type,
      group: n.type,
      covered: coveredAssetIDs.has(n.id),
      details: {
        type: n.type,
        covered: coveredAssetIDs.has(n.id) ? "Evidência revisada" : "Sem evidência revisada",
        file: n.file_path,
        line: n.line,
        ...(n.metadata || {}),
      },
    }));
    const edges: GraphEdgeItem[] = (snapshot?.asset_edges || []).map((e) => ({
      id: e.id,
      from: e.source_id,
      to: e.target_id,
      label: e.relation,
    }));
    return { nodes, edges };
  }, [snapshot, coveredAssetIDs, assetFilter]);

  const explorationGraph = useMemo(() => {
    const nodes: GraphNodeItem[] = (snapshot?.exploration_nodes || []).map((n) => ({
      id: n.id,
      label: n.title,
      sublabel: `${n.worker} • ${n.category}`,
      group: n.kind === "evidence" ? "recon" : n.kind,
      severity: n.severity,
      details: {
        worker: n.worker,
        kind: n.kind,
        status: n.status,
        severity: n.severity,
        category: n.category,
        anchor_asset_id: n.anchor_asset_id || "-",
        description: n.description,
        remediation: n.remediation || "-",
      },
    }));
    const edges: GraphEdgeItem[] = (snapshot?.exploration_edges || []).map((e) => ({
      id: e.id,
      from: e.from_id,
      to: e.to_id,
      label: e.relation,
    }));
    return { nodes, edges };
  }, [snapshot]);

  const activeFinding = useMemo(
    () => findings.find((f) => f.id === selectedFindingId) || findings[0] || null,
    [findings, selectedFindingId]
  );

  const workerStatus = useMemo(() => {
    const nodes = snapshot?.exploration_nodes || [];
    const isRun = snapshot?.session.status === "running";
    const roles = [{id:"explorer",name:"Explorador"},{id:"modeler",name:"Modelador"},{id:"experimenter",name:"Experimentador"}];
    return [
      { id: "planner", name: "Coordenador da missão", active: isRun },
      ...roles.map(role=>({...role,active:isRun && nodes.some(n=>n.kind==="intent"&&n.status==="running"&&n.worker.startsWith(role.id+"-"))})),
    ];
  }, [snapshot]);

  return (
    <div className="artex-shell">
      {/* LEFT NAVIGATION RAIL */}
      <aside className="artex-nav">
        <div className="nav-brand">
          <div className="brand-title">
            <div className="brand-icon">
              <ShieldCheck size={14} />
            </div>
            <span>CHAINARTEX</span>
          </div>
          <span className="pill pill-green" style={{ fontSize: 9.5 }}>EVM</span>
        </div>

        <div style={{ padding: "12px 10px 4px" }}>
          <button
            type="button"
            className="btn-primary"
            style={{ width: "100%" }}
            onClick={() => {
              didAutoSelectRef.current = true;
              selectAudit("");
              setSection("chat");
            }}
          >
            <Plus size={14} />
            <span>Novo Chat Auto</span>
          </button>
        </div>

        <div className="nav-section">
          <div className="nav-label">Workspace</div>
          <button className={`nav-item ${section === "chat" ? "active" : ""}`} onClick={() => setSection("chat")}>
            <span className="nav-item-left"><MessageSquareCode size={15} /><span>Chat Auto</span></span>
            {snapshot?.session.status === "running" && <span className="nav-badge" style={{ color: "#34d399" }}>live</span>}
          </button>
          <button
            className={`nav-item ${section === "radar" ? "active" : ""}`}
            onClick={() => {
              setSection("radar");
              if (!radarResult && !radarLoading) {
                runRadarScan();
              }
            }}
          >
            <span className="nav-item-left"><Radar size={15} color="#22d3ee" /><span>Radar de liquidez</span></span>
            <span className="nav-badge" style={{ color: radarAutoPilot?.enabled ? "#34d399" : "#22d3ee" }}>
              {radarAutoPilot?.enabled ? "AUTO" : radarResult?.total_discovered || "NEW"}
            </span>
          </button>
          <button className={`nav-item ${section === "exploration_graph" ? "active" : ""}`} onClick={() => { setSelectedNode(null); setSection("exploration_graph"); }}>
            <span className="nav-item-left"><GitBranch size={15} /><span>Exploration Graph</span></span>
            <span className="nav-badge">{snapshot?.exploration_nodes.length || 0}</span>
          </button>
          <button className={`nav-item ${section === "asset_graph" ? "active" : ""}`} onClick={() => { setSelectedNode(null); setSection("asset_graph"); }}>
            <span className="nav-item-left"><Network size={15} /><span>Asset Graph</span></span>
            <span className="nav-badge">{snapshot?.asset_nodes.length || 0}</span>
          </button>
          <button className={`nav-item ${section === "findings" ? "active" : ""}`} onClick={() => setSection("findings")}>
            <span className="nav-item-left"><ShieldAlert size={15} /><span>Findings</span></span>
            <span className="nav-badge">{findings.length}</span>
          </button>
          <button className={`nav-item ${section === "settings" ? "active" : ""}`} onClick={() => setSection("settings")}>
            <span className="nav-item-left"><Settings size={15} /><span>Settings</span></span>
          </button>
        </div>

        <div style={{ flex: 1, overflowY: "auto", padding: "10px 10px", borderTop: "1px solid var(--border)", marginTop: 8 }}>
          <div className="nav-label" style={{ paddingLeft: 4 }}>Missões ({audits.length})</div>
          <div className="mission-notice" role="status">{missionNotice}</div>
          {audits.length === 0 && <p className="mission-empty">Nenhuma missão salva.</p>}
          {audits.map((a) => (
            <div key={a.id} className={`mission-row ${a.id === selectedId ? "active" : ""}`}>
              <button
                type="button"
                className="mission-select"
                aria-current={a.id === selectedId ? "true" : undefined}
                onClick={() => {
                  didAutoSelectRef.current = true;
                  selectAudit(a.id);
                  setSection("chat");
                }}
              >
                <span className="mission-title" title={a.name}>{a.name}</span>
                <span className="mono mission-meta" title={`${a.hunt_mode ? `${a.current_turn} turnos • sem limite de turnos` : `${a.current_turn}/${a.max_turns} turnos`} • ${a.tokens_used.toLocaleString()} tokens`}>
                  {a.current_turn}{a.hunt_mode ? " · contínuo" : `/${a.max_turns}`} · {a.tokens_used.toLocaleString()} tok
                </span>
              </button>
              <span className={`mission-dot ${a.can_delete === false ? "pulse live" : ""}`} aria-label={a.can_delete === false ? "Em execução" : a.status} />
              <button
                type="button"
                className="mission-delete"
                aria-label={`Excluir missão ${a.name}`}
                title={a.can_delete === false ? "Aguarde a missão terminar para excluir" : "Excluir missão"}
                disabled={busy || deleting || !(a.can_delete ?? ["completed", "failed"].includes(a.status))}
                onClick={() => {
                  setDeleteError("");
                  setMissionNotice("");
                  setPendingDelete(a);
                }}
              >
                <Trash2 size={14} />
              </button>
            </div>
          ))}
        </div>

        <div className="nav-footer">
          <div style={{ display: "flex", alignItems: "center", gap: 6, color: "#e4e4e7", fontWeight: 600, fontSize: 11, marginBottom: 6 }}>
            <Cpu size={13} color="#34d399" />
            <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {cfg?.llm_model || "Carregando modelo…"}
            </span>
          </div>
          <div style={{ display: "flex", gap: 4, flexWrap: "wrap" }}>
            <span className={`pill ${cfg?.tools.foundry ? "pill-green" : "pill-zinc"}`}>Foundry</span>
            <span className={`pill ${cfg?.tools.slither ? "pill-green" : "pill-zinc"}`}>Slither</span>
            <span className={`pill ${cfg?.tools.heimdall ? "pill-green" : "pill-zinc"}`}>Heimdall</span>
          </div>
        </div>
      </aside>

      <dialog
        ref={deleteDialogRef}
        className="delete-mission-dialog"
        aria-labelledby="delete-mission-title"
        aria-describedby="delete-mission-description"
        onCancel={(event) => {
          event.preventDefault();
          if (!deleting) setPendingDelete(null);
        }}
      >
        <div className="delete-mission-icon"><Trash2 size={22} /></div>
        <h2 id="delete-mission-title">Excluir missão?</h2>
        <p className="delete-mission-name">{pendingDelete?.name}</p>
        <p id="delete-mission-description">O histórico, os grafos e os achados desta missão serão excluídos permanentemente.</p>
        {deleteError && <p className="delete-mission-error" role="alert">{deleteError}</p>}
        <div className="delete-mission-actions">
          <button type="button" className="btn-ghost" autoFocus disabled={deleting} onClick={() => setPendingDelete(null)}>Cancelar</button>
          <button type="button" className="btn-danger" disabled={deleting} onClick={deleteMission}>{deleting ? "Excluindo…" : "Excluir missão"}</button>
        </div>
      </dialog>

      {/* MAIN VIEWPORT */}
      <main className="artex-main">
        <header className="page-header">
          <div className="page-title">
            <Layers size={15} color="#34d399" />
            <span>
              {section === "chat" && (snapshot ? snapshot.session.name : "Nova Missão Autônoma")}
              {section === "radar" && "Radar — Monitoramento de mercado"}
              {section === "exploration_graph" && "Exploration Graph"}
              {section === "asset_graph" && "Asset Graph & Protocol Coverage"}
              {section === "findings" && "Achados e evidências"}
              {section === "settings" && "System Settings"}
            </span>
            {snapshot && (
              <span className={`pill ${snapshot.session.status === "running" ? "pill-green pulse" : snapshot.session.status === "failed" ? "sev-critical" : "pill-zinc"}`}>
                {({ running: "Em execução", completed: "Concluída", paused: "Pausada", waiting_input: "Aguardando informação", failed: "Falha", waiting_approval: "Aguardando aprovação" } as Record<string, string>)[snapshot.session.status] || snapshot.session.status}
              </span>
            )}
          </div>

          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            {snapshot && (
              <>
                <span className="mono muted">
                  {snapshot.session.hunt_mode ? `Contínuo · ${snapshot.session.current_turn} turnos · sem limite` : `Turno ${snapshot.session.current_turn}/${snapshot.session.max_turns}`} • {snapshot.session.tokens_used.toLocaleString()} tok
                </span>
                {snapshot.session.status === "running" && (
                  <button type="button" className="btn-danger" style={{ padding: "5px 10px", fontSize: 12 }} onClick={stopCampaign}>
                    Parar missão
                  </button>
                )}
                {["completed", "failed", "paused", "waiting_input"].includes(snapshot.session.status) && (
                  <button type="button" className="btn-primary" style={{ padding: "5px 10px", fontSize: 12 }} onClick={continueCampaign}>
                    Continuar missão
                  </button>
                )}
                <a href={`${API_BASE}/api/audits/${snapshot.session.id}/report`} target="_blank" rel="noreferrer">
                  <button type="button" className="btn-ghost">
                    <Download size={13} />
                    <span>Report .md</span>
                  </button>
                </a>
              </>
            )}
          </div>
        </header>

        {snapshot && <LLMActivity key={snapshot.session.id} apiBase={API_BASE} auditId={snapshot.session.id} status={snapshot.session.status} />}

        {/* VIEW 1: CHAT AUTO */}
        {section === "chat" && (
          <div className="page-body-flush">
            <div className="exec-split">
              <div className="exec-left">
                <div className="exec-stream">
                  {!snapshot ? (
                    <div style={{ margin: "auto", maxWidth: 620, padding: 20 }}>
                      <div className="pill pill-green" style={{ marginBottom: 14 }}>
                        <Bot size={12} />
                        <span>ARTEX DUAL-GRAPH ENGINE • {cfg?.llm_model || "Carregando modelo…"}</span>
                      </div>
                      <h1 style={{ margin: "0 0 10px 0", fontSize: 24, fontWeight: 700, letterSpacing: "-0.02em" }}>
                        Pesquisa e análise autônoma de protocolos
                      </h1>
                      <p className="muted" style={{ fontSize: 13.5, lineHeight: 1.65, marginBottom: 20 }}>
                        Envie uma instrução natural na caixa abaixo com um contrato <code>0x...</code>, Tx Hash, nome de protocolo ou repositório local. O agente pesquisa fontes e contratos, escolhe as ferramentas conforme o pedido e confirma as evidências. Basta informar o nome do protocolo.
                      </p>
                      <div style={{ display: "grid", gap: 8 }}>
                        <button
                          type="button"
                          className="btn-ghost"
                          style={{ justifyContent: "flex-start", padding: "11px 14px" }}
                          onClick={() =>
                            handleChatSubmit(
                              "Pesquise o protocolo Vesper V2, encontre seus contratos e fontes oficiais e analise a arquitetura."
                            )
                          }
                        >
                          <Activity size={14} color="#34d399" />
                          <span>Pesquisar Vesper V2 pelo nome</span>
                        </button>
                        <button
                          type="button"
                          className="btn-ghost"
                          style={{ justifyContent: "flex-start", padding: "11px 14px" }}
                          onClick={() =>
                            handleChatSubmit(
                              "Pesquise o protocolo Coffer, identifique seus contratos e explique como os títulos e resgates funcionam, com links das fontes."
                            )
                          }
                        >
                          <Terminal size={14} color="#22d3ee" />
                          <span>Encontrar contratos e documentação do Coffer</span>
                        </button>
                        <button
                          type="button"
                          className="btn-ghost"
                          style={{ justifyContent: "flex-start", padding: "11px 14px" }}
                          onClick={() =>
                            handleChatSubmit(
                              "Inspecione on-chain o contrato 0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48 na ethereum, resolva o proxy, use cast call e decompile_heimdall."
                            )
                          }
                        >
                          <Network size={14} color="#f59e0b" />
                          <span>Forense On-Chain: Proxy USDC Mainnet (ZeppelinOS + Heimdall)</span>
                        </button>
                        <button
                          type="button"
                          className="btn-ghost"
                          style={{ justifyContent: "flex-start", padding: "11px 14px", border: "1px solid rgba(34,211,238,0.35)" }}
                          onClick={() => {
                            setSection("radar");
                            runRadarScan();
                          }}
                        >
                          <Radar size={14} color="#22d3ee" />
                          <span>📡 Abrir radar de liquidez — monitoramento de mercado</span>
                        </button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <CampaignBoard key={snapshot.session.id} apiBase={API_BASE} auditId={snapshot.session.id} token={apiToken.trim()} onResume={(message) => { void handleChatSubmit(message); }} />
                      {snapshot.messages.map((m) => {
                        if (m.role === "user") {
                          return <div key={m.id} className="msg-user">{m.content}</div>;
                        }
                        if (m.metadata?.progress && m.kind !== "approval") {
                          return <article key={m.id} className={`msg-thought ${m.kind === "finding_card" ? "finding" : ""}`}>
                            <div className="campaign-heading"><span className="pill pill-green">{m.agent}</span><time className="muted" dateTime={m.timestamp}>{new Date(m.timestamp).toLocaleTimeString("pt-BR")}</time></div>
                            <ProgressMessage progress={m.metadata.progress} content={m.content} title={m.title} summary={m.kind === "summary"} />
                          </article>;
                        }
                        if (m.kind === "tool_card") {
                          const isOpen = !!expandedTools[m.id];
                          return (
                            <div key={m.id} className="tool-card">
                              <div className="tool-card-head" onClick={() => toggleToolCard(m.id)}>
                                <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                                  <Wrench size={13} color="#22d3ee" style={{ flexShrink: 0 }} />
                                  <span className="pill pill-cyan">{m.agent}</span>
                                  <span style={{ color: "#e4e4e7", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                                    {m.title || "Tool execution"}
                                  </span>
                                </div>
                                <span className="muted" style={{ display: "flex", alignItems: "center", gap: 3, flexShrink: 0 }}>
                                  {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                                </span>
                              </div>
                              {isOpen && <div className="tool-accordion-body">{m.content}</div>}
                            </div>
                          );
                        }
                        const cls =
                          m.kind === "summary" ? "summary" : m.kind === "finding_card" ? "finding" : m.kind === "approval" ? "approval" : "";
                        return (
                          <div key={m.id} className={`msg-thought ${cls}`}>
                            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", marginBottom: 8 }}>
                              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                                <span className="pill pill-green">{m.agent}</span>
                                {m.title && <strong style={{ fontSize: 13 }}>{m.title}</strong>}
                              </div>
                              <span className="muted mono" style={{ fontSize: 10.5 }}>
                                {new Date(m.timestamp).toLocaleTimeString()}
                              </span>
                            </div>
                            <MarkdownMessage content={m.content} />
                            {m.kind === "approval" && snapshot.session.status === "waiting_approval" && (
                              <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
                                <button type="button" className="btn-primary" onClick={() => sendApproval(true)}>Approve Foundry</button>
                                <button type="button" className="btn-danger" onClick={() => sendApproval(false)}>Abort</button>
                              </div>
                            )}
                          </div>
                        );
                      })}

                    </>
                  )}
                  <div ref={streamEndRef} />
                </div>

                {/* COMPOSER */}
                <div className="exec-composer">
                  {chatError && <p className="delete-mission-error" role="alert">{chatError}</p>}
                  <div className="composer-options">
                    <span className="pill pill-green">Auto</span>
                    {!selectedId ? (
                      <button type="button" className={huntMode ? "pill pill-green" : "pill pill-zinc"}
                        aria-pressed={huntMode} disabled={busy}
                        onClick={() => setHuntMode((value) => !value)}
                        title="O Auto segue pistas e escolhe suas ferramentas até concluir, esgotar as hipóteses ou atingir o orçamento.">
                        Caça contínua: {huntMode ? "ligada" : "desligada"}
                      </button>
                    ) : <span className={snapshot?.session.hunt_mode ? "pill pill-green" : "pill pill-zinc"}>Caça contínua: {snapshot?.session.hunt_mode ? "ligada" : "desligada"}</span>}
                    <span className="muted">.md · até 5 arquivos · 64 KiB por arquivo</span>
                  </div>
                  {attachments.length > 0 && <div className="attachment-list" aria-label="Arquivos anexados">
                    {attachments.map((file, index) => <div className="attachment-chip" key={`${file.name}-${index}`}>
                      <Paperclip size={13} /><span>{file.name}</span><small>{Math.ceil(file.size / 1024)} KiB</small>
                      <button type="button" disabled={busy || readingFiles} aria-label={`Remover ${file.name}`}
                        onClick={() => setAttachments((current) => current.filter((_, i) => i !== index))}><X size={14} /></button>
                    </div>)}
                  </div>}
                  <input type="file" accept=".md,text/markdown" multiple hidden ref={attachmentInputRef}
                    aria-label="Selecionar arquivos Markdown" onChange={(event) => addMarkdownFiles(event.target.files)} />
                  {!selectedId && networkHint && <div className="muted" role="status" style={{marginBottom:6}}>{networkHint}</div>}
                  <div className="composer-shell">
                    {!selectedId && (
                      <>
                        <select aria-label="Rede da análise" style={{ width: 140, flexShrink: 0, border: "none", background: "#1b1b22" }} value={chain} onChange={(e) => setChain(e.target.value)}>
                          <option value="auto">Detectar rede</option>
                          <option value="optimism">Optimism</option>
                          <option value="ethereum">Ethereum</option>
                          <option value="arbitrum">Arbitrum</option>
                          <option value="base">Base</option>
                          <option value="polygon">Polygon</option>
                          <option value="bsc">BSC</option>
                        </select>
                      </>
                    )}
                    <button type="button" className="attachment-button" aria-label="Anexar arquivo .md"
                      title="Anexar arquivo Markdown" disabled={busy || readingFiles || attachments.length >= 5}
                      onClick={() => attachmentInputRef.current?.click()}><Paperclip size={17} /></button>
                    <input
                      value={chatInput}
                      disabled={busy || readingFiles}
                      onChange={(e) => setChatInput(e.target.value)}
                      placeholder={
                        selectedId
                          ? snapshot?.session.status === "running"
                            ? "Injete uma pista ao vivo no Planner (ex: testar ponte com marketplace ou ETH forçado)..."
                            : "Converse com o Planner (pedir patch Solidity, aprofundar função, rodar Foundry)..."
                          : "Digite uma missão autônoma (endereço 0x..., Tx Hash, protocolo ou pasta local)..."
                      }
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          e.preventDefault();
                          handleChatSubmit();
                        }
                      }}
                    />
                    <button type="button" className="btn-primary" disabled={busy || readingFiles || (!chatInput.trim() && !attachments.length)} onClick={() => handleChatSubmit()}>
                      <Send size={13} />
                      <span>{readingFiles ? "Lendo..." : busy ? "..." : "Enviar"}</span>
                    </button>
                  </div>
                </div>
              </div>

              {/* RIGHT LIVE TELEMETRY RAIL */}
              <aside className="exec-right">
                <div className="panel" style={{ marginBottom: 0 }}>
                  <div className="panel-head">
                    <span style={{ display: "flex", alignItems: "center", gap: 6 }}>
                      <Activity size={13} color="#34d399" /> Agentes Ao Vivo
                    </span>
                  </div>
                  <div className="panel-body" style={{ padding: 10, display: "flex", flexDirection: "column", gap: 6 }}>
                    {workerStatus.map((w) => (
                      <div
                        key={w.id}
                        style={{
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                          padding: "6px 9px",
                          borderRadius: 7,
                          background: "#131318",
                          border: `1px solid ${w.active ? "rgba(16,185,129,0.55)" : "#23232a"}`,
                        }}
                      >
                        <span style={{ fontSize: 12, fontWeight: 500 }}>{w.name}</span>
                        <span className={`pill ${w.active ? "pill-green pulse" : "pill-zinc"}`}>{w.active ? "EM ANDAMENTO" : "AGUARDANDO"}</span>
                      </div>
                    ))}
                  </div>
                </div>

                {snapshot && (
                  <>
                    <div className="panel" style={{ marginBottom: 0 }}>
                      <div className="panel-head">Dual-Graph Memory</div>
                      <div className="panel-body mono" style={{ padding: 12, display: "flex", flexDirection: "column", gap: 6, fontSize: 11.5 }}>
                        <div style={{ display: "flex", justifyContent: "space-between" }}>
                          <span className="muted">Asset Graph</span>
                          <strong>{snapshot.asset_nodes.length} nodes</strong>
                        </div>
                        <div style={{ display: "flex", justifyContent: "space-between" }}>
                          <span className="muted">Exploration</span>
                          <strong>{snapshot.exploration_nodes.length} nodes</strong>
                        </div>
                        <div style={{ display: "flex", justifyContent: "space-between" }}>
                          <span className="muted">Findings</span>
                          <strong style={{ color: "#fb923c" }}>{findings.length}</strong>
                        </div>
                        <div style={{ display: "flex", gap: 6, marginTop: 6 }}>
                          <button type="button" className="btn-ghost" style={{ flex: 1 }} onClick={() => setSection("exploration_graph")}>
                            <GitBranch size={12} /> Exploration
                          </button>
                          <button type="button" className="btn-ghost" style={{ flex: 1 }} onClick={() => setSection("asset_graph")}>
                            <Network size={12} /> Assets
                          </button>
                        </div>
                      </div>
                    </div>

                    <div className="panel" style={{ marginBottom: 0, flex: 1, display: "flex", flexDirection: "column" }}>
                      <div className="panel-head">
                        <span style={{ display: "flex", alignItems: "center", gap: 6 }}>
                          <Terminal size={13} color="#22d3ee" /> Event Stream
                        </span>
                        <span className="muted mono">{snapshot.events.length}</span>
                      </div>
                      <div style={{ padding: 10, overflowY: "auto", maxHeight: 280, fontFamily: "var(--font-mono), monospace", fontSize: 10.5 }}>
                        {[...snapshot.events].reverse().slice(0, 35).map((ev) => (
                          <div key={ev.id} style={{ marginBottom: 6, borderBottom: "1px solid #1d1d22", paddingBottom: 4 }}>
                            <span style={{ color: "#34d399" }}>[{ev.agent}]</span>{" "}
                            <span style={{ color: "#a1a1aa" }}>{ev.message}</span>
                          </div>
                        ))}
                      </div>
                    </div>
                  </>
                )}
              </aside>
            </div>
          </div>
        )}

        {/* VIEW 1.5: LIVE EVM RADAR ($1K+ LIQUIDITY NEW CONTRACTS) */}
        {section === "radar" && (
          <div className="page-body" style={{ overflowY: "auto" }}>
            <div style={{ maxWidth: 1180, margin: "0 auto", display: "flex", flexDirection: "column", gap: 16 }}>
              {/* CONTROLS & AUTO-PILOT BANNER */}
              <div className="panel" style={{ marginBottom: 0 }}>
                <div className="panel-head" style={{ display: "flex", justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: 10 }}>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <Radar size={15} color="#22d3ee" />
                    <span>Dados reportados pelo mercado e observações independentes</span>
                  </div>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <button
                      type="button"
                      className={radarAutoPilot?.enabled ? "btn-primary" : "btn-ghost"}
                      style={{
                        borderColor: radarAutoPilot?.enabled ? "#10b981" : "#27272a",
                        display: "flex",
                        alignItems: "center",
                        gap: 6,
                      }}
                      onClick={() => toggleRadarAutoPilot(!radarAutoPilot?.enabled)}
                    >
                      <Zap size={13} color={radarAutoPilot?.enabled ? "#09090b" : "#34d399"} />
                      <span>
                        Atualização de mercado: {radarAutoPilot?.enabled ? "ATIVO (a cada 5 min)" : "DESLIGADO"}
                      </span>
                    </button>
                    <button
                      type="button"
                      className="btn-primary"
                      disabled={radarLoading}
                      onClick={runRadarScan}
                      style={{ display: "flex", alignItems: "center", gap: 6 }}
                    >
                      <RefreshCw size={13} className={radarLoading ? "pulse" : ""} />
                      <span>{radarLoading ? "Escaneando RPCs & Pools..." : "Escanear Agora"}</span>
                    </button>
                  </div>
                </div>

                <div className="panel-body" style={{ display: "grid", gap: 14 }}>
                  <div style={{ display: "flex", flexWrap: "wrap", gap: 18, alignItems: "center", justifyContent: "space-between" }}>
                    <div>
                      <div className="muted" style={{ fontSize: 11, marginBottom: 6, textTransform: "uppercase" }}>
                        Redes EVM Monitoradas
                      </div>
                      <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                        {[
                          { id: "base", label: "Base" },
                          { id: "arbitrum", label: "Arbitrum" },
                          { id: "bsc", label: "BSC" },
                          { id: "ethereum", label: "Ethereum" },
                          { id: "optimism", label: "Optimism" },
                          { id: "polygon", label: "Polygon" },
                        ].map((net) => {
                          const active = radarChains.includes(net.id);
                          return (
                            <button
                              key={net.id}
                              type="button"
                              className={active ? "pill pill-green" : "pill pill-zinc"}
                              style={{ cursor: "pointer", padding: "5px 10px", fontSize: 11.5 }}
                              onClick={() => toggleRadarChain(net.id)}
                            >
                              {active ? "✓ " : ""}{net.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    <div style={{ display: "flex", gap: 14, flexWrap: "wrap", alignItems: "flex-end" }}>
                      <div>
                        <div className="muted" style={{ fontSize: 11, marginBottom: 4 }}>Critério de liquidez</div>
                        <select aria-label="Critério de liquidez" value={radarMode} onChange={e => {setRadarMode(e.target.value);setRadarResult(null);}}>
                          <option value="reserve_usdc">Reservas observadas — USDC / Uniswap V2</option>
                          <option value="reported">Somente valor reportado — sem confirmação</option>
                        </select>
                        <div className="muted" style={{ fontSize: 11, marginTop: 8, marginBottom: 4 }}>{radarMode === "reserve_usdc" ? "Reserva mínima em USDC (unidades)" : "Liquidez reportada mínima (USD)"}</div>
                        <select
                          style={{ width: 155 }}
                          value={radarMinLiq}
                          onChange={(e) => {setRadarMinLiq(Number(e.target.value));setRadarResult(null);}}
                        >
                          <option value={1000}>≥ 1,000 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                          <option value={2500}>≥ 2,500 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                          <option value={5000}>≥ 5,000 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                          <option value={10000}>≥ 10,000 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                          <option value={25000}>≥ 25,000 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                          <option value={50000}>≥ 50,000 {radarMode === "reserve_usdc" ? "USDC" : "USD reportados"}</option>
                        </select>
                      </div>

                      <div>
                        <div className="muted" style={{ fontSize: 11, marginBottom: 4 }}>Janela de Lançamento</div>
                        <select
                          style={{ width: 145 }}
                          value={radarMaxAgeHours}
                          onChange={(e) => {setRadarMaxAgeHours(Number(e.target.value));setRadarResult(null);}}
                        >
                          <option value={6}>Últimas 6 horas</option>
                          <option value={24}>Últimas 24 horas</option>
                          <option value={48}>Últimas 48 horas</option>
                          <option value={72}>Últimas 72 horas</option>
                          <option value={168}>Últimos 7 dias</option>
                        </select>
                      </div>


                    </div>
                  </div>

                  {radarAutoPilot?.enabled && (
                    <div
                      style={{
                        padding: "9px 12px",
                        borderRadius: 8,
                        background: "rgba(16,185,129,0.08)",
                        border: "1px solid rgba(16,185,129,0.35)",
                        fontSize: 12,
                        display: "flex",
                        justifyContent: "space-between",
                        alignItems: "center",
                        flexWrap: "wrap",
                        gap: 8,
                      }}
                    >
                      <span>
                        <strong style={{ color: "#34d399" }}>Monitoramento ativo:</strong> Atualiza somente dados de mercado a cada 5 minutos. Não inicia auditorias.
                      </span>
                      {radarAutoPilot.last_target && (
                        <span className="mono muted">Último alvo: {radarAutoPilot.last_target}</span>
                      )}
                    </div>
                  )}

                  {radarError && (
                    <div className="delete-mission-error" role="alert">
                      {radarError}
                    </div>
                  )}
                </div>
              </div>

              <div className="muted" style={{marginBottom:12}}>
                Modo de reservas: Uniswap V2 com USDC nativo em Ethereum, Base, Arbitrum, Optimism e Polygon.
                Pools V3/V4, outras fábricas, outros pares e consultas inconclusivas ficam excluídos.
                USDC é contado em unidades: não há preço fixo em dólar. Reserva não garante venda nem segurança.
              </div>
              {verificationLabel && <div ref={verificationPanelRef} className="panel" style={{marginBottom:16}}>
                <div className="panel-head">Verificação de segurança local</div>
                <div className="panel-body" style={{display:"grid",gap:10}}>
                  <div>Referência de mercado: {verificationLabel}. Informe uma cópia local autorizada; o endereço do radar não será enviado como alvo de auditoria.</div>
                  <label>Caminho do projeto ou arquivo Solidity no servidor
                    <input aria-label="Caminho local autorizado" value={verificationPath} onChange={e=>setVerificationPath(e.target.value)} placeholder="/caminho/do/projeto ou /caminho/Contrato.sol" />
                  </label>
                  <label><input type="checkbox" checked={verificationAuthorized} onChange={e=>setVerificationAuthorized(e.target.checked)} /> Tenho autorização para analisar esta cópia local.</label>
                  <div style={{display:"flex",gap:8}}>
                    <button className="btn btn-primary" disabled={!verificationAuthorized || !verificationPath.startsWith("/") || verificationBusy} onClick={startLocalVerification}>{verificationBusy ? "Abrindo…" : "Iniciar verificação local"}</button>
                    <button className="btn" disabled={verificationBusy} onClick={()=>setVerificationLabel("")}>Cancelar</button>
                  </div>
                  {verificationError && <div role="alert">{verificationError}</div>}
                </div>
              </div>}
              {/* CANDIDATE FEED */}
              <div className="panel" style={{ marginBottom: 0 }}>
                <div className="panel-head" style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                  <span>
                    Pools que passaram pelo filtro ({radarResult?.candidates?.length || 0})
                  </span>
                  {radarResult && (
                    <span className="mono muted" style={{ fontSize: 11 }}>
                      Consulta de mercado concluída em {(radarResult.duration_ms / 1000).toFixed(1)}s
                    </span>
                  )}
                </div>
                <div className="panel-body" style={{ padding: 12 }}>
                  {radarResult && <div className="muted" style={{marginBottom:12}}>
                    Critério aplicado: {radarResult.filter?.liquidity_mode === "reserve_usdc" ? `reserva ≥ ${radarResult.filter.min_reserve_usdc} USDC` : "valor reportado pelo mercado"}.
                    {` ${radarResult.reports_found ?? 0} relatos recebidos; ${radarResult.inspected ?? 0} examinados; ${radarResult.qualified ?? 0} passaram; ${radarResult.not_inspected ?? 0} não examinados por limite.`}
                    {Object.entries(radarResult.excluded || {}).map(([reason,count]) => <div key={reason}>{({unsupported:"Formato, fábrica ou par sem suporte",indeterminate:"Consulta inconclusiva",inconsistent:"Reservas inconsistentes",empty:"Reservas zeradas",below_minimum:"Reserva abaixo do mínimo"} as Record<string,string>)[reason] || reason}: {count}</div>)}
                  </div>}
                  {radarLoading && !radarResult ? (
                    <div className="muted" style={{ padding: 28, textAlign: "center" }}>
                      Consultando fontes de mercado e conferindo reservas nas redes selecionadas...
                    </div>
                  ) : !radarResult || radarResult.candidates.length === 0 ? (
                    <div className="muted" style={{ padding: 28, textAlign: "center" }}>
                      Nenhum pool passou pelo filtro nesta consulta. Isso não significa ausência de liquidez nas redes: confira os motivos de exclusão e os limites de suporte acima.
                    </div>
                  ) : (
                    <div style={{ display: "grid", gap: 10 }}>
                      {radarResult.candidates.map((c) => {
                        const sevClass =
                          c.risk_level === "critical"
                            ? "sev-critical"
                            : c.risk_level === "high"
                            ? "sev-high"
                            : c.risk_level === "medium"
                            ? "sev-medium"
                            : "pill-zinc";
                        const ageLabel =
                          c.age_minutes < 60
                            ? `${c.age_minutes}m atrás`
                            : `${(c.age_minutes / 60).toFixed(1)}h atrás`;
                        return (
                          <div
                            key={c.id}
                            style={{
                              padding: "13px 15px",
                              borderRadius: 9,
                              background: "#121217",
                              border: `1px solid ${
                                c.risk_level === "critical"
                                  ? "rgba(239,68,68,0.45)"
                                  : c.risk_level === "high"
                                  ? "rgba(249,115,22,0.4)"
                                  : "#23232a"
                              }`,
                              display: "flex",
                              flexDirection: "column",
                              gap: 9,
                            }}
                          >
                            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: 12, flexWrap: "wrap" }}>
                              <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
                                <div style={{ display: "flex", alignItems: "center", gap: 7, flexWrap: "wrap" }}>
                                  <span className={`pill ${sevClass}`}>
                                    USD não verificado
                                  </span>
                                  <span className="pill pill-cyan">{c.chain.toUpperCase()}</span>
                                  <strong style={{ fontSize: 14.5, color: "#f4f4f5" }}>{c.name}</strong>
                                  <span className="pill pill-green" style={{ fontSize: 11.5 }}>
                                    Liquidez reportada: ${c.liquidity_usd.toLocaleString()} USD
                                  </span>
                                  {c.volume_24h_usd > 0 && (
                                    <span className="pill pill-zinc">
                                      Vol 24h: ${c.volume_24h_usd.toLocaleString()}
                                    </span>
                                  )}
                                  <span className="pill pill-zinc">{ageLabel}</span>
                                  <span className="pill pill-zinc">Fonte: {c.source}</span>

                                </div>

                                <div className="mono muted" style={{ fontSize: 11.5, display: "flex", gap: 14, flexWrap: "wrap", marginTop: 2 }}>
                                  <span>
                                    Contrato:{" "}
                                    <a href={c.explorer_url} target="_blank" rel="noreferrer" style={{ color: "#38bdf8", textDecoration: "underline" }}>
                                      {c.contract_address}
                                    </a>
                                  </span>
                                  {c.pool_address && (
                                    <span>
                                      Pool ({c.dex_id || "DEX"}):{" "}
                                      <a href={c.dex_url || c.explorer_url} target="_blank" rel="noreferrer" style={{ color: "#a1a1aa", textDecoration: "underline" }}>
                                        {c.pool_address}
                                      </a>
                                    </span>
                                  )}
                                </div>
                              </div>


                            </div>

                            <div>
                              <button className="btn" onClick={() => {setVerificationLabel(`${c.name} (${c.chain})`);setVerificationPath("");setVerificationAuthorized(false);setVerificationError("");}}>Abrir verificação de segurança</button>
                            </div>
                            {c.reserve_evidence && <div className="muted">
                              <strong>Reserva observada: {c.reserve_evidence.reserve_usdc} USDC</strong>
                              {` • bloco ${c.reserve_evidence.block} • ${c.reserve_evidence.observed_at}`}<br />{c.reserve_evidence.reason}
                            </div>}
                            {!c.reserve_evidence && <div className="muted">
                              Saldos: {c.observation_status === "observed" ? "observados" : "indeterminados"}
                              {c.observed_block && ` • bloco ${c.observed_block}`}. {c.observation_reason}
                              {(c.quote_balances || []).map((q) => (
                                <div key={q.token} className="mono">{q.token}: {q.status === "observed" ? `${q.raw_balance} unidades brutas (${q.decimals} decimais configurados)` : "indeterminado"}</div>
                              ))}
                            </div>
                            }
                            {/* Legacy metadata, absent from market-only responses. */}
                            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
                              {(c.risk_signals || []).map((sig, i) => (
                                <span
                                  key={i}
                                  style={{
                                    fontSize: 11,
                                    padding: "3px 8px",
                                    borderRadius: 5,
                                    background: "#1a1a22",
                                    border: "1px solid #2b2b36",
                                    color: "#e4e4e7",
                                  }}
                                >
                                  ⚠️ {sig}
                                </span>
                              ))}
                              {(c.danger_selectors || []).slice(0, 6).map((sel, i) => (
                                <span
                                  key={`sel-${i}`}
                                  className="mono"
                                  style={{
                                    fontSize: 10.5,
                                    padding: "3px 7px",
                                    borderRadius: 5,
                                    background: "rgba(244,63,94,0.1)",
                                    border: "1px solid rgba(244,63,94,0.3)",
                                    color: "#fda4af",
                                  }}
                                >
                                  fn: {sel}
                                </span>
                              ))}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>
        )}

        {/* VIEW 2: EXPLORATION GRAPH (REACT FLOW) */}
        {section === "exploration_graph" && (
          <div className="page-body-flush">
            <div className="graph-view-grid">
              <InteractiveGraph
                title="EXPLORATION GRAPH (GOAL → INTENTS → FACTS / HINTS → FINDINGS)"
                nodes={explorationGraph.nodes}
                edges={explorationGraph.edges}
                selectedId={selectedNode?.id}
                onSelectNode={setSelectedNode}
              />
              <aside className="graph-inspector">
                <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 12 }}>Node Inspector</div>
                {!selectedNode ? (
                  <div className="muted">Clique em qualquer bloco no grafo para inspecionar detalhes, evidências e âncora.</div>
                ) : (
                  <div style={{ display: "flex", flexDirection: "column", gap: 10, fontSize: 12.5 }}>
                    <span className={`pill sev-${selectedNode.severity || "info"}`} style={{ alignSelf: "flex-start" }}>{selectedNode.group}</span>
                    <strong>{selectedNode.label}</strong>
                    {Object.entries(selectedNode.details || {}).map(([k, v]) => (
                      <div key={k} style={{ borderTop: "1px solid var(--border)", paddingTop: 6 }}>
                        <div className="muted" style={{ fontSize: 10, textTransform: "uppercase" }}>{k}</div>
                        <div style={{ wordBreak: "break-word", whiteSpace: "pre-wrap" }}>{typeof v === "object" ? JSON.stringify(v) : String(v)}</div>
                      </div>
                    ))}
                  </div>
                )}
              </aside>
            </div>
          </div>
        )}

        {/* VIEW 3: ASSET GRAPH (REACT FLOW) */}
        {section === "asset_graph" && (
          <div className="page-body-flush">
            <div className="graph-view-grid">
              <div style={{ display: "flex", flexDirection: "column", height: "100%" }}>
                <div style={{ padding: "8px 16px", borderBottom: "1px solid var(--border)", background: "#0c0c0f", display: "flex", justifyContent: "space-between", alignItems: "center", gap: 8 }}>
                  <div style={{ display: "flex", gap: 6 }}>
                    {["all", "contract", "oracle", "token", "role"].map((t) => (
                      <button key={t} type="button" className={assetFilter === t ? "btn-primary" : "btn-ghost"} onClick={() => setAssetFilter(t)}>
                        {t}
                      </button>
                    ))}
                  </div>
                  <div className="mono muted">
                    Coverage: <strong style={{ color: "#34d399" }}>{coveredAssetIDs.size}</strong> / {snapshot?.asset_nodes.length || 0}
                  </div>
                </div>
                <InteractiveGraph
                  title="PROTOCOL ASSET GRAPH"
                  nodes={assetGraph.nodes}
                  edges={assetGraph.edges}
                  selectedId={selectedNode?.id}
                  onSelectNode={setSelectedNode}
                />
              </div>
              <aside className="graph-inspector">
                <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 12 }}>Asset Inspector</div>
                {!selectedNode ? (
                  <div className="muted">Clique em qualquer contrato, proxy, oráculo ou fluxo de valor para inspecionar.</div>
                ) : (
                  <div style={{ display: "flex", flexDirection: "column", gap: 10, fontSize: 12.5 }}>
                    <span className="pill pill-cyan" style={{ alignSelf: "flex-start" }}>{selectedNode.group}</span>
                    <strong>{selectedNode.label}</strong>
                    {Object.entries(selectedNode.details || {}).map(([k, v]) => (
                      <div key={k} style={{ borderTop: "1px solid var(--border)", paddingTop: 6 }}>
                        <div className="muted" style={{ fontSize: 10, textTransform: "uppercase" }}>{k}</div>
                        <div className="mono" style={{ wordBreak: "break-word" }}>{typeof v === "object" ? JSON.stringify(v) : String(v)}</div>
                      </div>
                    ))}
                  </div>
                )}
              </aside>
            </div>
          </div>
        )}

        {/* VIEW 4: FINDINGS */}
        {section === "findings" && (
          <div className="page-body-flush">
            <div className="findings-split">
              <div className="findings-list">
                <div className="muted" style={{ marginBottom: 10, textTransform: "uppercase", fontSize: 10.5 }}>
                  Candidatos e achados ({findings.length})
                </div>
                {findings.length === 0 ? (
                  <div className="muted">Nenhum achado confirmado ainda nesta missão.</div>
                ) : (
                  findings.map((f) => (
                    <div
                      key={f.id}
                      className={`finding-row ${activeFinding?.id === f.id ? "active" : ""}`}
                      onClick={() => setSelectedFindingId(f.id)}
                    >
                      <div style={{ display: "flex", justifyContent: "space-between", gap: 6, marginBottom: 5 }}>
                        <span className={`pill sev-${f.severity}`}>{f.severity}</span>
                        <span className="pill pill-zinc">{f.category}</span>
                      </div>
                      <div style={{ fontWeight: 600, fontSize: 13, marginBottom: 4 }}>{f.title}</div>
                      <div className="muted mono" style={{ fontSize: 11 }}>
                        {f.worker} • {Math.round(f.confidence * 100)}%
                      </div>
                    </div>
                  ))
                )}
              </div>

              <div className="findings-detail">
                {!activeFinding ? (
                  <div className="muted">Selecione um achado para ver provas, impacto econômico e remediação.</div>
                ) : (
                  <div style={{ maxWidth: 820 }}>
                    <div style={{ display: "flex", gap: 8, marginBottom: 10 }}>
                      <span className={`pill sev-${activeFinding.severity}`}>{activeFinding.severity}</span>
                      <span className="pill pill-cyan">{activeFinding.category}</span>
                      <span className="pill pill-zinc">{activeFinding.worker}</span>
                    </div>
                    <h2 style={{ margin: "0 0 8px 0", fontSize: 20 }}>{activeFinding.title}</h2>
                    {typeof activeFinding.evidence?.file === "string" && (
                      <div className="mono muted" style={{ marginBottom: 16 }}>
                        {activeFinding.evidence.file}:{String(activeFinding.evidence.line || 0)} ({String(activeFinding.evidence.function || "-")})
                      </div>
                    )}
                    <div className="panel">
                      <div className="panel-head">Descrição Técnica</div>
                      <div className="panel-body"><p><strong>Confirmação:</strong> {activeFinding.evidence?.judge_approved === true && activeFinding.evidence?.proof_status === "VERIFIED-POC" ? "Prova revisada e aprovada" : activeFinding.status === "refuted_by_judge" ? "Refutado pelo revisor" : "Candidato — confirmação pendente"}</p><MarkdownMessage content={activeFinding.description} /></div>
                    </div>
                    {typeof activeFinding.evidence?.impact === "string" && (
                      <div className="panel">
                        <div className="panel-head" style={{ color: "#f87171" }}>Impacto Econômico / Lógico</div>
                        <div className="panel-body"><MarkdownMessage content={activeFinding.evidence.impact} /></div>
                      </div>
                    )}
                    {activeFinding.remediation && (
                      <div className="panel">
                        <div className="panel-head" style={{ color: "#34d399" }}>Remediação Recomendada</div>
                        <div className="panel-body"><MarkdownMessage content={activeFinding.remediation} /></div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {/* VIEW 5: SETTINGS */}
        {section === "settings" && (
          <div className="page-body">
            <div style={{ maxWidth: 740 }}>
              <div className="panel">
                <div className="panel-head">LLM Provider & Reasoning Engine</div>
                <div className="panel-body" style={{ display: "grid", gap: 12 }}>
                  <div>
                    <div className="muted" style={{ marginBottom: 4 }}>Provider</div>
                    <select value={llmProvider} onChange={(e) => { didChooseLLMProviderRef.current = true; setLlmProvider(e.target.value); setLlmModel(""); }}>
                      <option value="nvidia">NVIDIA NIM — modelo configurado no servidor</option>
                      <option value="ollama">Ollama Local (127.0.0.1:11434)</option>
                      <option value="lmstudio">LM Studio Local (127.0.0.1:1234)</option>
                      <option value="openai">OpenAI API</option>
                      <option value="anthropic">Anthropic API</option>
                      <option value="heuristic">Offline Determinístico</option>
                    </select>
                  </div>
                  <div>
                    <div className="muted" style={{ marginBottom: 4 }}>Model Override (opcional)</div>
                    <input value={llmModel} onChange={(e) => setLlmModel(e.target.value)} placeholder={llmProvider === cfg?.llm_provider ? cfg.llm_model : "Padrão do provedor"} />
                  </div>
                  <div>
                    <div className="muted" style={{ marginBottom: 4 }}>API Key Override ({cfg?.llm_configured && llmProvider === cfg.llm_provider ? "opcional — credencial configurada no servidor" : "credencial do provedor"})</div>
                    <input type="password" value={llmApiKey} onChange={(e) => setLlmApiKey(e.target.value)} placeholder="Deixe vazio para usar a chave do servidor" />
                  </div>
                  <div>
                    <div className="muted" style={{ marginBottom: 4 }}>ChainArtex API Auth Token (X-ChainArtex-Token, opcional)</div>
                    <input type="password" value={apiToken} onChange={(e) => setApiToken(e.target.value)} placeholder="Necessário apenas se CHAINARTEX_API_TOKEN estiver ativo no servidor" />
                  </div>
                  <div>
                    <div className="muted" style={{ marginBottom: 4 }}>Custom EVM RPC URL (opcional)</div>
                    <input value={customRpc} onChange={(e) => setCustomRpc(e.target.value)} placeholder="https://..." />
                  </div>
                  <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 13 }}>
                    <input type="checkbox" style={{ width: "auto" }} checked={requireApproval} onChange={(e) => setRequireApproval(e.target.checked)} />
                    Exigir aprovação humana antes de rodar Foundry
                  </label>
                </div>
              </div>
            </div>
          </div>
        )}
      </main>
    </div>
  );
}
