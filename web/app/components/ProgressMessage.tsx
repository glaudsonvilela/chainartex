import MarkdownMessage from "./MarkdownMessage";
export type ProgressExplanation = { stage:string; now:string; result:string; next:string; technical?: {method:string; evidence:string; limit:string} };
export default function ProgressMessage({progress,content,title,summary=false}:{progress:ProgressExplanation;content:string;title?:string;summary?:boolean}) {
 const technical = progress.technical;
 return <div className="progress-explanation">
  <span className="pill pill-cyan">{progress.stage}</span>
  <section aria-label="Explicação simples">
   <h4>Em palavras simples</h4>
   <p><strong>Agora:</strong> {progress.now}</p>
   <div><strong>Resultado:</strong> <MarkdownMessage content={progress.result}/></div>
   <p><strong>Próximo:</strong> {progress.next}</p>
  </section>
  <section className="technical-explanation" aria-label="Explicação técnica">
   <h4>Explicação técnica</h4>
   <p><strong>Método:</strong> {technical?.method || title || progress.stage}</p>
   <div><strong>Evidência disponível:</strong> <MarkdownMessage content={technical?.evidence || "Esta mensagem antiga não possui explicação técnica estruturada. Consulte o registro completo abaixo."}/></div>
   <p><strong>Limite e verificação:</strong> {technical?.limit || "A descrição da etapa não substitui a verificação das evidências."}</p>
  </section>
  {summary?<MarkdownMessage content={content}/>:<details><summary>Ver registro completo e evidências</summary>{title&&<p className="muted">{title}</p>}<MarkdownMessage content={content}/></details>}
 </div>;
}
