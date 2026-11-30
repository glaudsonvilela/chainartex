package llm

import (
	"encoding/json"
	"fmt"
	"math"
)

// ToolSpec defines a provider-native function-calling tool schema.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall represents a structured native tool invocation returned by OpenAI/NVIDIA/Anthropic APIs.
type ToolCall struct {
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	RawArgs   string         `json:"raw_args,omitempty"`
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// AutonomousToolSpecs exposes all ChainArtex tools as native function-calling definitions
// so compatible providers return structured tool_calls instead of fragile prose JSON.
func AutonomousToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: "list_files", Description: "Lista arquivos do workspace/repositório paginados.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório"), "offset": intProp("Offset de paginação")})},
		{Name: "read_code", Description: "Lê linhas de arquivo local de código, documentação ou deployment.", Parameters: objSchema(map[string]any{"file": strProp("Caminho relativo do arquivo"), "start_line": intProp("Linha inicial"), "end_line": intProp("Linha final")}, "file")},
		{Name: "read_function", Description: "Lê uma função Solidity (resolve herança automaticamente).", Parameters: objSchema(map[string]any{"file": strProp("Caminho relativo do arquivo"), "function": strProp("Nome da função, receive, fallback, constructor ou modifier")}, "file", "function")},
		{Name: "search_symbol", Description: "Busca ocorrências de símbolo nos arquivos Solidity.", Parameters: objSchema(map[string]any{"symbol": strProp("Termo exato a procurar")}, "symbol")},
		{Name: "get_contract_hierarchy", Description: "Mapeia pais, ancestrais, filhos, irmãos e funções de resgate/emergência.", Parameters: objSchema(map[string]any{"target": strProp("Contrato ou arquivo"), "function": strProp("Função opcional"), "subdir": strProp("Subdiretório")})},
		{Name: "analyze_state_coupling", Description: "Extrai matriz de variáveis de estado compartilhadas entre Writers e Readers.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "analyze_callbacks_and_calls", Description: "Mapeia callbacks, delegatecall e views de read-only reentrancy.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "get_coverage_map", Description: "Retorna cobertura multidimensional (estática, execução, estado, propriedades).", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "resolve_external_dependency", Description: "Resolve interfaces externas e lista repositórios irmãos na organização GitHub.", Parameters: objSchema(map[string]any{"symbol": strProp("Interface ou contrato externo"), "subdir": strProp("Subdiretório")}, "symbol")},
		{Name: "spawn_worker_squad", Description: "Lança de 1 a 5 workers paralelos ancorados para hipóteses específicas.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório"), "intents": map[string]any{"type": "array", "description": "Lista de intents {title, file, focus, category}", "items": objSchema(map[string]any{"title": strProp("Título"), "file": strProp("Arquivo relativo"), "focus": strProp("Objetivo"), "category": strProp("Categoria")}, "title", "file", "focus")}}, "intents")},
		{Name: "inspect_onchain_contract", Description: "Inspeciona bytecode, proxy EIP-1967/ZeppelinOS e código verificado (Sourcify/Blockscout/Routescan/Etherscan).", Parameters: objSchema(map[string]any{"address": strProp("Endereço 0x..."), "chain_or_rpc": strProp("ethereum|arbitrum|base|optimism|polygon|bsc|https://...")}, "address")},
		{Name: "call_view_function", Description: "Executa cast call read-only on-chain.", Parameters: objSchema(map[string]any{"address": strProp("Endereço 0x..."), "signature": strProp("Assinatura ex: totalAssets()(uint256)"), "args": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "chain_or_rpc": strProp("Rede ou URL RPC")}, "address", "signature")},
		{Name: "query_onchain_storage", Description: "Lê storage slot on-chain via eth_getStorageAt.", Parameters: objSchema(map[string]any{"address": strProp("Endereço"), "slot": strProp("Slot hex"), "chain_or_rpc": strProp("Rede ou RPC")}, "address", "slot")},
		{Name: "decompile_heimdall", Description: "Descompila bytecode EVM via heimdall-rs.", Parameters: objSchema(map[string]any{"address": strProp("Endereço"), "chain_or_rpc": strProp("Rede ou RPC")}, "address")},
		{Name: "investigate_tx", Description: "Executa análise forense de transação e trace cast run.", Parameters: objSchema(map[string]any{"tx_hash": strProp("Hash 0x..."), "chain_or_rpc": strProp("Rede ou RPC")}, "tx_hash")},
		{Name: "search_web", Description: "Pesquisa pública na web.", Parameters: objSchema(map[string]any{"query": strProp("Consulta")}, "query")},
		{Name: "read_web_page", Description: "Lê URL HTTPS pública e extrai links e endereços candidatos.", Parameters: objSchema(map[string]any{"url": strProp("URL HTTPS")}, "url")},
		{Name: "search_protocols", Description: "Consulta catálogo DeFiLlama e registro local.", Parameters: objSchema(map[string]any{"query": strProp("Nome do protocolo")}, "query")},
		{Name: "list_github_org_repos", Description: "Lista repositórios públicos de uma org GitHub.", Parameters: objSchema(map[string]any{"org": strProp("Organização GitHub")}, "org")},
		{Name: "search_github", Description: "Busca repositórios no GitHub.", Parameters: objSchema(map[string]any{"query": strProp("Consulta")}, "query")},
		{Name: "git_clone_repo", Description: "Clona repositório público GitHub no workspace.", Parameters: objSchema(map[string]any{"repo_url": strProp("URL https://github.com/..."), "subdir": strProp("Nome da pasta destino")}, "repo_url", "subdir")},
		{Name: "register_protocol_asset", Description: "Persiste contrato, proxy, rede, fonte e repositório no Registro de Protocolos.", Parameters: objSchema(map[string]any{"protocol_name": strProp("Nome oficial"), "chain": strProp("Rede"), "chain_id": intProp("Chain ID"), "address": strProp("Endereço 0x..."), "role": strProp("Papel"), "proxy_type": strProp("EIP-1967|UUPS|Transparent|None"), "implementation": strProp("Implementação"), "repo_url": strProp("Repositório"), "provenance_url": strProp("URL fonte"), "verified": boolProp("Confirmado?")}, "protocol_name", "address")},
		{Name: "lookup_protocol_registry", Description: "Consulta contratos/proxies já registrados no banco persistente.", Parameters: objSchema(map[string]any{"query": strProp("Protocolo, endereço ou repo")}, "query")},
		{Name: "record_evidence", Description: "Indexa evidência estruturada por contrato, hipótese, bloco e versão.", Parameters: objSchema(map[string]any{"contract_name": strProp("Contrato"), "contract_address": strProp("Endereço"), "hypothesis_id": strProp("ID hipótese"), "block_number": intProp("Bloco"), "version_tag": strProp("Versão"), "kind": strProp("onchain|code_digest|poc|research|invariant"), "title": strProp("Título"), "summary": strProp("Resumo factual")}, "title", "summary")},
		{Name: "query_evidence", Description: "Recupera evidências indexadas por contrato, hipótese, bloco ou versão.", Parameters: objSchema(map[string]any{"contract": strProp("Contrato ou endereço"), "hypothesis_id": strProp("ID hipótese"), "version_tag": strProp("Versão"), "block_number": intProp("Bloco")})},
		{Name: "test_hypothesis_foundry", Description: "Compila e executa teste Solidity unitário no sandbox Foundry isolado.", Parameters: objSchema(map[string]any{"hypothesis_id": strProp("ID hipótese"), "subdir": strProp("Subdiretório"), "test_name": strProp("Nome do teste"), "solidity_code": strProp("Código Solidity .t.sol")}, "test_name", "solidity_code")},
		{Name: "run_stateful_fuzzer", Description: "Executa fuzzing stateful/invariante no Foundry.", Parameters: objSchema(map[string]any{"hypothesis_id": strProp("ID hipótese"), "subdir": strProp("Subdiretório"), "test_name": strProp("Nome do teste"), "fuzz_runs": intProp("Quantidade de runs"), "solidity_code": strProp("Código Solidity")}, "test_name", "solidity_code")},
		{Name: "test_on_anvil_fork", Description: "Executa PoC isolado em fork Anvil.", Parameters: objSchema(map[string]any{"hypothesis_id": strProp("ID hipótese"), "subdir": strProp("Subdiretório"), "test_name": strProp("Nome do teste"), "chain_or_rpc": strProp("Rede ou RPC"), "fork_block": intProp("Número do bloco"), "solidity_code": strProp("Código Solidity")}, "test_name", "solidity_code")},
		{Name: "verify_finding_poc", Description: "Aciona o PoC-Prover para gerar/validar PoC executável em Foundry.", Parameters: objSchema(map[string]any{"finding_id": strProp("ID do achado"), "subdir": strProp("Subdiretório")}, "finding_id")},
		{Name: "confirm_finding", Description: "Registra achado; só recebe VERIFIED-POC mediante poc_run_id válido.", Parameters: objSchema(map[string]any{"hypothesis_id": strProp("ID hipótese"), "poc_run_id": strProp("ID do invariant_run compilado e aprovado"), "title": strProp("Título"), "severity": strProp("critical|high|medium|low|info"), "category": strProp("Categoria"), "file": strProp("Arquivo"), "line": intProp("Linha"), "function": strProp("Função"), "description": strProp("Descrição detalhada"), "impact": strProp("Impacto concreto"), "remediation": strProp("Remediação")}, "title", "file", "description", "impact", "remediation")},
		{Name: "run_judge_review", Description: "Executa revisão cética fail-closed do Juiz Econômico.", Parameters: objSchema(map[string]any{"finding_id": strProp("ID do achado")}, "finding_id")},
		{Name: "discard_hypothesis", Description: "Descarta hipótese refutada com linha/evidência.", Parameters: objSchema(map[string]any{"hypothesis_id": strProp("ID"), "reason": strProp("Motivo/linha exata")})},
		{Name: "run_creative_mutator", Description: "Sintetiza hipóteses laterais cross-repo e variáveis ocultas da EVM.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "run_auto_invariant_campaign", Description: "Executa campanha automática de fuzzing stateful Foundry.", Parameters: objSchema(map[string]any{"focus": strProp("Foco"), "subdir": strProp("Subdiretório")})},
		{Name: "run_slither", Description: "Executa análise estática Slither.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "run_builtin_scan", Description: "Executa análise estática/econômica e cobertura AST/ABI.", Parameters: objSchema(map[string]any{"subdir": strProp("Subdiretório")})},
		{Name: "run_terminal", Description: "Executa comando Bash na VM (quando habilitado).", Parameters: objSchema(map[string]any{"command": strProp("Comando Bash"), "cwd": strProp("Diretório"), "timeout_seconds": intProp("Timeout")}, "command")},
		{Name: "describe_tools", Description: "Consulta schema completo de ferramentas.", Parameters: objSchema(map[string]any{"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}})},
		{Name: "finish", Description: "Propõe encerramento da missão sujeito ao Verificador Independente.", Parameters: objSchema(map[string]any{"summary": strProp("Resposta final"), "objective_met": boolProp("Objetivo atendido?"), "evidence": strProp("Evidências vinculadas"), "blocker": strProp("Impedimento externo real, se houver")}, "summary")},
	}
}

func openAIToolsPayload(specs []ToolSpec) []map[string]any {
	out := make([]map[string]any, 0, len(specs))
	for _, s := range specs {
		params := s.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        s.Name,
				"description": s.Description,
				"parameters":  params,
			},
		})
	}
	return out
}

