package evm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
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
	ID                  string   `json:"id"`
	Chain               string   `json:"chain"`
	ChainID             int64    `json:"chain_id"`
	RPCURL              string   `json:"rpc_url"`
	Source              string   `json:"source"`   // geckoterminal | dexscreener | defillama | onchain_logs
	Category            string   `json:"category"` // dex_pool | yield_vault | custom_defi
	Name                string   `json:"name"`
	Symbol              string   `json:"symbol"`
	ContractAddress     string   `json:"contract_address"`
	PoolAddress         string   `json:"pool_address,omitempty"`
	DexID               string   `json:"dex_id,omitempty"`
	LiquidityUSD        float64  `json:"liquidity_usd"`
	RealQuoteReserveUSD float64  `json:"real_quote_reserve_usd,omitempty"`
	LiquidityVerified   bool     `json:"liquidity_verified"`
	FakeLiquidityReason string   `json:"fake_liquidity_reason,omitempty"`
	Volume24hUSD        float64  `json:"volume_24h_usd"`
	FDVUSD              float64  `json:"fdv_usd,omitempty"`
	APY                 float64  `json:"apy,omitempty"`
	CreatedAt           string   `json:"created_at"`
	AgeMinutes          int      `json:"age_minutes"`
	CodeSizeBytes       int      `json:"code_size_bytes"`
	BytecodeFingerprint string   `json:"bytecode_fingerprint,omitempty"`
	TemplateFamily      string   `json:"template_family,omitempty"`
	IsLaunchpadClone    bool     `json:"is_launchpad_clone,omitempty"`
	IsProxy             bool     `json:"is_proxy"`
	Implementation      string   `json:"implementation,omitempty"`
	VerifiedSource      bool     `json:"verified_source"`
	RiskScore           int      `json:"risk_score"`
	RiskLevel           string   `json:"risk_level"` // critical | high | medium | low
	RiskSignals         []string `json:"risk_signals"`
	DangerSelectors     []string `json:"danger_selectors,omitempty"`
	ExplorerURL         string   `json:"explorer_url"`
	DexURL              string   `json:"dex_url,omitempty"`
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
	"0x6e553f65": {Sig: "deposit(uint256,address)", Signal: "ERC-4626 Vault deposit(assets,receiver) (Testar Inflação 1º Depósito/Rounding)", Weight: 26},
	"0xb460af94": {Sig: "withdraw(uint256,address,address)", Signal: "ERC-4626 Vault withdraw(assets,receiver,owner)", Weight: 24},
	"0xba087652": {Sig: "redeem(uint256,address,address)", Signal: "ERC-4626 Vault redeem(shares,receiver,owner)", Weight: 24},
	"0x07a2d13a": {Sig: "convertToShares(uint256)", Signal: "ERC-4626 Share Math convertToShares (Testar Donation/Rounding Drift)", Weight: 22},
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

type quoteAssetInfo struct {
	Address  string
	Decimals int
	PriceUSD float64
}

