package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type RadarFilter struct {
	Chains           []string `json:"chains"`
	MinLiquidityUSD  float64  `json:"min_liquidity_usd"`
	MaxAgeHours      float64  `json:"max_age_hours"`
	OnlyHighRisk     bool     `json:"only_high_risk"`
	IncludeDefiPools bool     `json:"include_defi_pools"`
	Limit            int      `json:"limit"`
}

type RadarCandidate struct {
	ID              string   `json:"id"`
	Chain           string   `json:"chain"`
	ChainID         int64    `json:"chain_id"`
	RPCURL          string   `json:"rpc_url"`
	Source          string   `json:"source"`       // geckoterminal | dexscreener | defillama | onchain_logs
	Category        string   `json:"category"`     // dex_pool | yield_vault | custom_defi
	Name            string   `json:"name"`
	Symbol          string   `json:"symbol"`
	ContractAddress string   `json:"contract_address"`
	PoolAddress     string   `json:"pool_address,omitempty"`
	DexID           string   `json:"dex_id,omitempty"`
	LiquidityUSD    float64  `json:"liquidity_usd"`
	Volume24hUSD    float64  `json:"volume_24h_usd"`
	FDVUSD          float64  `json:"fdv_usd,omitempty"`
	APY             float64  `json:"apy,omitempty"`
	CreatedAt       string   `json:"created_at"`
	AgeMinutes      int      `json:"age_minutes"`
	CodeSizeBytes   int      `json:"code_size_bytes"`
	IsProxy         bool     `json:"is_proxy"`
	Implementation  string   `json:"implementation,omitempty"`
	VerifiedSource  bool     `json:"verified_source"`
	RiskScore       int      `json:"risk_score"`
	RiskLevel       string   `json:"risk_level"` // critical | high | medium | low
	RiskSignals     []string `json:"risk_signals"`
	DangerSelectors []string `json:"danger_selectors,omitempty"`
	ExplorerURL     string   `json:"explorer_url"`
	DexURL          string   `json:"dex_url,omitempty"`
}

type RadarScanResult struct {
	ScannedAt       string           `json:"scanned_at"`
	DurationMs      int64            `json:"duration_ms"`
	Filter          RadarFilter      `json:"filter"`
	TotalDiscovered int              `json:"total_discovered"`
	Candidates      []RadarCandidate `json:"candidates"`
}