func anthropicToolsPayload(specs []ToolSpec) []map[string]any {
	out := make([]map[string]any, 0, len(specs))
	for _, s := range specs {
		params := s.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"name":         s.Name,
			"description":  s.Description,
			"input_schema": params,
		})
	}
	return out
}

func ParseRawToolArguments(raw string) map[string]any {
	if raw == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err == nil && m != nil {
		return m
	}
	return map[string]any{}
}

// Validate provider-native arguments before dispatch. Text-only worker aliases
// retain their existing parser; unknown role-specific tools remain dispatcher-owned.
func ValidateToolArguments(name string, args map[string]any) error {
	for _, spec := range AutonomousToolSpecs() {
		if spec.Name == name {
			return validateToolValue(name, args, spec.Parameters)
		}
	}
	return nil
}

func validateToolValue(path string, value any, schema map[string]any) error {
	fail := func() error { return fmt.Errorf("%s: tipo inválido, esperado %s", path, schema["type"]) }
	switch schema["type"] {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			return fail()
		}
		required, _ := schema["required"].([]string)
		for _, key := range required {
			if object[key] == nil {
				return fmt.Errorf("%s.%s: argumento obrigatório ausente", path, key)
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for key, val := range object {
			if child, ok := props[key].(map[string]any); ok {
				if err := validateToolValue(path+"."+key, val, child); err != nil {
					return err
				}
			}
		}
	case "array":
		array, ok := value.([]any)
		if !ok {
			return fail()
		}
		if child, ok := schema["items"].(map[string]any); ok {
			for i, val := range array {
				if err := validateToolValue(fmt.Sprintf("%s[%d]", path, i), val, child); err != nil {
					return err
				}
			}
		}
	case "string":
		if _, ok := value.(string); !ok {
			return fail()
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fail()
		}
	case "integer":
		switch n := value.(type) {
		case int, int64:
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
				return fail()
			}
		default:
			return fail()
		}
	}
	return nil
}