// Per-chain trusted quote assets (WETH, USDC, USDT, WBNB, WMATIC, DAI, USDbC) used to verify real on-chain liquidity in pools.
var chainTrustedQuoteAssets = map[string][]quoteAssetInfo{
	"ethereum": {
		{Address: "0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2", Decimals: 18, PriceUSD: 3200}, // WETH
		{Address: "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48", Decimals: 6, PriceUSD: 1},     // USDC
		{Address: "0xdac17f958d2ee523a2206206994597c13d831ec7", Decimals: 6, PriceUSD: 1},     // USDT
		{Address: "0x6b175474e89094c44da98b954eedeac495271d0f", Decimals: 18, PriceUSD: 1},    // DAI
	},
	"base": {
		{Address: "0x4200000000000000000000000000000000000006", Decimals: 18, PriceUSD: 3200}, // WETH
		{Address: "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913", Decimals: 6, PriceUSD: 1},     // USDC
		{Address: "0xd9aaec86b65d86f6a7b5b1b0c42ffa531710b6ca", Decimals: 6, PriceUSD: 1},     // USDbC
		{Address: "0x50c5725949a6f0c72e6c4a641f24049a917db0cb", Decimals: 18, PriceUSD: 1},    // DAI
	},
	"arbitrum": {
		{Address: "0x82af49447d8a07e3bd95bd0d56f35241523fbab1", Decimals: 18, PriceUSD: 3200}, // WETH
		{Address: "0xaf88d065e77c8cc2239327c5edb3a432268e5831", Decimals: 6, PriceUSD: 1},     // USDC
		{Address: "0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9", Decimals: 6, PriceUSD: 1},     // USDT
		{Address: "0xff970a61a04b1ca14834a43f5de4533ebddb5cc8", Decimals: 6, PriceUSD: 1},     // USDC.e
	},
	"bsc": {
		{Address: "0xbb4cdb9cbd36b01bd1cbaebf2de08d9173bc095c", Decimals: 18, PriceUSD: 620}, // WBNB
		{Address: "0x55d398326f99059ff775485246999027b3197955", Decimals: 18, PriceUSD: 1},   // USDT
		{Address: "0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d", Decimals: 18, PriceUSD: 1},   // USDC
	},
	"optimism": {
		{Address: "0x4200000000000000000000000000000000000006", Decimals: 18, PriceUSD: 3200}, // WETH
		{Address: "0x0b2c639c533813f4aa9d7837caf62653d097ff85", Decimals: 6, PriceUSD: 1},     // USDC
		{Address: "0x94b008aa00579c1307b0ef2c499ad98a8ce58e58", Decimals: 6, PriceUSD: 1},     // USDT
	},
	"polygon": {
		{Address: "0x0d500b1d8e8ef31e21c99d1db9a6444d3adf1270", Decimals: 18, PriceUSD: 0.55}, // WMATIC
		{Address: "0x3c499c542cef5e3811e1192ce70d8cc03d5c3359", Decimals: 6, PriceUSD: 1},     // USDC
		{Address: "0xc2132d05d31c914a87c6611c10748aeb04b58e8f", Decimals: 6, PriceUSD: 1},     // USDT
		{Address: "0x7ceb23fd6bc0add59e62ac25578270cff1b9f619", Decimals: 18, PriceUSD: 3200}, // WETH
	},
}

// Well-known quote tokens (WETH, USDC, USDT, WBNB, WMATIC, DAI) so we always analyze the new project contract rather than WETH/USDC.
var knownQuoteTokens = map[string]bool{
	"0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2": true, // WETH Ethereum
	"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": true, // USDC Ethereum
	"0xdac17f958d2ee523a2206994597c13d831ec7":    true,
	"0xdac17f958d2ee523a2206206994597c13d831ec7": true, // USDT Ethereum
	"0x6b175474e89094c44da98b954eedeac495271d0f": true, // DAI Ethereum
	"0x4200000000000000000000000000000000000006": true, // WETH Base / Optimism
	"0x833589fcd6edb6e08f4c7c32d4f71b54bda02913": true, // USDC Base
	"0xd9aaec86b65d86f6a7b5b1b0c42ffa531710b6ca": true, // USDbC Base
	"0x50c5725949a6f0c72e6c4a641f24049a917db0cb": true, // DAI Base
	"0x82af49447d8a07e3bd95bd0d56f35241523fbab1": true, // WETH Arbitrum
	"0xaf88d065e77c8cc2239327c5edb3a432268e5831": true, // USDC Arbitrum
	"0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9": true, // USDT Arbitrum
	"0xff970a61a04b1ca14834a43f5de4533ebddb5cc8": true, // USDC.e Arbitrum
	"0xbb4cdb9cbd36b01bd1cbaebf2de08d9173bc095c": true, // WBNB BSC
	"0x55d398326f99059ff775485246999027b3197955": true, // USDT BSC
	"0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d": true, // USDC BSC
	"0x0d500b1d8e8ef31e21c99d1db9a6444d3adf1270": true, // WMATIC Polygon
	"0x3c499c542cef5e3811e1192ce70d8cc03d5c3359": true, // USDC Polygon
	"0xc2132d05d31c914a87c6611c10748aeb04b58e8f": true, // USDT Polygon
	"0x7ceb23fd6bc0add59e62ac25578270cff1b9f619": true, // WETH Polygon
	"0x0b2c639c533813f4aa9d7837caf62653d097ff85": true, // USDC Optimism
	"0x94b008aa00579c1307b0ef2c499ad98a8ce58e58": true, // USDT Optimism
}

