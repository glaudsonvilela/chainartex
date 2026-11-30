package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// ReserveEvidence establishes reserve inventory, never sellability, token safety,
// USD value, or a reason to audit a public contract.
type ReserveEvidence struct {
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	Factory     string `json:"factory,omitempty"`
	QuoteToken  string `json:"quote_token,omitempty"`
	ReserveRaw  string `json:"reserve_raw,omitempty"`
	ReserveUSDC string `json:"reserve_usdc,omitempty"`
	Block       string `json:"block,omitempty"`
	BlockHash   string `json:"block_hash,omitempty"`
	ObservedAt  string `json:"observed_at"`
}

// Reviewed against the official Uniswap v2 and Circle USDC deployment lists.
// Native USDC only; no bridged assets, price constants, or name-based recognition.
var reserveDeployments = map[string]struct{ factory, usdc string }{
	"ethereum": {"0x5c69bee701ef814a2b6a3edd4b1652cb9cc5aa6f", "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48"},
	"arbitrum": {"0xf1d7cc64fb4452f05c498126312ebe29f30fbcf9", "0xaf88d065e77c8cc2239327c5edb3a432268e5831"},
	"base":     {"0x8909dc15e40173ff4699343b6eb8132c65e18ec6", "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913"},
	"optimism": {"0x0c3c1c532f1e39edf36be9fe0be1410313e074bf", "0x0b2c639c533813f4aa9d7837caf62653d097ff85"},
	"polygon":  {"0x9e5a52f57b3038f1b8eee45f28b3c1967e22799c", "0x3c499c542cef5e3811e1192ce70d8cc03d5c3359"},
}

func validMarketAddress(s string) bool {
	if len(s) != 42 || !strings.HasPrefix(s, "0x") {
		return false
	}
	b, err := hex.DecodeString(s[2:])
	return err == nil && new(big.Int).SetBytes(b).Sign() > 0
}

func VerifyMarketReserves(ctx context.Context, chain, pool, token string) (ReserveEvidence, error) {
	chain = strings.ToLower(strings.TrimSpace(chain))
	preset, ok := ChainPresets[chain]
	if !ok || !validMarketAddress(pool) || !validMarketAddress(token) {
		return ReserveEvidence{}, fmt.Errorf("rede, endereço do pool ou token inválido; IDs V4 não são endereços de pool")
	}
	return observePoolReserves(ctx, NewRPCClient(preset.RPCURL), chain, strings.ToLower(pool), strings.ToLower(token), time.Now()), nil
}

