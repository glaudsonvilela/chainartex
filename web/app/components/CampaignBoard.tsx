"use client";
import { useEffect, useState } from "react";

type Quest = { id: string; parent_id: string; title: string; focus: string; role: string; status: string; attempts: number; result: string; updated_at: string };
type QuestEvent = { sequence: number; quest_id: string; kind: string; previous_status: string; status: string; attempts: number; result: string; recorded_at: string };
type Hypothesis = { id: string; title: string; recorded_status: string; state: string; related_tasks: number; open_tasks: number; candidates: number; reviewed: number; discard_reports: number };
type HistoryMetrics = { events: number; created: number; legacy_baselines: number; claims: number; released: number; recovered: number; returned_incomplete: number; review_revocations: number };
type AttemptRecord = { quest_id: string; attempt: number; steps: number; duration_ms: number; terminal_reason: string; disposition: string; recorded_at: string };
type AttemptMetrics = { recorded: number; steps: number; duration_ms: number };
type AttemptCoverage = { claims: number; observed: number; active: number; unobserved: number; inconsistent_tasks: number; records_outside_counter: number };
type Campaign = { attempt_coverage?: AttemptCoverage; attempt_records?: AttemptRecord[]; attempt_metrics?: AttemptMetrics; history_metrics?: HistoryMetrics; hypotheses?: Hypothesis[]; quests: Quest[]; events?: QuestEvent[]; queued: number; active: number; pending: number; deferred: number; candidates: number; validated: number; refuted: number; team_points: number; next: string };
const labels: Record<string,string> = {queued:"Na fila", investigating:"Em investigação",retryable:"Precisa retomar",evidence_ready:"Candidato — aguarda revisão",refuted:"Hipótese descartada",validated:"Validação independente registrada",deferred:"Adiada com motivo",handed_off:"Pistas repassadas"};
const hypothesisLabels: Record<string,string> = {open:"Em aberto",awaiting_review:"Aguarda revisão",limitations_recorded:"Limitações registradas",review_recorded:"Revisão registrada",discard_reported:"Descarte relatado"};
const roles: Record<string,string> = {explorer:"Explorador",modeler:"Modelador",experimenter:"Experimentador"};
export default function CampaignBoard({apiBase,auditId,token,onResume}:{apiBase:string;auditId:string;token:string;onResume:(message:string)=>void}) {
 const [data,setData]=useState<Campaign|null>(null);
 const [error,setError]=useState("");
 const [loadedAudit,setLoadedAudit]=useState("");
 useEffect(()=>{
  let active=true;const abort=new AbortController();let loading=false;
  const refresh=async()=>{if(loading)return;loading=true;try{
   const response=await fetch(`${apiBase}/api/audits/${encodeURIComponent(auditId)}/campaign`,{headers:token?{Authorization:`Bearer ${token}`}:{},signal:abort.signal});
   if(!response.ok)throw new Error("Não foi possível atualizar o quadro.");
   const value=await response.json();if(active){setData(value);setLoadedAudit(auditId);setError("")}
  }catch(e){if(active)setError(e instanceof Error?e.message:"Quadro indisponível.")}finally{loading=false}};
  void refresh();const timer=setInterval(refresh,5000);return()=>{active=false;abort.abort();clearInterval(timer)};
 },[apiBase,auditId,token]);
 if(!data||loadedAudit!==auditId)return <div className="campaign-board muted" role="status">{error||"Carregando o quadro da campanha…"}</div>;
 return <section className="campaign-board" aria-label="Campanha cooperativa">
  <div className="campaign-heading"><strong>Campanha cooperativa</strong><span className="pill pill-green">{data.team_points} pontos da equipe</span></div>
  <p className="muted">O crédito vem de resultados revisados: 10 por prova aprovada, 3 por candidato refutado pelo revisor. Texto e quantidade de ações não dão pontos.</p>
  <div className="campaign-stats">
   {[["Na fila",data.queued],["Investigando",data.active],["Pendências",data.pending],["Candidatos",data.candidates],["Provas revisadas",data.validated],["Adiadas",data.deferred]].map(([label,value])=><div key={label}><strong>{value}</strong><span>{label}</span></div>)}
  </div>
  <p><strong>Próximo marco:</strong> {data.next}</p>
  {error&&<p role="status" className="muted">{error} Os números exibidos são da última atualização recebida.</p>}
  <details><summary>Hipóteses ({data.hypotheses?.length??0})</summary>
   <p className="muted">Visão derivada dos registros e tarefas relacionados. Não certifica a conclusão de uma hipótese.</p>
   {!data.hypotheses?.length?<p className="muted">Nenhuma hipótese registrada.</p>:<div className="campaign-quests">{data.hypotheses.map(h=><article key={h.id} className="campaign-quest">
    <div className="campaign-heading"><strong>{h.title||h.id}</strong><span className="pill pill-cyan">{hypothesisLabels[h.state]||h.state}</span></div>
    <p className="muted">Estado original: {h.recorded_status||"Não registrado"}</p>
    <p>{h.open_tasks} de {h.related_tasks} tarefas em aberto · {h.candidates} candidatos · {h.reviewed} revisões registradas · {h.discard_reports} relatos de descarte</p>
   </article>)}</div>}
  </details>
  {data.history_metrics&&<details><summary>Indicadores operacionais registrados</summary>
   <p className="muted">Contagens de toda a história observada, não apenas dos últimos 100 eventos. Não medem inteligência nem eficácia das análises.</p>
   <div className="campaign-stats">{[["Tarefas criadas",data.history_metrics.created],["Aquisições",data.history_metrics.claims],["Liberações",data.history_metrics.released],["Recuperações",data.history_metrics.recovered],["Retornos inconclusivos",data.history_metrics.returned_incomplete],["Revisões revogadas",data.history_metrics.review_revocations]].map(([label,value])=><div key={label}><strong>{value}</strong><span>{label}</span></div>)}</div>
   {data.history_metrics.legacy_baselines>0&&<p className="muted">{data.history_metrics.legacy_baselines} tarefas preexistentes têm apenas um estado inicial registrado. Eventos anteriores à migração não foram reconstruídos.</p>}
  </details>}
  {data.attempt_metrics&&<details><summary>Telemetria por tentativa</summary>
   <p className="muted">Somente tentativas com retorno de execução registrado. Tempo acumulado dos workers (pode incluir sobreposição); não é duração da missão, custo de tokens ou medida de qualidade.</p>
   <div className="campaign-stats">{[["Tentativas observadas",data.attempt_metrics.recorded],["Passos registrados",data.attempt_metrics.steps],["Segundos acumulados",(data.attempt_metrics.duration_ms/1000).toFixed(1)]].map(([label,value])=><div key={label}><strong>{value}</strong><span>{label}</span></div>)}</div>
   {data.attempt_coverage&&<div>
    <p><strong>Cobertura dos registros:</strong> {data.attempt_coverage.observed} de {data.attempt_coverage.claims} aquisições registradas com observação de retorno; {data.attempt_coverage.active} em andamento; {data.attempt_coverage.unobserved} sem observação disponível.</p>
    <p className="muted">Uma ausência pode refletir interrupção, execução anterior à instrumentação ou falha antes do retorno. Não representa consumo zero.</p>
    {(data.attempt_coverage.inconsistent_tasks>0||data.attempt_coverage.records_outside_counter>0)&&<p role="alert">Divergência nos registros: {data.attempt_coverage.inconsistent_tasks} tarefas inconsistentes; {data.attempt_coverage.records_outside_counter} observações fora dos contadores. Verifique a integridade do armazenamento antes de interpretar os totais.</p>}
   </div>}
   {!data.attempt_records?.length?<p className="muted">Nenhuma tentativa com telemetria disponível.</p>:<div className="campaign-quests">{data.attempt_records.map(a=><article key={a.quest_id+":"+a.attempt} className="campaign-quest">
    <strong>{data.quests.find(q=>q.id===a.quest_id)?.title||a.quest_id}</strong>
    <p>Tentativa {a.attempt} · {labels[a.disposition]||a.disposition} · {a.steps} passos · {(a.duration_ms/1000).toFixed(1)} s</p>
    <p className="muted">Motivo: {a.terminal_reason} · <time dateTime={a.recorded_at}>{new Date(a.recorded_at).toLocaleString("pt-BR")}</time></p>
   </article>)}</div>}
   <p className="muted">Até 100 registros recentes; execuções anteriores à instrumentação ou interrompidas sem retorno podem não possuir telemetria.</p>
  </details>}
  <details><summary>Histórico de mudanças ({data.events?.length??0} recentes)</summary>
   <p className="muted">Até 100 registros da campanha, em ordem decrescente. Um registro anterior à atualização pode conter apenas o estado inicial observado.</p>
   {!data.events?.length?<p className="muted">Nenhuma mudança registrada.</p>:<div className="campaign-quests">{data.events.map(event=><article key={event.sequence} className="campaign-quest">
    <strong>{data.quests.find(q=>q.id===event.quest_id)?.title||event.quest_id}</strong>
    <p>{event.kind==="baseline"?"Estado existente na migração":event.kind==="created"?"Tarefa criada":labels[event.previous_status]||event.previous_status} → {labels[event.status]||event.status}</p>
    <p className="muted">Tentativa {event.attempts} · <time dateTime={event.recorded_at}>{new Date(event.recorded_at).toLocaleString("pt-BR")}</time></p>
    {event.result&&<p>{event.result}</p>}
   </article>)}</div>}
  </details>
  <details><summary>Tarefas e agentes ({data.quests.length})</summary>
   {data.quests.length===0?<p className="muted">Nenhuma tarefa delegada nesta missão. As ações individuais continuam no histórico abaixo.</p>:<div className="campaign-quests">{data.quests.map(q=><article key={q.id} className="campaign-quest">
    <div className="campaign-heading"><strong>{q.title}</strong><span className="pill pill-cyan">{labels[q.status]||q.status}</span></div>
    <p className="muted">{roles[q.role]||q.role} · Tentativa {q.attempts}{q.parent_id.startsWith("quest-")?" · Recebida de outro agente":""}</p>
    <p><strong>Resultado registrado:</strong> {q.result||"Ainda não há resultado."}</p>
    <p className="muted"><strong>Objetivo:</strong> {q.focus||"Não registrado."}</p>
    <p className="muted"><strong>Última mudança registrada:</strong> <time dateTime={q.updated_at}>{q.updated_at?new Date(q.updated_at).toLocaleString("pt-BR"):"Não registrada"}</time></p>
    {q.status==="evidence_ready"&&<p className="muted">O registro de um candidato não equivale a uma confirmação independente.</p>}
    {(q.status==="retryable"||q.status==="deferred")&&<button type="button" className="btn-ghost" onClick={()=>onResume(`Retome a tarefa ${q.id}. Verifique o impedimento anterior, use retry_quest com um motivo concreto e execute resume_worker_quests. Não trate a suspeita como confirmada sem revisão.`)}>Pedir retomada</button>}
   </article>)}</div>}
  </details>
 </section>;
}