// HasSpoofedUnicodeOrFakeTicker detects invisible hair-spaces (\u200a), zero-width chars,
// directional overrides, or non-ASCII homoglyphs used by scam tokens (e.g., "U\u200aS\u200aO\u200aE", "LU\u200aN\u200aC").
func HasSpoofedUnicodeOrFakeTicker(name, symbol string) bool {
	combined := name + " " + symbol
	for _, r := range combined {
		// Hair spaces, zero-width spaces, directional marks, byte-order marks
		if (r >= 0x2000 && r <= 0x200F) || (r >= 0x2028 && r <= 0x202F) || (r >= 0x205F && r <= 0x206F) || r == 0xFEFF {
			return true
		}
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return true
		}
	}
	return false
}

// IsFakeOrManipulatedPoolLiquidity detects synthetic single-sided Uniswap V4 tick quotes and wash-traded honeypots
// BEFORE wasting RPC or LLM turns on them.
func IsFakeOrManipulatedPoolLiquidity(dexID, poolAddress, name, symbol string, liqUSD, vol24USD, fdvUSD float64, ageMinutes int) (bool, string) {
	if HasSpoofedUnicodeOrFakeTicker(name, symbol) {
		return true, "Unicode spoofing detectado no nome/símbolo (token clone com espaços invisíveis)"
	}

	isUniV4 := strings.Contains(strings.ToLower(dexID), "uniswap-v4") || len(strings.TrimSpace(poolAddress)) == 66

	// 1. Uniswap V4 / Doppler / Clanker single-sided tick inflation:
	// Brand-new pools on V4 frequently report $1M-$50M "reserve" from 0.1 WETH + single-sided token supply at extreme ticks.
	if isUniV4 {
		if liqUSD > 500_000 && vol24USD < liqUSD*0.15 {
			return true, fmt.Sprintf("Liquidez sintética single-sided em Uniswap V4 ($%.0f reportado vs $%.0f vol 24h)", liqUSD, vol24USD)
		}
		if fdvUSD > 15_000_000 && ageMinutes < 1440 && vol24USD < 250_000 {
			return true, fmt.Sprintf("FDV artificial de launchpad V4 ($%.0f FDV em %d min com baixo volume orgânico)", fdvUSD, ageMinutes)
		}
	}

	// 2. General fake liquidity / dead reserve rules across all DEXes
	if liqUSD > 5_000_000 && vol24USD < liqUSD*0.03 {
		return true, fmt.Sprintf("Reserva inflada sem volume proporcional ($%.0f liq vs $%.0f vol)", liqUSD, vol24USD)
	}
	if liqUSD > 250_000 && vol24USD < 500 {
		return true, fmt.Sprintf("Pool inativa/fantasma ($%.0f liq com apenas $%.0f vol)", liqUSD, vol24USD)
	}
	if fdvUSD > 0 && liqUSD > 0 && fdvUSD > liqUSD*250 && fdvUSD > 20_000_000 {
		return true, fmt.Sprintf("Razão FDV/Liquidez artificialmente distorcida (FDV $%.0f vs Liq $%.0f)", fdvUSD, liqUSD)
	}

	return false, ""
}

