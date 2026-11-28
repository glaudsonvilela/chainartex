package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"chainartex/internal/agent"
	"chainartex/internal/evm"
	"chainartex/internal/graph"
)

type RadarAutoPilotStatus struct {
	Enabled         bool               `json:"enabled"`
	IntervalMinutes int                `json:"interval_minutes"`
	Filter          evm.RadarFilter    `json:"filter"`
	LastScanAt      string             `json:"last_scan_at,omitempty"`
	LastAuditedID   string             `json:"last_audited_id,omitempty"`
	LastTarget      string             `json:"last_target,omitempty"`
	AuditedTargets  []string           `json:"audited_targets"`
	LastScanResult  *evm.RadarScanResult `json:"last_scan_result,omitempty"`
}

type radarAutoPilotManager struct {
	mu              sync.Mutex
	enabled         bool
	intervalMinutes int
	filter          evm.RadarFilter
	lastScanAt      string
	lastAuditedID   string
	lastTarget      string
	auditedSet      map[string]bool
	auditedList     []string
	lastResult      *evm.RadarScanResult
	cancel          context.CancelFunc
}

var globalRadarManager = &radarAutoPilotManager{
	intervalMinutes: 5,
	filter: evm.RadarFilter{
		Chains:          []string{"base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"},
		MinLiquidityUSD: 1000,
		MaxAgeHours:     48,
		OnlyHighRisk:    true,
		Limit:           25,
	},
	auditedSet: make(map[string]bool),
}

func BuildRadarAuditObjective(c evm.RadarCandidate) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf(
		"CAÇA DE VULNERABILIDADES CRÍTICAS EM CONTRATO RECÉM-LANÇADO (LIVE EVM RADAR):\n"+
			"- Rede: %s (ChainID %d | RPC: %s)\n"+
			"- Contrato Alvo: %s (%s / %s)\n"+
			"- Pool / Par de Liquidez: %s (DEX: %s | Liquidez On-Chain: $%.2f USD | Idade: %d min)\n"+
			"- Score de Risco de Bytecode: %d/100 (%s) | Tamanho: %d bytes | Proxy: %v\n",
		strings.ToUpper(c.Chain), c.ChainID, c.RPCURL,
		c.ContractAddress, c.Name, c.Symbol,
		c.PoolAddress, c.DexID, c.LiquidityUSD, c.AgeMinutes,
		c.RiskScore, strings.ToUpper(c.RiskLevel), c.CodeSizeBytes, c.IsProxy,
	))
	if c.Implementation != "" {
		b.WriteString(fmt.Sprintf("- Implementação EIP-1967 Detectada: %s\n", c.Implementation))
	}
	if len(c.RiskSignals) > 0 {
		b.WriteString("- Sinais Críticos Detectados na Pré-Triagem:\n")
		for _, sig := range c.RiskSignals {
			b.WriteString("  * " + sig + "\n")
		}
	}
	if len(c.DangerSelectors) > 0 {
		b.WriteString("- Seletores de Alto Risco Encontrados no Bytecode:\n")
		for _, sel := range c.DangerSelectors {
			b.WriteString("  * " + sel + "\n")
		}
	}
	b.WriteString("\nDIRETRIZES DE AUDITORIA, CRIATIVIDADE ADVERSARIAL E EXPLORAÇÃO DE NOVOS CAMINHOS (PADRÃO MILITAR FAIL-CLOSED):\n" +
		"1. Inspecione o contrato on-chain (`inspect_onchain_contract`), baixe o código verificado ou decompile o bytecode com Heimdall (`decompile_heimdall`).\n" +
		"2. Verifique a pool de liquidez (`" + c.PoolAddress + "`) e contratos periféricos conectados (Staking, Vault, Router, Hook, FeeReceiver, Migrator ou Deployer).\n" +
		"3. FAST-EXIT EM CLONES DE LAUNCHPAD SEGUROS: se o contrato for apenas um token template padrão (Doppler DERC20 / Clanker / ERC20Votes puro) onde `onlyOwner`, `lockPool`, `exitLiquidity` e `migrate` já estão devidamente bloqueados on-chain, NÃO gaste dezenas de turnos repetindo scripts no terminal; valide rapidamente com `test_on_anvil_fork` em 1 único teste e encerre (`finish`) em menos de 12 turnos!\n" +
		"4. PROIBIDO FICAR SÓ NO BÁSICO EM CONTRATOS CUSTOMIZADOS: novos bugs nascem tentando caminhos novos e observando anomalias de estado na EVM! Se o checklist básico (`onlyOwner`, `initialize`, `burn`) estiver protegido, você DEVE acionar `run_creative_mutator` e `run_auto_invariant_campaign` / `test_on_anvil_fork` para testar:\n" +
		"   - **Path-Dependence / Comutatividade (`A -> B -> A` vs `A -> A -> B`):** depositar/trocar `1 wei` -> doar/skim -> depositar valor alto -> resgatar e medir o delta exato entre contabilidade interna e saldo real ERC20;\n" +
		"   - **Interação em Transição de Estado (Callbacks & Hooks):** reentrar ou chamar funções secundárias do protocolo (`sync`, `skim`, `claim`, `donate`, `migrate`) de dentro de `uniswapV2Call`, `uniswapV3SwapCallback`, `unlockCallback` ou `onFlashLoan`;\n" +
		"   - **Fronteiras Extremas:** `amount = 0`, `1 wei`, `balanceOf(pool) - 1`, auto-transferência (`from == to`) e arredondamento acumulado.\n" +
		"5. O Sandbox converte qualquer endereço `0x...` automaticamente para o checksum EIP-55 válido do Solc e já inclui `forge-std/Test.sol`. Prefira `test_on_anvil_fork` e `run_stateful_fuzzer` em vez de rodar dezenas de comandos avulsos em `run_terminal`.\n" +
		"6. Comprove qualquer vulnerabilidade HIGH/CRITICAL em fork real (`test_on_anvil_fork` na rede `" + c.Chain + "`) medindo lucro líquido positivo na mesma moeda base (WETH/USDC/USDT/WBNB) no mesmo bloco, sem `vm.warp`/`vm.roll` artificial entre pernas e sem `vm.mockCall`/`vm.store`.")
	return b.String()
}

