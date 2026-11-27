"use client";

import { useEffect, useState } from "react";

type RequestStatus = {
  id: string;
  provider: string;
  model: string;
  stage: string;
  attempt: number;
  max_attempts: number;
  reason?: string;
  started_at: string;
  attempt_at: string;
  last_activity_at: string;
  retry_at?: string;
};

type Activity = { active: boolean; requests: RequestStatus[]; last_failure?: RequestStatus };

function elapsed(now: number, from: string) {
  const seconds = Math.max(0, Math.floor((now - Date.parse(from)) / 1000));
  return seconds < 60 ? `${seconds}s` : `${Math.floor(seconds / 60)}min ${seconds % 60}s`;
}

function reasonLabel(reason?: string) {
  if (reason === "idle_timeout") return "O modelo ficou sem enviar dados por tempo demais.";
  if (reason === "response_timeout") return "O modelo demorou para iniciar a resposta.";
  if (reason === "http_429") return "O provedor limitou temporariamente as chamadas.";
  if (reason?.startsWith("http_5")) return "O provedor está temporariamente indisponível.";
  if (reason === "http_401" || reason === "http_403") return "O provedor recusou a credencial ou o acesso.";
  if (reason === "incomplete_response") return "A conexão terminou antes da resposta ficar completa.";
  return "A chamada anterior não pôde ser concluída.";
}

export default function LLMActivity({ apiBase, auditId, status }: { apiBase: string; auditId: string; status: string }) {
  const [activity, setActivity] = useState<Activity | null>(null);
  const [connected, setConnected] = useState(true);
  const [now, setNow] = useState(Date.now());

  useEffect(() => {
    const controller = new AbortController();
    let poll: ReturnType<typeof setTimeout>;
    let stopped = false;
    setActivity(null);
    setConnected(true);
    async function refresh() {
      try {
        const res = await fetch(`${apiBase}/api/audits/${encodeURIComponent(auditId)}/activity`, { cache: "no-store", signal: AbortSignal.any([controller.signal, AbortSignal.timeout(7000)]) });
        if (!res.ok) throw new Error("activity unavailable");
        const data: Activity = await res.json();
        if (!stopped) {
          setActivity({ ...data, requests: Array.isArray(data.requests) ? data.requests : [] });
          setConnected(true);
        }
      } catch {
        if (!stopped) setConnected(false);
      } finally {
        if (!stopped) poll = setTimeout(refresh, 2000);
      }
    }
    void refresh();
    const clock = setInterval(() => setNow(Date.now()), 1000);
    return () => { stopped = true; controller.abort(); clearTimeout(poll); clearInterval(clock); };
  }, [apiBase, auditId, status]);

  const requests = activity?.requests || [];
  // Follow-up questions can call a model after the campaign has completed.
  if (status !== "running" && status !== "failed" && !requests.length) return null;
  const warning = !connected || status === "failed" || requests.some((r) => r.stage === "retrying");
  const color = warning ? "#fbbf24" : "#34d399";

  return (
    <section aria-label="Atividade do modelo" style={{ flexShrink: 0, margin: "10px 20px 0", padding: "10px 14px", border: `1px solid ${color}55`, borderRadius: 8, background: "#101817", fontSize: 12, maxHeight: 190, overflowY: "auto" }}>
      <div role="status" aria-live="polite" style={{ color, fontWeight: 600, marginBottom: requests.length ? 6 : 0 }}>
        {!connected ? "Não foi possível atualizar a atividade. Reconectando…" :
          !activity ? "Consultando atividade do modelo…" :
          requests.length ? `${requests.length === 1 ? "Chamada de IA em andamento" : `${requests.length} chamadas de IA em paralelo`}` :
          status === "failed" ? "Execução interrompida por falha. Os resultados salvos foram preservados." :
          activity.active ? "Executando etapas da missão · nenhuma chamada de IA pendente" : "A missão não está em execução neste servidor."}
      </div>
      {connected && requests.map((request) => (
        <div key={request.id} style={{ borderTop: "1px solid #ffffff12", paddingTop: 6, marginTop: 6 }}>
          <div style={{ display: "flex", flexWrap: "wrap", gap: "4px 12px", alignItems: "baseline" }}>
            <strong style={{ color: request.stage === "retrying" ? "#fbbf24" : "#34d399" }}>
              {request.stage === "retrying" ? "Nova tentativa" : request.stage === "receiving" ? "Recebendo resposta" : "Aguardando resposta"}
            </strong>
            <span className="mono" style={{ overflowWrap: "anywhere" }}>{request.model}</span>
            <span className="muted">Tentativa {request.attempt}/{request.max_attempts} · {elapsed(now, request.started_at)} desde o início</span>
          </div>
          <div className="muted" style={{ marginTop: 4 }}>
            {request.stage === "retrying" ? `${reasonLabel(request.reason)} Nova chamada em ${Math.max(0, Math.ceil((Date.parse(request.retry_at || "") - now) / 1000) || 0)}s.` :
              request.stage === "receiving" ? `Últimos dados recebidos há ${elapsed(now, request.last_activity_at)}. A resposta continua enquanto houver atividade.` :
              `Aguardando há ${elapsed(now, request.attempt_at)}. Limite de espera: 3 minutos.`}
          </div>
        </div>
      ))}
      {connected && status === "failed" && !requests.length && activity?.last_failure && (
        <div className="muted" style={{ marginTop: 4 }}>
          {activity.last_failure.model} · {reasonLabel(activity.last_failure.reason)} Tentativas realizadas: {activity.last_failure.attempt}/{activity.last_failure.max_attempts}.
        </div>
      )}
    </section>
  );
}
