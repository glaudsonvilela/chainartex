"use client";
import { useEffect, useState } from "react";

type Quest = { id: string; parent_id: string; title: string; focus: string; role: string; status: string; attempts: number; result: string; updated_at: string };
type Campaign = { quests: Quest[]; queued: number; active: number; pending: number; deferred: number; candidates: number; validated: number; refuted: number; team_points: number; next: string };
const labels: Record<string,string> = {queued:"Na fila", investigating:"Em investigação",retryable:"Precisa retomar",evidence_ready:"Aguarda revisão",refuted:"Hipótese descartada",validated:"Validada",deferred:"Adiada com motivo",handed_off:"Pistas repassadas"};
const roles: Record<string,string> = {explorer:"Explorador",modeler:"Modelador",experimenter:"Experimentador"};
export default function CampaignBoard({apiBase,auditId,token,onResume}:{apiBase:string;auditId:string;token:string;onResume:(message:string)=>void}) {
 const [data,setData]=useState<Campaign|null>(null);
 const [error,setError]=useState("");
 useEffect(()=>{
  let active=true;const abort=new AbortController();let loading=false;
  const refresh=async()=>{if(loading)return;loading=true;try{
   const response=await fetch(`${apiBase}/api/audits/${encodeURIComponent(auditId)}/campaign`,{headers:token?{Authorization:`Bearer ${token}`}:{},signal:abort.signal});
   if(!response.ok)throw new Error("Não foi possível atualizar o quadro.");
   const value=await response.json();if(active){setData(value);setError("")}
  }catch(e){if(active)setError(e instanceof Error?e.message:"Quadro indisponível.")}finally{loading=false}};
  void refresh();const timer=setInterval(refresh,5000);return()=>{active=false;abort.abort();clearInterval(timer)};
 },[apiBase,auditId,token]);
 if(!data)return <div className="campaign-board muted" role="status">{error||"Carregando o quadro da campanha…"}</div>;
 return <section className="campaign-board" aria-label="Campanha cooperativa">
  <div className="campaign-heading"><strong>Campanha cooperativa</strong><span className="pill pill-green">{data.team_points} pontos da equipe</span></div>
  <p className="muted">O crédito vem de resultados revisados: 10 por prova aprovada, 3 por candidato refutado pelo revisor. Texto e quantidade de ações não dão pontos.</p>
  <div className="campaign-stats">
   {[["Na fila",data.queued],["Investigando",data.active],["Pendências",data.pending],["Candidatos",data.candidates],["Provas revisadas",data.validated],["Adiadas",data.deferred]].map(([label,value])=><div key={label}><strong>{value}</strong><span>{label}</span></div>)}
  </div>
  <p><strong>Próximo marco:</strong> {data.next}</p>
  {error&&<p role="status" className="muted">{error} Os números exibidos são da última atualização recebida.</p>}
  <details><summary>Tarefas e agentes ({data.quests.length})</summary>
   {data.quests.length===0?<p className="muted">Nenhuma tarefa delegada nesta missão. As ações individuais continuam no histórico abaixo.</p>:<div className="campaign-quests">{data.quests.map(q=><article key={q.id} className="campaign-quest">
    <div className="campaign-heading"><strong>{q.title}</strong><span className="pill pill-cyan">{labels[q.status]||q.status}</span></div>
    <p className="muted">{roles[q.role]||q.role} · Tentativa {q.attempts}{q.parent_id.startsWith("quest-")?" · Recebida de outro agente":""}</p>
    <p>{q.result||q.focus}</p>
    {(q.status==="retryable"||q.status==="deferred")&&<button type="button" className="btn-ghost" onClick={()=>onResume(`Retome a tarefa ${q.id}. Verifique o impedimento anterior, use retry_quest com um motivo concreto e execute resume_worker_quests. Não trate a suspeita como confirmada sem revisão.`)}>Pedir retomada</button>}
   </article>)}</div>}
  </details>
 </section>;
}
