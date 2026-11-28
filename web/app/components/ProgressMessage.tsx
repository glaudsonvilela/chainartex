import MarkdownMessage from "./MarkdownMessage";
export type ProgressExplanation = { stage:string; now:string; result:string; next:string };
export default function ProgressMessage({progress,content,title,summary=false}:{progress:ProgressExplanation;content:string;title?:string;summary?:boolean}) {
 return <div className="progress-explanation">
  <span className="pill pill-cyan">{progress.stage}</span>
  <p><strong>Agora:</strong> {progress.now}</p>
  <div><strong>Resultado:</strong> <MarkdownMessage content={progress.result}/></div>
  <p><strong>Próximo:</strong> {progress.next}</p>
  {summary?<MarkdownMessage content={content}/>:<details><summary>Ver registro completo e evidências</summary>{title&&<p className="muted">{title}</p>}<MarkdownMessage content={content}/></details>}
 </div>;
}