func observePoolReserves(ctx context.Context, rpc marketRPC, chain, pool, token string, now time.Time) ReserveEvidence {
	e := ReserveEvidence{Status: "indeterminate", Reason: "Consulta RPC incompleta, inválida ou sem bloco recente.", ObservedAt: now.UTC().Format(time.RFC3339)}
	deployment, ok := reserveDeployments[chain]
	if !ok || !validMarketAddress(pool) || !validMarketAddress(token) {
		e.Status = "unsupported"
		e.Reason = "Suporte inicial: Uniswap V2 com USDC nativo em Ethereum, Base, Arbitrum, Optimism e Polygon."
		return e
	}
	var chainID string
	raw, err := rpc.Call(ctx, "eth_chainId", []any{})
	if err != nil || json.Unmarshal(raw, &chainID) != nil || chainID != fmt.Sprintf("0x%x", ChainPresets[chain].ChainID) {
		return e
	}
	var block struct {
		Number    string
		Hash      string
		Timestamp string
	}
	raw, err = rpc.Call(ctx, "eth_getBlockByNumber", []any{"latest", false})
	if err != nil || json.Unmarshal(raw, &block) != nil || !validRPCQuantity(block.Number) || !validRPCQuantity(block.Timestamp) {
		return e
	}
	hash, err := hex.DecodeString(strings.TrimPrefix(block.Hash, "0x"))
	ts, ok := new(big.Int).SetString(strings.TrimPrefix(block.Timestamp, "0x"), 16)
	if err != nil || len(hash) != 32 || !strings.HasPrefix(block.Hash, "0x") || !ok || !ts.IsInt64() || now.Unix()-ts.Int64() > 180 || ts.Int64() > now.Unix()+30 {
		return e
	}
	e.Block, e.BlockHash = block.Number, block.Hash
	// EIP-1898 prevents calls crossing a reorg; unsupported RPCs fail closed.
	ref := map[string]any{"blockHash": block.Hash, "requireCanonical": true}
	call := func(to, data string, words int) ([]*big.Int, error) {
		r, err := rpc.Call(ctx, "eth_call", []any{map[string]any{"to": to, "data": data}, ref})
		var encoded string
		if err != nil || json.Unmarshal(r, &encoded) != nil || len(encoded) != 2+64*words || !strings.HasPrefix(encoded, "0x") {
			return nil, fmt.Errorf("invalid RPC result")
		}
		bytes, err := hex.DecodeString(encoded[2:])
		if err != nil {
			return nil, err
		}
		out := make([]*big.Int, words)
		for i := range out {
			out[i] = new(big.Int).SetBytes(bytes[i*32 : (i+1)*32])
		}
		return out, nil
	}
	address := func(to, selector string) (string, error) {
		w, err := call(to, selector, 1)
		if err != nil || w[0].BitLen() > 160 {
			return "", fmt.Errorf("invalid address")
		}
		return fmt.Sprintf("0x%040x", w[0]), nil
	}
	factory, err := address(pool, "0xc45a0155")
	if err != nil {
		return e
	}
	if factory != deployment.factory {
		e.Status = "unsupported"
		e.Reason = "Fábrica fora da lista revisada de Uniswap V2."
		return e
	}
	t0, err := address(pool, "0x0dfe1681")
	if err != nil {
		return e
	}
	t1, err := address(pool, "0xd21220a7")
	if err != nil {
		return e
	}
	if t0 == t1 || !validMarketAddress(t0) || !validMarketAddress(t1) {
		return e
	}
	quoteIndex := 0
	if t0 == deployment.usdc && t1 == token {
		quoteIndex = 0
	} else if t1 == deployment.usdc && t0 == token {
		quoteIndex = 1
	} else {
		e.Status = "unsupported"
		e.Reason = "O par não corresponde ao token informado e USDC nativo."
		return e
	}
	pair, err := address(factory, "0xe6a43905"+strings.Repeat("0", 24)+t0[2:]+strings.Repeat("0", 24)+t1[2:])
	if err != nil {
		return e
	}
	if pair != pool {
		e.Status = "inconsistent"
		e.Reason = "A fábrica reconhecida não confirma esse pool para o par."
		return e
	}
	decimals, err := call(deployment.usdc, "0x313ce567", 1)
	if err != nil || decimals[0].Cmp(big.NewInt(6)) != 0 {
		return e
	}
	reserves, err := call(pool, "0x0902f1ac", 3)
	if err != nil || reserves[0].BitLen() > 112 || reserves[1].BitLen() > 112 || reserves[2].BitLen() > 32 {
		return e
	}
	for i, addr := range []string{t0, t1} {
		balance, err := call(addr, "0x70a08231"+strings.Repeat("0", 24)+pool[2:], 1)
		if err != nil {
			return e
		}
		if balance[0].Cmp(reserves[i]) < 0 {
			e.Status = "inconsistent"
			e.Reason = "Saldo atual inferior à reserva registrada; pool excluído."
			return e
		}
	}
	e.Factory, e.QuoteToken = factory, deployment.usdc
	e.ReserveRaw = reserves[quoteIndex].String()
	e.ReserveUSDC = new(big.Rat).SetFrac(reserves[quoteIndex], big.NewInt(1000000)).FloatString(6)
	if reserves[0].Sign() == 0 || reserves[1].Sign() == 0 {
		e.Status = "empty"
		e.Reason = "Uma das reservas do par está zerada."
		return e
	}
	e.Status = "observed"
	e.Reason = "Reservas V2 e saldos conferidos no mesmo bloco. USDC em unidades, sem conversão para USD. Não comprova venda, segurança ou permanência da liquidez."
	return e
}

func reserveMeetsMinimum(e ReserveEvidence, minimum int64) bool {
	raw, ok := new(big.Int).SetString(e.ReserveRaw, 10)
	return e.Status == "observed" && minimum > 0 && ok && raw.Sign() > 0 && raw.Cmp(new(big.Int).Mul(big.NewInt(minimum), big.NewInt(1000000))) >= 0
}

func filterReserveReports(reports []RadarCandidate, filter RadarFilter) ([]RadarCandidate, map[string]int) {
	final := make([]RadarCandidate, 0, len(reports))
	excluded := map[string]int{}
	for _, c := range reports {
		if filter.LiquidityMode == "reserve_usdc" {
			if c.ReserveEvidence == nil {
				excluded["indeterminate"]++
				continue
			}
			if !reserveMeetsMinimum(*c.ReserveEvidence, filter.MinReserveUSDC) {
				reason := c.ReserveEvidence.Status
				if reason == "observed" {
					reason = "below_minimum"
				}
				excluded[reason]++
				continue
			}
		}
		final = append(final, c)
	}
	return final, excluded
}