// StripSolidityCBORMetadata removes the trailing CBOR compiler metadata suffix (IPFS/Swarm hash)
// from runtime bytecode so random bytes inside the metadata hash (such as 0xff or 0xf4)
// are never misclassified as SELFDESTRUCT or DELEGATECALL opcodes.
func StripSolidityCBORMetadata(raw []byte) []byte {
	if len(raw) < 4 {
		return raw
	}
	// Standard Solidity CBOR footer ends with a 2-byte big-endian length of the CBOR payload.
	cborLen := int(raw[len(raw)-2])<<8 | int(raw[len(raw)-1])
	if cborLen > 0 && cborLen < 120 && len(raw) > cborLen+2 {
		cborStart := len(raw) - 2 - cborLen
		prefix := raw[cborStart]
		// CBOR map header in Solidity metadata is typically 0xa1, 0xa2, or 0xa3
		if prefix >= 0xa1 && prefix <= 0xa4 {
			return raw[:cborStart]
		}
	}
	return raw
}

// ComputeStructuralBytecodeFingerprint produces a deterministic structural hash of a contract's
// size bucket, sorted 4-byte selectors, and critical opcode profile, plus identifies known launchpad templates.
func ComputeStructuralBytecodeFingerprint(codeSize int, selectors []string, opCounts map[string]int) (fingerprint string, templateFamily string, isLaunchpadClone bool) {
	sortedSels := append([]string(nil), selectors...)
	sort.Strings(sortedSels)

	selMap := make(map[string]bool, len(sortedSels))
	for _, s := range sortedSels {
		selMap[s] = true
	}

	// Detect standard Clanker / Doppler / Zora ERC20Votes + Permit launchpad token templates
	hasVotesClock := selMap["0x91ddadf4"] && selMap["0x4bf5d7e9"] // clock() + CLOCK_MODE()
	hasCustomDefiCallbacks := selMap["0x10d1e85c"] || selMap["0xfa461e33"] || selMap["0x23e30c8b"] ||
		selMap["0x920f5c84"] || selMap["0x3659cfe6"] || selMap["0x1cff79cd"] ||
		selMap["0x6e553f65"] || selMap["0x3d18b912"] || selMap["0x5312ea8e"]

	if hasVotesClock && !hasCustomDefiCallbacks {
		templateFamily = "Doppler/Clanker-ERC20Votes-Launchpad"
		isLaunchpadClone = true
	} else if !hasCustomDefiCallbacks && opCounts["DELEGATECALL"] == 0 && len(sortedSels) <= 18 &&
		selMap["0xa9059cbb"] && selMap["0x23b872dd"] && selMap["0x095ea7b3"] &&
		!selMap["0x2e1a7d4d"] && !selMap["0xb6b55f25"] && !selMap["0x441a3e70"] {
		templateFamily = "Standard-Plain-ERC20"
		isLaunchpadClone = true
	}

	sizeBucket := (codeSize / 256) * 256
	sigPayload := fmt.Sprintf("size:%d|family:%s|dc:%d|sd:%d|c2:%d|sels:%s",
		sizeBucket, templateFamily, opCounts["DELEGATECALL"], opCounts["SELFDESTRUCT"], opCounts["CREATE2"],
		strings.Join(sortedSels, ","))
	sum := sha256.Sum256([]byte(sigPayload))
	fingerprint = hex.EncodeToString(sum[:10])
	return fingerprint, templateFamily, isLaunchpadClone
}

