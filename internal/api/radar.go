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
	b.WriteString("\nDIRETRIZES DE AUDITORIA E EXPLORAÇÃO (PADRÃO MILITAR FAIL-CLOSED):\n" +
		"1. Inspecione o contrato on-chain (`inspect_onchain_contract`), baixe o código verificado ou decompile o bytecode com Heimdall (`decompile_heimdall`).\n" +
		"2. Verifique também a pool de liquidez (`" + c.PoolAddress + "`) e contratos periféricos conectados (Staking, Vault, Router, Hook, FeeReceiver ou Deployer).\n" +
		"3. ATENÇÃO A TEMPLATES CONHECIDOS (Doppler / Uniswap V4 Lockers / Clanker / ERC20Votes): se a pool for um hook ou locker padrão onde `onlyOwner`, `lockPool`, `exitLiquidity` ou `mintInflation` estão corretamente protegidos on-chain, NÃO perca dezenas de turnos tentando raspar HTML ou forçar funções admin bloqueadas; valide rapidamente com `call_view_function` / `test_on_anvil_fork` e conclua (`finish`) com `objective_met=true` demonstrando a evidência técnica de que o contrato é seguro contra roubo externo.\n" +
		"4. Em código Solidity para `test_on_anvil_fork`, use SEMPRE endereços totalmente em minúsculas (`0x...` lowercase) para evitar erro de checksum `Error (9429)` do Solc.\n" +
		"5. Priorize falhas de nível HIGH/CRITICAL que permitam drenar fundos reais ou reservas da pool ($" + fmt.Sprintf("%.0f", c.LiquidityUSD) + " USD): " +
		"manipulação direta de reservas (`burn`/`skim`/`sync` na pool), callbacks de swap/flash-loan sem validação de `msg.sender`, UUPS/initialize desprotegido, " +
		"falha de controle de acesso em `execute`/`withdraw`, ou erro matemático de reward/share.\n" +
		"6. Comprove qualquer vulnerabilidade em fork real (`test_on_anvil_fork` na rede `" + c.Chain + "`) medindo lucro líquido positivo na mesma moeda base (WETH/USDC/USDT/WBNB) no mesmo bloco, sem usar `vm.warp`/`vm.roll` artificial e sem `vm.mockCall`/`vm.store`.")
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
		if cand.RiskScore < 50 {
			continue
		}
		key := strings.ToLower(cand.Chain + ":" + cand.ContractAddress)
		globalRadarManager.mu.Lock()
		already := globalRadarManager.auditedSet[key]
		globalRadarManager.mu.Unlock()
		if already {
			continue
		}
		hm := true // Always run in Continuous Hunt mode so Radar missions never pause mid-investigation due to turn/token caps
		_, _ = s.launchRadarCandidateAudit(cand, &hm)
		break
	}
}