// High-risk 4-byte function selectors associated with critical EVM hacks in new contracts/pools/vaults.
var criticalRiskSelectors = map[string]struct {
	Sig    string
	Signal string
	Weight int
}{
	// DEX Pool Reserve Manipulation / Skim / Sync / Deflationary Pool Burn
	"0xfff6cae9": {Sig: "sync()", Signal: "Manipulação Direta de Reservas de Pool (sync)", Weight: 25},
	"0xbc25cf77": {Sig: "skim(address)", Signal: "Extração de Excesso de Reserva de Pool (skim)", Weight: 22},
	"0x42966c68": {Sig: "burn(uint256)", Signal: "Função Burn Exposta", Weight: 10},
	"0x79cc6790": {Sig: "burnFrom(address,uint256)", Signal: "BurnFrom de Saldo Alheio/Pool", Weight: 22},
	"0x3c778899": {Sig: "burnPairTokens(uint256)", Signal: "Burn Direto na Pool (Vetor Clássico de Flash-Loan Drain)", Weight: 35},
	"0x13114a9d": {Sig: "deliver(uint256)", Signal: "Token Reflection/Deliver (Incompatível com Pools AMM)", Weight: 24},

	// Flash Loan & Swap Callbacks (Reentrancy / Untrusted Caller vectors)
	"0x10d1e85c": {Sig: "uniswapV2Call(address,uint256,uint256,bytes)", Signal: "Callback UniswapV2 (Verificar Autenticação msg.sender)", Weight: 30},
	"0xfa461e33": {Sig: "uniswapV3SwapCallback(int256,int256,bytes)", Signal: "Callback UniswapV3 (Vetor de Spoofing de Pool)", Weight: 30},
	"0x84800812": {Sig: "pancakeCall(address,uint256,uint256,bytes)", Signal: "Callback PancakeSwap (Verificar Autenticação de Pool)", Weight: 30},
	"0x23e30c8b": {Sig: "onFlashLoan(address,address,uint256,uint256,bytes)", Signal: "Callback ERC-3156 FlashLoan", Weight: 28},
	"0x920f5c84": {Sig: "executeOperation(address[],uint256[],uint256[],address,bytes)", Signal: "Callback Aave FlashLoan", Weight: 28},

	// Proxy / Upgradeability / Initialization (Unprotected UUPS / Re-initialization vectors)
	"0x3659cfe6": {Sig: "upgradeTo(address)", Signal: "Upgrade UUPS/Proxy (upgradeTo)", Weight: 28},
	"0x4f1ef286": {Sig: "upgradeToAndCall(address,bytes)", Signal: "Upgrade UUPS com Call Arbitrária (upgradeToAndCall)", Weight: 32},
	"0x8129fc1c": {Sig: "initialize()", Signal: "Inicializador Público initialize() (Testar Re-inicialização)", Weight: 25},
	"0xc4d66de8": {Sig: "initialize(address)", Signal: "Inicializador Público initialize(address)", Weight: 25},
	"0xfe4b84df": {Sig: "initialize(uint256)", Signal: "Inicializador Público initialize(uint256)", Weight: 22},

	// Vault / Staking / Reward / Arbitrary Call / Emergency Withdraw
	"0x2e1a7d4d": {Sig: "withdraw(uint256)", Signal: "Vault/Staking withdraw(uint256)", Weight: 16},
	"0xb6b55f25": {Sig: "deposit(uint256)", Signal: "Vault/Staking deposit(uint256)", Weight: 16},
	"0x441a3e70": {Sig: "withdraw(uint256,uint256)", Signal: "MasterChef/Farm withdraw(pid,amount)", Weight: 22},
	"0xe2bbb158": {Sig: "deposit(uint256,uint256)", Signal: "MasterChef/Farm deposit(pid,amount)", Weight: 22},
	"0x5312ea8e": {Sig: "emergencyWithdraw(uint256)", Signal: "Saque de Emergência (Testar Bypass de Contabilidade)", Weight: 24},
	"0x3d18b912": {Sig: "getReward()", Signal: "Distribuição de Recompensas getReward() (Testar Precisão/Flash-Stake)", Weight: 24},
	"0x4e71d92d": {Sig: "claim()", Signal: "Claim de Recompensas/Airdrop (Testar Replay/Reentrancy)", Weight: 22},
	"0x1cff79cd": {Sig: "execute(address,uint256,bytes)", Signal: "Execução de Call Externa Arbitrária execute()", Weight: 35},
	"0xb61d27f6": {Sig: "execute(address,uint256,bytes)", Signal: "Execução Arbitrária de Baixo Nível", Weight: 35},
	"0xf2fde38b": {Sig: "transferOwnership(address)", Signal: "Gestão de Ownership (transferOwnership)", Weight: 10},
}

var geckoNetworkMap = map[string]string{
	"ethereum": "eth",
	"base":     "base",
	"arbitrum": "arbitrum",
	"bsc":      "bsc",
	"polygon":  "polygon_pos",
	"optimism": "optimism",
}

var llamaChainMap = map[string]string{
	"ethereum": "Ethereum",
	"base":     "Base",
	"arbitrum": "Arbitrum",
	"bsc":      "BSC",
	"polygon":  "Polygon",
	"optimism": "Optimism",
}

func chainExplorerBase(chain string) string {
	switch strings.ToLower(chain) {
	case "base":
		return "https://basescan.org/address/"
	case "arbitrum":
		return "https://arbiscan.io/address/"
	case "bsc":
		return "https://bscscan.com/address/"
	case "polygon":
		return "https://polygonscan.com/address/"
	case "optimism":
		return "https://optimistic.etherscan.io/address/"
	default:
		return "https://etherscan.io/address/"
	}
}