// ScanLiveEVMRadar discovers newly launched contracts & pools across EVM chains with verified on-chain liquidity >= MinLiquidityUSD,
// filters out fake single-sided V4 liquidity and launchpad clones, performs bytecode pre-triage,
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

	// Sort by organic Volume-backed Liquidity score so wash-traded or synthetic-tick pools don't crowd out real DeFi contracts
	sort.Slice(unique, func(i, j int) bool {
		scoreI := math.Min(unique[i].LiquidityUSD, math.Max(unique[i].Volume24hUSD*4, 25000))
		scoreJ := math.Min(unique[j].LiquidityUSD, math.Max(unique[j].Volume24hUSD*4, 25000))
		return scoreI > scoreJ
	})
	maxInspect := 32
	if len(unique) > maxInspect {
		unique = unique[:maxInspect]
	}

	// 3. Parallel On-Chain Bytecode, Real Reserve Verification & Vulnerability Surface Pre-Triage
	sem := make(chan struct{}, 8)
	var triageWG sync.WaitGroup
	for i := range unique {
		triageWG.Add(1)
		go func(idx int) {
			defer triageWG.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			triageCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			enrichCandidateOnChainRisk(triageCtx, &unique[idx], filter.MinLiquidityUSD)
		}(i)
	}
	triageWG.Wait()

	// Filter & Rank by RiskScore DESC, then Real Liquidity DESC, deduplicating identical bytecode fingerprints per scan
	var final []RadarCandidate
	seenFingerprintCount := map[string]int{}
	for _, c := range unique {
		if c.CodeSizeBytes == 0 || c.FakeLiquidityReason != "" {
			continue // EOA, failed RPC check, or verified fake on-chain liquidity
		}
		if c.LiquidityUSD < filter.MinLiquidityUSD {
			continue
		}
		if filter.OnlyHighRisk && (c.RiskScore < 45 || c.IsLaunchpadClone) {
			continue
		}
		if c.BytecodeFingerprint != "" {
			seenFingerprintCount[c.BytecodeFingerprint]++
			// Never flood the radar with 10 identical clone contracts sharing the exact same bytecode fingerprint
			if c.IsLaunchpadClone && seenFingerprintCount[c.BytecodeFingerprint] > 1 {
				continue
			}
			if seenFingerprintCount[c.BytecodeFingerprint] > 2 {
				continue
			}
		}
		final = append(final, c)
	}

	sort.Slice(final, func(i, j int) bool {
		if final[i].IsLaunchpadClone != final[j].IsLaunchpadClone {
			return !final[i].IsLaunchpadClone
		}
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
	req.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.1")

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

		createdAt, err := time.Parse(time.RFC3339, p.Attributes.PoolCreatedAt)
		ageMin := 15
		if err == nil {
			ageMin = int(math.Max(1, now.Sub(createdAt).Minutes()))
			if maxAgeHours > 0 && now.Sub(createdAt).Hours() > maxAgeHours {
				continue
			}
		}

		poolName := strings.TrimSpace(p.Attributes.Name)
		sym := poolName
		if parts := strings.Split(poolName, "/"); len(parts) > 0 {
			sym = strings.TrimSpace(parts[0])
		}
		dexID := p.Relationships.Dex.Data.ID
		poolAddr := strings.ToLower(strings.TrimSpace(p.Attributes.Address))

		if isFake, _ := IsFakeOrManipulatedPoolLiquidity(dexID, poolAddr, poolName, sym, liq, vol24, fdv, ageMin); isFake {
			continue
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
			PoolAddress:     poolAddr,
			DexID:           dexID,
			LiquidityUSD:    math.Round(liq*100) / 100,
			Volume24hUSD:    math.Round(vol24*100) / 100,
			FDVUSD:          math.Round(fdv*100) / 100,
			CreatedAt:       p.Attributes.PoolCreatedAt,
			AgeMinutes:      ageMin,
			ExplorerURL:     chainExplorerBase(chainKey) + strings.ToLower(targetAddr),
			DexURL:          fmt.Sprintf("https://www.geckoterminal.com/%s/pools/%s", gtNet, poolAddr),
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
	req.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.1")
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
	pReq.Header.Set("User-Agent", "ChainArtex-EVMRadar/2.1")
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
		poolAddr := strings.ToLower(strings.TrimSpace(pr.PairAddress))
		if isFake, _ := IsFakeOrManipulatedPoolLiquidity(pr.DexID, poolAddr, pr.BaseToken.Name, pr.BaseToken.Symbol, pr.Liquidity.USD, pr.Volume.H24, pr.FDV, ageMin); isFake {
			continue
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
			PoolAddress:     poolAddr,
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

// verifyOnChainPoolQuoteReserve queries the actual ERC-20 balanceOf(poolAddress) for trusted quote tokens (WETH, USDC, USDT, WBNB, DAI)
// on 20-byte pool contracts so fake tokens paired against worthless self-minted quote tokens are caught on-chain.
func verifyOnChainPoolQuoteReserve(ctx context.Context, rpc *RPCClient, chainKey, poolAddress string) (realQuoteUSD float64, checked bool) {
	poolAddr := strings.ToLower(strings.TrimSpace(poolAddress))
	if !strings.HasPrefix(poolAddr, "0x") || len(poolAddr) != 42 {
		return 0, false
	}
	quotes := chainTrustedQuoteAssets[strings.ToLower(chainKey)]
	if len(quotes) == 0 {
		return 0, false
	}

	// balanceOf(address) selector = 0x70a08231 + 32-byte padded address
	paddedPool := "0x70a08231000000000000000000000000" + strings.TrimPrefix(poolAddr, "0x")
	anyRPCSucceeded := false
	totalQuoteUSD := 0.0

	for _, q := range quotes {
		callArg := map[string]any{
			"to":   q.Address,
			"data": paddedPool,
		}
		rawRes, err := rpc.Call(ctx, "eth_call", []any{callArg, "latest"})
		if err != nil {
			continue
		}
		var hexVal string
		if err := json.Unmarshal(rawRes, &hexVal); err != nil {
			continue
		}
		anyRPCSucceeded = true
		bal := parseHexBigInt(hexVal)
		if bal.Sign() <= 0 {
			continue
		}
		fBal := new(big.Float).SetInt(bal)
		div := new(big.Float).SetFloat64(math.Pow10(q.Decimals))
		fTokens, _ := new(big.Float).Quo(fBal, div).Float64()
		if fTokens > 0 && !math.IsNaN(fTokens) && !math.IsInf(fTokens, 0) {
			totalQuoteUSD += fTokens * q.PriceUSD
		}
	}
	return totalQuoteUSD, anyRPCSucceeded
}

// enrichCandidateOnChainRisk performs fast bytecode inspection and on-chain reserve verification via RPC
// to filter out fake liquidity and score critical vulnerability likelihood.
func enrichCandidateOnChainRisk(ctx context.Context, cand *RadarCandidate, minLiqUSD float64) {
	rpc := NewRPCClient(cand.RPCURL)
	code, err := rpc.GetCode(ctx, cand.ContractAddress)
	if err != nil || len(code) <= 2 || code == "0x" {
		return
	}

	// 1. On-Chain Real Liquidity Verification for 20-byte pool contracts (Uniswap V2/V3, Aerodrome, Pancake, etc.)
	if len(cand.PoolAddress) == 42 {
		if realQuoteUSD, checked := verifyOnChainPoolQuoteReserve(ctx, rpc, cand.Chain, cand.PoolAddress); checked {
			cand.RealQuoteReserveUSD = math.Round(realQuoteUSD*100) / 100
			cand.LiquidityVerified = true
			// In a balanced 50/50 AMM pool, total liquidity is ~2x quote reserve.
			// If actual hard-asset quote reserve is < $350 (or < 15% of minLiqUSD), it's fake/illiquid.
			minHardQuote := math.Max(350, minLiqUSD*0.20)
			if realQuoteUSD < minHardQuote {
				cand.FakeLiquidityReason = fmt.Sprintf("Reserva real on-chain insuficiente ($%.2f em WETH/USDC/USDT vs $%.0f reportado)", realQuoteUSD, cand.LiquidityUSD)
				return
			}
			// Clamp exaggerated API liquidity to at most 2.5x verified hard-asset reserve
			if cand.LiquidityUSD > realQuoteUSD*2.5 {
				cand.LiquidityUSD = math.Round(realQuoteUSD*2.0*100) / 100
			}
		}
	}

	minimalImpl := MinimalProxyImplementation(code)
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

	if minimalImpl != "" {
		cand.IsProxy = true
		cand.Implementation = minimalImpl
		if implCode, err := rpc.GetCode(ctx, minimalImpl); err == nil && len(implCode) > 2 {
			code = implCode
		}
	}

	clean := strings.TrimPrefix(strings.ToLower(code), "0x")
	rawFull, err := hex.DecodeString(clean)
	if err != nil || len(rawFull) == 0 {
		return
	}
	cand.CodeSizeBytes = len(rawFull)

	// Strip trailing CBOR compiler metadata so bytes inside the IPFS/Swarm hash are never misread as SELFDESTRUCT/DELEGATECALL opcodes!
	rawExec := StripSolidityCBORMetadata(rawFull)

	score := 15 // base score for active funded contract
	var signals []string
	var dangerSels []string

	if cand.LiquidityVerified {
		signals = append(signals, fmt.Sprintf("Reserva On-Chain Verificada ($%.0f USD em moeda forte)", cand.RealQuoteReserveUSD))
	}

	if minimalImpl != "" {
		signals = append(signals, fmt.Sprintf("Clone EIP-1167 com implementação fixa (Impl: %s)", shortAddr(minimalImpl)))
	} else if cand.IsProxy {
		score += 24
		signals = append(signals, fmt.Sprintf("Proxy Upgradeável EIP-1967 (Impl: %s)", shortAddr(cand.Implementation)))
	}

	// Complex custom logic vs tiny clone
	if cand.CodeSizeBytes >= 10000 {
		score += 18
		signals = append(signals, fmt.Sprintf("Bytecode Complexo (%d bytes — alta superfície de estado)", cand.CodeSizeBytes))
	} else if cand.CodeSizeBytes >= 5500 {
		score += 12
		signals = append(signals, fmt.Sprintf("Lógica Customizada (%d bytes)", cand.CodeSizeBytes))
	}

	// Liquidity tier bonus (higher bounty/extractable TVL)
	if cand.LiquidityUSD >= 50000 {
		score += 14
		signals = append(signals, fmt.Sprintf("Alta Liquidez On-Chain ($%.0f USD)", cand.LiquidityUSD))
	} else if cand.LiquidityUSD >= 10000 {
		score += 10
		signals = append(signals, fmt.Sprintf("Liquidez Ativa ($%.0f USD)", cand.LiquidityUSD))
	} else {
		score += 5
	}

	// Scan executable bytecode instructions (excluding CBOR metadata!) for PUSH4 selectors and high-risk opcodes
	selSet := map[string]bool{}
	var allSels []string
	opCounts := map[string]int{}
	for i := 0; i < len(rawExec); i++ {
		op := rawExec[i]
		if op >= 0x60 && op <= 0x7f {
			n := int(op-0x60) + 1
			if op == 0x63 && i+4 < len(rawExec) {
				sel := "0x" + hex.EncodeToString(rawExec[i+1:i+5])
				if sel != "0x00000000" && sel != "0xffffffff" && !selSet[sel] {
					selSet[sel] = true
					allSels = append(allSels, sel)
				}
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
		score += 22
		signals = append(signals, "Opcode SELFDESTRUCT executável detectado")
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

	fp, family, isClone := ComputeStructuralBytecodeFingerprint(cand.CodeSizeBytes, allSels, opCounts)
	cand.BytecodeFingerprint = fp
	cand.TemplateFamily = family
	cand.IsLaunchpadClone = isClone

	if isClone {
		// Hard-cap standard launchpad ERC20 clones (Doppler/Clanker/Plain ERC20) below the High-Risk threshold (45)
		// so Auto-Pilot never wastes 100 turns auditing a boilerplate ERC20Votes token!
		if score > 28 {
			score = 28
		}
		signals = append(signals, fmt.Sprintf("Template Padrão Detectado (%s | fingerprint=%s — rebaixado para focar em contratos DeFi customizados)", family, fp[:8]))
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