func (s *Server) handleRadarScan(w http.ResponseWriter, r *http.Request) {
	var filter evm.RadarFilter
	if r.Method == http.MethodPost && r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&filter)
	} else {
		if ch := strings.TrimSpace(r.URL.Query().Get("chains")); ch != "" {
			filter.Chains = strings.Split(ch, ",")
		}
		if minLiq := strings.TrimSpace(r.URL.Query().Get("min_liquidity_usd")); minLiq != "" {
			fmt.Sscanf(minLiq, "%f", &filter.MinLiquidityUSD)
		}
		if maxAge := strings.TrimSpace(r.URL.Query().Get("max_age_hours")); maxAge != "" {
			fmt.Sscanf(maxAge, "%f", &filter.MaxAgeHours)
		}
		if r.URL.Query().Get("only_high_risk") == "true" {
			filter.OnlyHighRisk = true
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	res, err := evm.ScanLiveEVMRadar(ctx, filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Falha ao escanear redes EVM: "+err.Error())
		return
	}

	globalRadarManager.mu.Lock()
	globalRadarManager.lastScanAt = res.ScannedAt
	resCopy := res
	globalRadarManager.lastResult = &resCopy
	globalRadarManager.mu.Unlock()

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRadarAudit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Candidate evm.RadarCandidate `json:"candidate"`
		HuntMode  *bool              `json:"hunt_mode,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Payload JSON inválido")
		return
	}
	c := body.Candidate
	if strings.TrimSpace(c.ContractAddress) == "" {
		writeErr(w, http.StatusBadRequest, "contract_address é obrigatório")
		return
	}
	if c.Chain == "" {
		c.Chain = "base"
	}
	sess, err := s.launchRadarCandidateAudit(c, body.HuntMode)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) launchRadarCandidateAudit(c evm.RadarCandidate, huntMode *bool) (graph.AuditSession, error) {
	hm := true
	if huntMode != nil {
		hm = *huntMode
	}
	noApproval := false
	name := fmt.Sprintf("Radar [%s] %s ($%.0f)", strings.ToUpper(c.Chain), c.Symbol, c.LiquidityUSD)
	if len(name) > 64 {
		name = name[:64]
	}
	sess, err := s.engine.StartAudit(agent.StartAuditRequest{
		Name:            name,
		TargetPath:      c.ContractAddress,
		Chain:           c.Chain,
		RPCURL:          c.RPCURL,
		Objective:       BuildRadarAuditObjective(c),
		RequireApproval: &noApproval,
		HuntMode:        &hm,
	})
	if err == nil {
		globalRadarManager.mu.Lock()
		key := strings.ToLower(c.Chain + ":" + c.ContractAddress)
		if !globalRadarManager.auditedSet[key] {
			globalRadarManager.auditedSet[key] = true
			globalRadarManager.auditedList = append(globalRadarManager.auditedList, key)
		}
		globalRadarManager.lastAuditedID = sess.ID
		globalRadarManager.lastTarget = fmt.Sprintf("%s (%s - $%.0f)", c.Symbol, c.ContractAddress, c.LiquidityUSD)
		globalRadarManager.mu.Unlock()
	}
	return sess, err
}

func (s *Server) handleRadarAutoPilot(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.getRadarAutoPilotStatus())
		return
	}
	var req struct {
		Enabled         bool            `json:"enabled"`
		IntervalMinutes int             `json:"interval_minutes"`
		Filter          evm.RadarFilter `json:"filter"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Payload JSON inválido")
		return
	}
	if req.IntervalMinutes <= 0 {
		req.IntervalMinutes = 5
	}
	if req.Filter.MinLiquidityUSD <= 0 {
		req.Filter.MinLiquidityUSD = 1000
	}
	if len(req.Filter.Chains) == 0 {
		req.Filter.Chains = []string{"base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"}
	}

	globalRadarManager.mu.Lock()
	if globalRadarManager.cancel != nil {
		globalRadarManager.cancel()
		globalRadarManager.cancel = nil
	}
	globalRadarManager.enabled = req.Enabled
	globalRadarManager.intervalMinutes = req.IntervalMinutes
	globalRadarManager.filter = req.Filter

	if req.Enabled {
		ctx, cancel := context.WithCancel(context.Background())
		globalRadarManager.cancel = cancel
		go s.runRadarAutoPilotLoop(ctx, req.IntervalMinutes, req.Filter)
	}
	globalRadarManager.mu.Unlock()

	writeJSON(w, http.StatusOK, s.getRadarAutoPilotStatus())
}

