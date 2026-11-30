package evm

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

type fixtureMarketRPC struct {
	calls int
	bad   string
	fail  bool
	t     *testing.T
}

func (r *fixtureMarketRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method == "eth_blockNumber" {
		return json.RawMessage(`"0x42"`), nil
	}
	r.calls++
	if params.([]any)[1] != "0x42" {
		r.t.Fatal("unpinned block")
	}
	if r.calls == 2 {
		if r.fail {
			return nil, errors.New("RPC unavailable")
		}
		if r.bad != "" {
			b, _ := json.Marshal(r.bad)
			return b, nil
		}
	}
	b, _ := json.Marshal("0x" + strings.Repeat("0", 63) + "1")
	return b, nil
}
func TestMarketObservationIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name, bad string
		fail      bool
		status    string
	}{
		{"complete", "", false, "observed"}, {"partial", "", true, "indeterminate"},
		{"empty", "0x", false, "indeterminate"}, {"malformed", "0x" + strings.Repeat("g", 64), false, "indeterminate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := RadarCandidate{Chain: "base", PoolAddress: "0x" + strings.Repeat("1", 40), LiquidityUSD: 999999, LiquidityVerified: true, RealQuoteReserveUSD: 55}
			observeQuoteBalances(context.Background(), &fixtureMarketRPC{bad: tc.bad, fail: tc.fail, t: t}, &c)
			if c.LiquidityVerified || c.RealQuoteReserveUSD != 0 || c.LiquidityUSD != 999999 || c.LiquidityStatus != "reported" || c.ObservationStatus != tc.status || c.FakeLiquidityReason != "" {
				t.Fatalf("dishonest market observation: %+v", c)
			}
			if c.QuoteBalances[0].RawBalance != "1" {
				t.Fatal("raw balance lost")
			}
			if tc.status == "indeterminate" && c.QuoteBalances[1].RawBalance != "" {
				t.Fatal("failure became zero")
			}
		})
	}
}
func TestMarketUnsupportedPoolIndeterminate(t *testing.T) {
	c := RadarCandidate{Chain: "base", PoolAddress: "0x" + strings.Repeat("1", 64)}
	observeQuoteBalances(context.Background(), nil, &c)
	if c.ObservationStatus != "indeterminate" || c.LiquidityVerified {
		t.Fatal(c)
	}
}

func TestMarketReportsPreserveSourceAndPool(t *testing.T) {
	a := RadarCandidate{Chain: "base", ContractAddress: "0x" + strings.Repeat("1", 40), PoolAddress: "pool-a", Source: "one", LiquidityUSD: 1000}
	b := a
	b.Source = "two"
	b.LiquidityUSD = 999999
	c := a
	c.PoolAddress = "pool-b"
	invalid := a
	invalid.LiquidityUSD = math.NaN()
	got := normalizeMarketReports([]RadarCandidate{b, a, c, a, invalid})
	if len(got) != 3 {
		t.Fatal(got)
	}
	if got[0].LiquidityUSD != 1000 || got[1].LiquidityUSD != 999999 || got[0].ID == got[1].ID {
		t.Fatal("provider claims conflated", got)
	}
}