// Well-known quote tokens (WETH, USDC, USDT, WBNB, WMATIC, DAI) so we always analyze the new project contract rather than WETH/USDC.
var knownQuoteTokens = map[string]bool{
	"0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2": true, // WETH Ethereum
	"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": true, // USDC Ethereum
	"0xdac17f958d2ee523a2206206994597c13d831ec7": true, // USDT Ethereum
	"0x4200000000000000000000000000000000000006": true, // WETH Base / Optimism
	"0x833589fcd6edb6e08f4c7c32d4f71b54bda02913": true, // USDC Base
	"0x82af49447d8a07e3bd95bd0d56f35241523fbab1": true, // WETH Arbitrum
	"0xaf88d065e77c8cc2239327c5edb3a432268e5831": true, // USDC Arbitrum
	"0xbb4cdb9cbd36b01bd1cbaebf2de08d9173bc095c": true, // WBNB BSC
	"0x55d398326f99059ff775485246999027b3197955": true, // USDT BSC
	"0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d": true, // USDC BSC
	"0x0d500b1d8e8ef31e21c99d1db9a6444d3adf1270": true, // WMATIC Polygon
	"0x3c499c542cef5e3811e1192ce70d8cc03d5c3359": true, // USDC Polygon
}

// ScanLiveEVMRadar discovers newly launched contracts & pools across EVM chains with liquidity >= MinLiquidityUSD (default $1,000),
// performs fast on-chain bytecode pre-triage (proxy slots, dangerous opcodes, critical DeFi/callback/upgrade selectors),
// and ranks candidates by Critical Vulnerability Risk Score.
func ScanLiveEVMRadar(ctx context.Context, filter RadarFilter) (RadarScanResult, error) {
	start := time.Now()
	if len(filter.Chains) == 0 {
		filter.Chains = []string{"base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"}
	}
	if filter.MinLiquidityUSD <= 0 {
		filter.MinLiquidityUSD = 1000
	}
	if filter.MaxAgeHours <= 0 {
		filter.MaxAgeHours = 72
	}
	if filter.Limit <= 0 || filter.Limit > 60 {
		filter.Limit = 30
	}

	var (
		mu      sync.Mutex
		rawList []RadarCandidate
		wg      sync.WaitGroup
	)

	// 1. Fetch new pools per chain in parallel from GeckoTerminal v2
	for _, ch := range filter.Chains {
		chainKey := strings.ToLower(strings.TrimSpace(ch))
		if _, ok := ChainPresets[chainKey]; !ok {
			continue
		}
		wg.Add(1)
		go func(cKey string) {
			defer wg.Done()
			items := fetchGeckoNewPools(ctx, cKey, filter.MinLiquidityUSD, filter.MaxAgeHours)
			mu.Lock()
			rawList = append(rawList, items...)
			mu.Unlock()
		}(chainKey)
	}

	// 2. Fetch latest boosted/profiled EVM tokens from DexScreener and enrich with live pair liquidity
	wg.Add(1)
	go func() {
		defer wg.Done()
		items := fetchDexScreenerLatestEVM(ctx, filter.Chains, filter.MinLiquidityUSD, filter.MaxAgeHours)
		mu.Lock()
		rawList = append(rawList, items...)
		mu.Unlock()
	}()

	wg.Wait()

	// Deduplicate by (chain + contract_address)
	dedup := make(map[string]RadarCandidate)
	for _, item := range rawList {
		addr := strings.ToLower(strings.TrimSpace(item.ContractAddress))
		if addr == "" || knownQuoteTokens[addr] || !strings.HasPrefix(addr, "0x") || len(addr) != 42 {
			continue
		}
		key := item.Chain + ":" + addr
		if existing, ok := dedup[key]; !ok || item.LiquidityUSD > existing.LiquidityUSD {
			item.ContractAddress = addr
			dedup[key] = item
		}
	}

	unique := make([]RadarCandidate, 0, len(dedup))
	for _, c := range dedup {
		unique = append(unique, c)
	}

	// Sort by liquidity descending before bytecode triage so we inspect the highest-value fresh targets first
	sort.Slice(unique, func(i, j int) bool {
		return unique[i].LiquidityUSD > unique[j].LiquidityUSD
	})
	maxInspect := 28
	if len(unique) > maxInspect {
		unique = unique[:maxInspect]
	}

	// 3. Parallel On-Chain Bytecode & Vulnerability Surface Pre-Triage
	sem := make(chan struct{}, 8)
	var triageWG sync.WaitGroup
	for i := range unique {
		triageWG.Add(1)
		go func(idx int) {
			defer triageWG.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			triageCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			enrichCandidateOnChainRisk(triageCtx, &unique[idx])
		}(i)
	}
	triageWG.Wait()

	// Filter & Rank by RiskScore DESC, then LiquidityUSD DESC
	var final []RadarCandidate
	for _, c := range unique {
		if c.CodeSizeBytes == 0 {
			continue // EOA or failed RPC check
		}
		if filter.OnlyHighRisk && c.RiskScore < 45 {
			continue
		}
		final = append(final, c)
	}

	sort.Slice(final, func(i, j int) bool {
		if final[i].RiskScore != final[j].RiskScore {
			return final[i].RiskScore > final[j].RiskScore
		}
		return final[i].LiquidityUSD > final[j].LiquidityUSD
	})

	if len(final) > filter.Limit {
		final = final[:filter.Limit]
	}

	return RadarScanResult{
		ScannedAt:       time.Now().UTC().Format(time.RFC3339),
		DurationMs:      time.Since(start).Milliseconds(),
		Filter:          filter,
		TotalDiscovered: len(final),
		Candidates:      final,
	}, nil
}