func (s *Server) getRadarAutoPilotStatus() RadarAutoPilotStatus {
	globalRadarManager.mu.Lock()
	defer globalRadarManager.mu.Unlock()
	audited := append([]string(nil), globalRadarManager.auditedList...)
	if audited == nil {
		audited = []string{}
	}
	return RadarAutoPilotStatus{
		Enabled:         globalRadarManager.enabled,
		IntervalMinutes: globalRadarManager.intervalMinutes,
		Filter:          globalRadarManager.filter,
		LastScanAt:      globalRadarManager.lastScanAt,
		LastAuditedID:   globalRadarManager.lastAuditedID,
		LastTarget:      globalRadarManager.lastTarget,
		AuditedTargets:  audited,
		LastScanResult:  globalRadarManager.lastResult,
	}
}

func (s *Server) runRadarAutoPilotLoop(ctx context.Context, intervalMin int, filter evm.RadarFilter) {
	ticker := time.NewTicker(time.Duration(intervalMin) * time.Minute)
	defer ticker.Stop()

	// Run immediate scan & pick top target if idle
	s.runRadarAutoPilotTick(ctx, filter)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runRadarAutoPilotTick(ctx, filter)
		}
	}
}

func (s *Server) runRadarAutoPilotTick(ctx context.Context, filter evm.RadarFilter) {
	scanCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	res, err := evm.ScanLiveEVMRadar(scanCtx, filter)
	if err != nil {
		return
	}

	globalRadarManager.mu.Lock()
	globalRadarManager.lastScanAt = res.ScannedAt
	resCopy := res
	globalRadarManager.lastResult = &resCopy
	globalRadarManager.mu.Unlock()

	// Avoid overloading if 2 or more missions are already running
	if s.engine.ActiveMissionCount() >= 2 {
		return
	}

	for _, cand := range res.Candidates {
		if cand.RiskScore < 50 || cand.IsLaunchpadClone || cand.FakeLiquidityReason != "" {
			continue
		}
		key := strings.ToLower(cand.Chain + ":" + cand.ContractAddress)
		fpKey := ""
		if cand.BytecodeFingerprint != "" {
			fpKey = "fp:" + cand.BytecodeFingerprint
		}
		globalRadarManager.mu.Lock()
		already := globalRadarManager.auditedSet[key] || (fpKey != "" && globalRadarManager.auditedSet[fpKey])
		globalRadarManager.mu.Unlock()
		if already {
			continue
		}
		if fpKey != "" {
			globalRadarManager.mu.Lock()
			globalRadarManager.auditedSet[fpKey] = true
			globalRadarManager.mu.Unlock()
		}
		hm := true // Always run in Continuous Hunt mode so Radar missions never pause mid-investigation due to turn/token caps
		_, _ = s.launchRadarCandidateAudit(cand, &hm)
		break
	}
}
