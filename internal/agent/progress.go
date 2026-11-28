package agent

import "strings"

type ProgressExplanation struct {
	Stage  string `json:"stage"`
	Now    string `json:"now"`
	Result string `json:"result"`
	Next   string `json:"next"`
}

func explainProgress(role, agent, kind, title, content string, meta map[string]any) ProgressExplanation {
	p := ProgressExplanation{Stage: "Investigação", Now: "Organizando as informações da missão.", Result: "Esta atualização registra uma etapa; não comprova uma falha por si só.", Next: "Comparar as evidências e escolher a próxima verificação."}
	action, _ := meta["action"].(string)
	switch action {
	case "read_code", "read_function", "get_contract_hierarchy", "search_symbol", "list_files":
		p.Now = "Lendo o código para entender as regras e os caminhos possíveis."
		p.Next = "Transformar o que foi lido em uma hipótese que possa ser testada."
	case "search_web", "read_web_page", "search_protocols", "search_github", "inspect_onchain_contract", "git_clone_repo", "resolve_external_dependency":
		p.Stage = "Exploração"
		p.Now = "Buscando fontes e dependências para identificar o alvo correto."
		p.Next = "Confirmar a origem das informações e registrar o que ainda falta."
	case "test_hypothesis_foundry", "test_on_anvil_fork", "run_stateful_fuzzer", "run_auto_invariant_campaign":
		p.Stage = "Experimento"
		p.Now = "Testando uma hipótese em um ambiente isolado."
		p.Result = "O resultado ainda será avaliado; executar um teste não confirma uma vulnerabilidade."
		p.Next = "Verificar se o teste executou e se o efeito observado corresponde à hipótese."
	case "spawn_worker_squad", "resume_worker_quests":
		p.Stage = "Cooperação"
		p.Now = "Distribuindo as tarefas da fila entre os agentes."
		p.Next = "Reunir os resultados e repassar pistas para os próximos responsáveis."
	case "run_judge_review", "verify_finding_poc":
		p.Stage = "Revisão"
		p.Now = "Verificando se a evidência sustenta o candidato a falha."
		p.Next = "Confirmar, refutar ou manter o resultado como inconclusivo."
	case "run_terminal":
		p.Now = "Executando uma operação técnica necessária à investigação."
		p.Next = "Conferir a saída e distinguir resultado útil de problema no ambiente."
	case "get_coverage_map":
		p.Now = "Conferindo quais partes foram examinadas e quais faltam testar."
		p.Next = "Priorizar uma região com pouca evidência."
	case "finish":
		p.Stage = "Consolidação"
		p.Now = "Conferindo resultados e pendências antes de concluir."
		p.Next = "Apresentar o que foi confirmado, descartado e ficou em aberto."
	case "confirm_finding":
		p.Stage = "Candidato"
		p.Now = "Registrando uma suspeita para validação."
		p.Next = "Vincular um teste relevante e obter revisão independente."
	}
	if kind == "text" && action != "" && strings.TrimSpace(content) != "" {
		p.Result = "Resumo do agente (sujeito à verificação): " + truncateText(content, 600)
	}
	if kind == "finding_card" {
		p.Stage = "Candidato a falha"
		p.Now = "Uma suspeita foi registrada com descrição e impacto alegado."
		p.Result = "O registro não concede pontos: a prova e a revisão precisam ser confirmadas."
		p.Next = "Verificar reprodução, condições necessárias e impacto real."
	}
	if kind == "progress" {
		p.Stage = "Cooperação"
		p.Now = title
		p.Result = content
		p.Next = "Consultar a tarefa e suas evidências no quadro da campanha."
	}
	if role == "tool" && kind == "tool_card" {
		p.Now = "Conferindo o resultado da etapa técnica."
		p.Result = "A saída foi registrada e está disponível nos detalhes."
		low := strings.ToLower(title + " " + content)
		switch {
		case strings.Contains(low, "compiled=false"):
			p.Stage = "Impedimento técnico"
			p.Result = "O teste não compilou; a hipótese ainda não foi testada."
			p.Next = "Corrigir o ambiente ou o teste e tentar novamente."
		case strings.Contains(low, "passed=false"):
			p.Stage = "Teste precisa de análise"
			p.Result = "O teste não passou. Isso pode ser erro no teste, proteção esperada ou um contraexemplo."
			p.Next = "Examinar a causa e reproduzir antes de classificar o resultado."
		case strings.Contains(low, "compiled=true") && strings.Contains(low, "passed=true"):
			p.Stage = "Teste executado"
			p.Result = "O teste compilou e passou; ainda é necessário revisar o que ele demonstra."
			p.Next = "Relacionar o teste à hipótese e solicitar revisão independente."
		case strings.Contains(low, "read_code") || strings.Contains(low, "read_function"):
			p.Result = "Um trecho de código foi consultado; leitura não equivale a teste de execução."
		case strings.Contains(low, "erro") || strings.Contains(low, "indisponível"):
			p.Stage = "Etapa requer atenção"
			p.Result = "A etapa registrou uma dificuldade; consulte o motivo nos detalhes."
			p.Next = "Resolver o impedimento ou explicitar a limitação."
		}
	}
	if kind == "plan" {
		p.Stage = "Planejamento"
		p.Now = "Organizando o trabalho a partir do seu pedido."
		p.Result = "A missão está começando ou sendo retomada; ainda não há conclusão nesta atualização."
		p.Next = "Buscar as primeiras evidências e consultar as tarefas pendentes."
	}
	if kind == "summary" {
		p.Stage = "Resumo"
		p.Now = "Consolidando o que a investigação conseguiu demonstrar."
		p.Result = "Veja abaixo os resultados e as limitações desta rodada."
		p.Next = "Consultar as evidências e decidir se alguma pendência precisa ser retomada."
	}
	// Only the executor's explicit metadata may announce an independent verdict.
	if state, _ := meta["review_state"].(string); state != "" {
		p.Stage = "Revisão independente"
		p.Now = "A revisão deste candidato terminou."
		switch state {
		case "validated":
			p.Result = "A prova vinculada foi aprovada pelo revisor."
			p.Next = "Examinar o impacto e testar a correção sugerida."
		case "refuted":
			p.Result = "O revisor refutou o candidato; ele não conta como falha comprovada."
			p.Next = "Preservar o motivo do descarte e investigar outra hipótese."
		default:
			p.Result = "A revisão não confirmou uma prova executável; o resultado continua limitado."
			p.Next = "Resolver a pendência antes de tratar a suspeita como comprovada."
		}
	}
	return p
}