func fetchGeckoNewPools(ctx context.Context, chainKey string, minLiqUSD, maxAgeHours float64) []RadarCandidate {
	gtNet, ok := geckoNetworkMap[chainKey]
	if !ok {
		return nil
	}
	preset := ChainPresets[chainKey]
	url := fmt.Sprintf("https://api.geckoterminal.com/api/v2/networks/%s/new_pools?include=base_token,quote_token", gtNet)
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json;version=20230203")
	req.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}

	var parsed struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				Name          string `json:"name"`
				Address       string `json:"address"`
				PoolCreatedAt string `json:"pool_created_at"`
				ReserveInUSD  string `json:"reserve_in_usd"`
				FDVUSD        string `json:"fdv_usd"`
				VolumeUSD     struct {
					H24 string `json:"h24"`
				} `json:"volume_usd"`
			} `json:"attributes"`
			Relationships struct {
				BaseToken struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				} `json:"base_token"`
				QuoteToken struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				} `json:"quote_token"`
				Dex struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				} `json:"dex"`
			} `json:"relationships"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil
	}

	var out []RadarCandidate
	now := time.Now().UTC()
	for _, p := range parsed.Data {
		liq, _ := strconv.ParseFloat(p.Attributes.ReserveInUSD, 64)
		if liq < minLiqUSD {
			continue
		}
		vol24, _ := strconv.ParseFloat(p.Attributes.VolumeUSD.H24, 64)
		fdv, _ := strconv.ParseFloat(p.Attributes.FDVUSD, 64)

		// Filter out fake/manipulated single-sided Uniswap V4 tick quotes (> $50M reserve on a brand-new pool with tiny real volume)
		if liq > 50_000_000 && vol24 < liq*0.02 {
			continue
		}
		if liq > 5_000_000 && vol24 < 1000 {
			continue
		}

		createdAt, err := time.Parse(time.RFC3339, p.Attributes.PoolCreatedAt)
		ageMin := 15
		if err == nil {
			ageMin = int(math.Max(1, now.Sub(createdAt).Minutes()))
			if maxAgeHours > 0 && now.Sub(createdAt).Hours() > maxAgeHours {
				continue
			}
		}

		baseAddr := extractGeckoTokenAddr(p.Relationships.BaseToken.Data.ID)
		quoteAddr := extractGeckoTokenAddr(p.Relationships.QuoteToken.Data.ID)
		targetAddr := baseAddr
		if knownQuoteTokens[strings.ToLower(targetAddr)] && !knownQuoteTokens[strings.ToLower(quoteAddr)] {
			targetAddr = quoteAddr
		}
		if targetAddr == "" {
			continue
		}

		poolName := strings.TrimSpace(p.Attributes.Name)
		sym := poolName
		if parts := strings.Split(poolName, "/"); len(parts) > 0 {
			sym = strings.TrimSpace(parts[0])
		}

		out = append(out, RadarCandidate{
			ID:              fmt.Sprintf("%s:%s", chainKey, strings.ToLower(targetAddr)),
			Chain:           chainKey,
			ChainID:         preset.ChainID,
			RPCURL:          preset.RPCURL,
			Source:          "geckoterminal",
			Category:        "dex_pool",
			Name:            poolName,
			Symbol:          sym,
			ContractAddress: strings.ToLower(targetAddr),
			PoolAddress:     strings.ToLower(p.Attributes.Address),
			DexID:           p.Relationships.Dex.Data.ID,
			LiquidityUSD:    math.Round(liq*100) / 100,
			Volume24hUSD:    math.Round(vol24*100) / 100,
			FDVUSD:          math.Round(fdv*100) / 100,
			CreatedAt:       p.Attributes.PoolCreatedAt,
			AgeMinutes:      ageMin,
			ExplorerURL:     chainExplorerBase(chainKey) + strings.ToLower(targetAddr),
			DexURL:          fmt.Sprintf("https://www.geckoterminal.com/%s/pools/%s", gtNet, strings.ToLower(p.Attributes.Address)),
		})
	}
	return out
}

func extractGeckoTokenAddr(relID string) string {
	if idx := strings.LastIndex(relID, "_0x"); idx >= 0 {
		return strings.ToLower(relID[idx+1:])
	}
	if strings.HasPrefix(strings.ToLower(relID), "0x") {
		return strings.ToLower(relID)
	}
	return ""
}

func fetchDexScreenerLatestEVM(ctx context.Context, allowedChains []string, minLiqUSD, maxAgeHours float64) []RadarCandidate {
	allowed := map[string]bool{}
	for _, c := range allowedChains {
		allowed[strings.ToLower(strings.TrimSpace(c))] = true
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.dexscreener.com/token-profiles/latest/v1", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}

	var profiles []struct {
		ChainID      string `json:"chainId"`
		TokenAddress string `json:"tokenAddress"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&profiles); err != nil {
		return nil
	}

	var evmAddrs []string
	seen := map[string]bool{}
	for _, pr := range profiles {
		cKey := strings.ToLower(pr.ChainID)
		if !allowed[cKey] {
			continue
		}
		addr := strings.ToLower(strings.TrimSpace(pr.TokenAddress))
		if strings.HasPrefix(addr, "0x") && len(addr) == 42 && !seen[addr] {
			seen[addr] = true
			evmAddrs = append(evmAddrs, addr)
			if len(evmAddrs) >= 12 {
				break
			}
		}
	}
	if len(evmAddrs) == 0 {
		return nil
	}

	pairURL := "https://api.dexscreener.com/latest/dex/tokens/" + strings.Join(evmAddrs, ",")
	pReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pairURL, nil)
	if err != nil {
		return nil
	}
	pReq.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.0")
	pResp, err := client.Do(pReq)
	if err != nil {
		return nil
	}
	defer pResp.Body.Close()

	var pairData struct {
		Pairs []struct {
			ChainID       string  `json:"chainId"`
			DexID         string  `json:"dexId"`
			URL           string  `json:"url"`
			PairAddress   string  `json:"pairAddress"`
			PairCreatedAt int64   `json:"pairCreatedAt"`
			FDV           float64 `json:"fdv"`
			BaseToken     struct {
				Address string `json:"address"`
				Name    string `json:"name"`
				Symbol  string `json:"symbol"`
			} `json:"baseToken"`
			Liquidity struct {
				USD float64 `json:"usd"`
			} `json:"liquidity"`
			Volume struct {
				H24 float64 `json:"h24"`
			} `json:"volume"`
		} `json:"pairs"`
	}
	if err := json.NewDecoder(pResp.Body).Decode(&pairData); err != nil {
		return nil
	}

	var out []RadarCandidate
	now := time.Now().UTC()
	for _, pr := range pairData.Pairs {
		cKey := strings.ToLower(pr.ChainID)
		preset, ok := ChainPresets[cKey]
		if !ok || !allowed[cKey] || pr.Liquidity.USD < minLiqUSD {
			continue
		}
		createdTime := now.Add(-30 * time.Minute)
		ageMin := 30
		if pr.PairCreatedAt > 0 {
			createdTime = time.UnixMilli(pr.PairCreatedAt).UTC()
			ageMin = int(math.Max(1, now.Sub(createdTime).Minutes()))
			if maxAgeHours > 0 && now.Sub(createdTime).Hours() > maxAgeHours {
				continue
			}
		}
		addr := strings.ToLower(pr.BaseToken.Address)
		out = append(out, RadarCandidate{
			ID:              fmt.Sprintf("%s:%s", cKey, addr),
			Chain:           cKey,
			ChainID:         preset.ChainID,
			RPCURL:          preset.RPCURL,
			Source:          "dexscreener",
			Category:        "dex_pool",
			Name:            fmt.Sprintf("%s (%s)", pr.BaseToken.Name, pr.BaseToken.Symbol),
			Symbol:          pr.BaseToken.Symbol,
			ContractAddress: addr,
			PoolAddress:     strings.ToLower(pr.PairAddress),
			DexID:           pr.DexID,
			LiquidityUSD:    math.Round(pr.Liquidity.USD*100) / 100,
			Volume24hUSD:    math.Round(pr.Volume.H24*100) / 100,
			FDVUSD:          math.Round(pr.FDV*100) / 100,
			CreatedAt:       createdTime.Format(time.RFC3339),
			AgeMinutes:      ageMin,
			ExplorerURL:     chainExplorerBase(cKey) + addr,
			DexURL:          pr.URL,
		})
	}
	return out
}

