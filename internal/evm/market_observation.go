package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/big"
	"sort"
	"strings"
	"time"
)

// QuoteBalance is an ERC-20 balance observation, not a reserve or USD valuation.
// Tokens may be unrelated to the pool and balances may include donations.
type QuoteBalance struct {
	Token      string `json:"token"`
	RawBalance string `json:"raw_balance,omitempty"`
	Decimals   int    `json:"decimals"` // configured token metadata, not queried
	Status     string `json:"status"`
}

type marketRPC interface {
	Call(context.Context, string, any) (json.RawMessage, error)
}

func observeMarketCandidate(ctx context.Context, cand *RadarCandidate) {
	observeQuoteBalances(ctx, NewRPCClient(cand.RPCURL), cand)
}

// No price constants, balance doubling, risk ranking or audit initiation.
func observeQuoteBalances(ctx context.Context, rpc marketRPC, cand *RadarCandidate) {
	cand.LiquidityStatus = "reported"
	cand.LiquidityVerified = false
	cand.RealQuoteReserveUSD = 0
	cand.FakeLiquidityReason = ""
	cand.RiskScore, cand.RiskLevel = 0, "not_assessed"
	cand.RiskSignals, cand.DangerSelectors = nil, nil
	cand.QuoteBalances = nil
	cand.ObservedBlock, cand.ObservedAt = "", ""
	cand.ObservationStatus = "indeterminate"
	cand.ObservationReason = "Saldos não determinam liquidez utilizável nem valor em USD."
	pool := strings.TrimPrefix(strings.ToLower(cand.PoolAddress), "0x")
	if b, err := hex.DecodeString(pool); err != nil || len(b) != 20 || !strings.HasPrefix(cand.PoolAddress, "0x") {
		return
	}
	quotes := chainTrustedQuoteAssets[strings.ToLower(cand.Chain)]
	if len(quotes) == 0 {
		return
	}
	blockRaw, err := rpc.Call(ctx, "eth_blockNumber", []any{})
	var block string
	if err != nil || json.Unmarshal(blockRaw, &block) != nil || !validRPCQuantity(block) {
		return
	}
	cand.ObservedBlock = block
	allObserved := true
	for _, q := range quotes {
		observation := QuoteBalance{Token: q.Address, Decimals: q.Decimals, Status: "indeterminate"}
		raw, err := rpc.Call(ctx, "eth_call", []any{map[string]any{"to": q.Address, "data": "0x70a08231" + strings.Repeat("0", 24) + pool}, block})
		var value string
		if err == nil && json.Unmarshal(raw, &value) == nil && strings.HasPrefix(value, "0x") && len(value) == 66 {
			if bytes, err := hex.DecodeString(value[2:]); err == nil {
				observation.RawBalance = new(big.Int).SetBytes(bytes).String()
				observation.Status = "observed"
			}
		}
		if observation.Status != "observed" {
			allObserved = false
		}
		cand.QuoteBalances = append(cand.QuoteBalances, observation)
	}
	cand.ObservedAt = time.Now().UTC().Format(time.RFC3339)
	if allObserved {
		cand.ObservationStatus = "observed"
	} else {
		cand.ObservationReason = "Consulta incompleta ou inválida; valores ausentes são indeterminados, não zero."
	}
}

func validRPCQuantity(value string) bool {
	if !strings.HasPrefix(value, "0x") || len(value) < 3 || (len(value) > 3 && value[2] == '0') {
		return false
	}
	_, ok := new(big.Int).SetString(value[2:], 16)
	return ok && !strings.ContainsAny(value[2:], "+-")
}

// Keep independent sources/pools separate instead of selecting the largest USD claim.
func normalizeMarketReports(reports []RadarCandidate) []RadarCandidate {
	unique := map[string]RadarCandidate{}
	for _, item := range reports {
		addr := strings.ToLower(strings.TrimSpace(item.ContractAddress))
		if len(addr) != 42 || !strings.HasPrefix(addr, "0x") || knownQuoteTokens[addr] {
			continue
		}
		if _, err := hex.DecodeString(addr[2:]); err != nil {
			continue
		}
		// Malformed provider amounts are not eligible reported market values.
		if math.IsNaN(item.LiquidityUSD) || math.IsInf(item.LiquidityUSD, 0) || item.LiquidityUSD < 0 {
			continue
		}
		item.ContractAddress = addr
		item.PoolAddress = strings.ToLower(strings.TrimSpace(item.PoolAddress))
		item.ID = strings.ToLower(item.Chain) + ":" + addr + ":" + item.PoolAddress + ":" + item.Source
		if _, exists := unique[item.ID]; !exists {
			unique[item.ID] = item
		}
	}
	result := make([]RadarCandidate, 0, len(unique))
	for _, item := range unique {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