// enrichCandidateOnChainRisk performs fast bytecode inspection via RPC to score critical vulnerability likelihood.
func enrichCandidateOnChainRisk(ctx context.Context, cand *RadarCandidate) {
	rpc := NewRPCClient(cand.RPCURL)
	code, err := rpc.GetCode(ctx, cand.ContractAddress)
	if err != nil || len(code) <= 2 || code == "0x" {
		return
	}

	// Check EIP-1967 Proxy implementation slot
	if implSlot, err := rpc.GetStorageAt(ctx, cand.ContractAddress, slotEIP1967Impl); err == nil {
		if implAddr := extractSlotAddress(implSlot); implAddr != "" {
			cand.IsProxy = true
			cand.Implementation = implAddr
			if implCode, err := rpc.GetCode(ctx, implAddr); err == nil && len(implCode) > 2 {
				code = implCode
			}
		}
	}

	clean := strings.TrimPrefix(strings.ToLower(code), "0x")
	raw, err := hex.DecodeString(clean)
	if err != nil || len(raw) == 0 {
		return
	}
	cand.CodeSizeBytes = len(raw)

	score := 15 // base score for active funded contract >= $1k liquidity
	var signals []string
	var dangerSels []string

	if cand.IsProxy {
		score += 24
		signals = append(signals, fmt.Sprintf("Proxy Upgradeável EIP-1967 (Impl: %s)", shortAddr(cand.Implementation)))
	}

	// Complex custom logic vs tiny clone
	if cand.CodeSizeBytes >= 10000 {
		score += 20
		signals = append(signals, fmt.Sprintf("Bytecode Complexo (%d bytes — alta superfície de estado)", cand.CodeSizeBytes))
	} else if cand.CodeSizeBytes >= 5500 {
		score += 12
		signals = append(signals, fmt.Sprintf("Lógica Customizada (%d bytes)", cand.CodeSizeBytes))
	}

	// Liquidity tier bonus (higher bounty/extractable TVL)
	if cand.LiquidityUSD >= 50000 {
		score += 15
		signals = append(signals, fmt.Sprintf("Alta Liquidez On-Chain ($%.0f USD)", cand.LiquidityUSD))
	} else if cand.LiquidityUSD >= 10000 {
		score += 10
		signals = append(signals, fmt.Sprintf("Liquidez Ativa ($%.0f USD)", cand.LiquidityUSD))
	} else {
		score += 5
	}

	// Scan bytecode instructions for PUSH4 selectors and high-risk opcodes
	selSet := map[string]bool{}
	opCounts := map[string]int{}
	for i := 0; i < len(raw); i++ {
		op := raw[i]
		if op >= 0x60 && op <= 0x7f {
			n := int(op-0x60) + 1
			if op == 0x63 && i+4 < len(raw) {
				sel := "0x" + hex.EncodeToString(raw[i+1:i+5])
				selSet[sel] = true
			}
			i += n
			continue
		}
		switch op {
		case 0xf1:
			opCounts["CALL"]++
		case 0xf4:
			opCounts["DELEGATECALL"]++
		case 0xf5:
			opCounts["CREATE2"]++
		case 0xff:
			opCounts["SELFDESTRUCT"]++
		}
	}

	if opCounts["DELEGATECALL"] > 0 {
		score += 18
		signals = append(signals, fmt.Sprintf("Opcode DELEGATECALL (%dx)", opCounts["DELEGATECALL"]))
	}
	if opCounts["SELFDESTRUCT"] > 0 {
		score += 25
		signals = append(signals, "Opcode SELFDESTRUCT detectado")
	}
	if opCounts["CREATE2"] > 0 {
		score += 12
		signals = append(signals, "Factory Dinâmica CREATE2")
	}
	if opCounts["CALL"] >= 6 {
		score += 12
		signals = append(signals, fmt.Sprintf("Múltiplas Calls Externas (%dx CALL — risco de Reentrância/Callback)", opCounts["CALL"]))
	}

	seenSignal := map[string]bool{}
	for sel := range selSet {
		if info, ok := criticalRiskSelectors[sel]; ok {
			score += info.Weight
			dangerSels = append(dangerSels, fmt.Sprintf("%s (%s)", info.Sig, sel))
			if !seenSignal[info.Signal] {
				seenSignal[info.Signal] = true
				signals = append(signals, info.Signal)
			}
		}
	}
	sort.Strings(dangerSels)
	cand.DangerSelectors = dangerSels

	// Detect standard Clanker / Doppler ERC20Votes + Permit launchpad token template
	// (clock() 0x91ddadf4 + CLOCK_MODE() 0x4bf5d7e9 + burn() 0x42966c68 + transferOwnership 0xf2fde38b without custom vault/callback selectors)
	isStandardVotesLaunchpad := selSet["0x91ddadf4"] && selSet["0x4bf5d7e9"] && cand.CodeSizeBytes >= 9800 && cand.CodeSizeBytes <= 10500 &&
		!selSet["0x10d1e85c"] && !selSet["0xfa461e33"] && !selSet["0x23e30c8b"] && !selSet["0x3659cfe6"] && !selSet["0x1cff79cd"]
	if isStandardVotesLaunchpad {
		score -= 32
		signals = append(signals, "Template ERC20Votes Launchpad Padrão (Doppler/Clanker — menor probabilidade de bug customizado)")
	}

	if score < 10 {
		score = 10
	}
	if score > 99 {
		score = 99
	}
	cand.RiskScore = score
	switch {
	case score >= 75:
		cand.RiskLevel = "critical"
	case score >= 55:
		cand.RiskLevel = "high"
	case score >= 35:
		cand.RiskLevel = "medium"
	default:
		cand.RiskLevel = "low"
	}
	if len(signals) == 0 {
		signals = append(signals, "Contrato recém-lançado com liquidez ativa")
	}
	cand.RiskSignals = signals
}
