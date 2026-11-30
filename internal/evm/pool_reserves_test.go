package evm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type reserveRPCFixture struct {
	t      *testing.T
	values map[string]string
	failAt int
	calls  int
}

func (f *reserveRPCFixture) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	f.calls++
	if f.calls == f.failAt {
		return nil, errors.New("RPC unavailable")
	}
	if method == "eth_chainId" {
		return json.Marshal(f.values["chain"])
	}
	if method == "eth_getBlockByNumber" {
		return json.Marshal(map[string]string{"number": "0x42", "hash": "0x" + strings.Repeat("a", 64), "timestamp": f.values["timestamp"]})
	}
	p := params.([]any)
	ref := p[1].(map[string]any)
	if ref["blockHash"] != "0x"+strings.Repeat("a", 64) || ref["requireCanonical"] != true {
		f.t.Fatal("unbound block", ref)
	}
	call := p[0].(map[string]any)
	key := call["to"].(string) + ":" + call["data"].(string)
	val, ok := f.values[key]
	if !ok {
		f.t.Fatal("unexpected call", key)
	}
	return json.Marshal(val)
}
func word(n int64) string      { return fmt.Sprintf("%064x", n) }
func addrWord(a string) string { return "0x" + strings.Repeat("0", 24) + a[2:] }
func newReserveFixture(t *testing.T) (*reserveRPCFixture, string, string) {
	pool := "0x" + strings.Repeat("1", 40)
	token := "0x" + strings.Repeat("2", 40)
	d := reserveDeployments["base"]
	f := &reserveRPCFixture{t: t, values: map[string]string{
		"chain": "0x2105", "timestamp": "0x6553f100",
		pool + ":0xc45a0155": addrWord(d.factory),
		pool + ":0x0dfe1681": addrWord(token),
		pool + ":0xd21220a7": addrWord(d.usdc),
		d.factory + ":0xe6a43905" + strings.Repeat("0", 24) + token[2:] + strings.Repeat("0", 24) + d.usdc[2:]: addrWord(pool),
		d.usdc + ":0x313ce567": "0x" + word(6),
		pool + ":0x0902f1ac":   "0x" + word(100) + word(1000000000) + word(1),
		token + ":0x70a08231" + strings.Repeat("0", 24) + pool[2:]:  "0x" + word(100),
		d.usdc + ":0x70a08231" + strings.Repeat("0", 24) + pool[2:]: "0x" + word(5000000000),
	}}
	return f, pool, token
}
func TestReserveInventory(t *testing.T) {
	f, pool, token := newReserveFixture(t)
	e := observePoolReserves(context.Background(), f, "base", pool, token, time.Unix(1700000000, 0))
	if e.Status != "observed" || e.ReserveUSDC != "1000.000000" || !reserveMeetsMinimum(e, 1000) || reserveMeetsMinimum(e, 1001) {
		t.Fatal(e)
	}
	// A donation made balance=5000; it must not increase the 1000 recorded reserve.
}
func TestReserveFailureNeverPasses(t *testing.T) {
	for n := 1; n <= 10; n++ {
		f, pool, token := newReserveFixture(t)
		f.failAt = n
		e := observePoolReserves(context.Background(), f, "base", pool, token, time.Unix(1700000000, 0))
		if e.Status != "indeterminate" || reserveMeetsMinimum(e, 1) {
			t.Fatalf("call %d %+v", n, e)
		}
	}
}
func TestReserveRejectsMisleadingPools(t *testing.T) {
	for _, test := range []struct {
		name, status string
		mutate       func(*reserveRPCFixture, string, string)
	}{
		{"stale", "indeterminate", func(f *reserveRPCFixture, p, tok string) { f.values["timestamp"] = "0x1" }},
		{"wrong_chain", "indeterminate", func(f *reserveRPCFixture, p, tok string) { f.values["chain"] = "0x1" }},
		{"wrong_factory", "unsupported", func(f *reserveRPCFixture, p, tok string) { f.values[p+":0xc45a0155"] = addrWord(tok) }},
		{"spoofed_token", "unsupported", func(f *reserveRPCFixture, p, tok string) { f.values[p+":0xd21220a7"] = addrWord(p) }},
		{"unregistered_pair", "inconsistent", func(f *reserveRPCFixture, p, tok string) {
			for k := range f.values {
				if strings.Contains(k, ":0xe6a43905") {
					f.values[k] = addrWord(tok)
				}
			}
		}},
		{"empty", "empty", func(f *reserveRPCFixture, p, tok string) {
			f.values[p+":0x0902f1ac"] = "0x" + word(0) + word(0) + word(1)
		}},
		{"unbacked", "inconsistent", func(f *reserveRPCFixture, p, tok string) {
			f.values[tok+":0x70a08231"+strings.Repeat("0", 24)+p[2:]] = "0x" + word(99)
		}},
		{"malformed", "indeterminate", func(f *reserveRPCFixture, p, tok string) { f.values[p+":0x0902f1ac"] = "0x" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, pool, token := newReserveFixture(t)
			test.mutate(f, pool, token)
			e := observePoolReserves(context.Background(), f, "base", pool, token, time.Unix(1700000000, 0))
			if e.Status != test.status || reserveMeetsMinimum(e, 1) {
				t.Fatal(e)
			}
		})
	}
}
func TestUnsupportedReserveDoesNotCallRPC(t *testing.T) {
	for _, chain := range []string{"bsc", "base"} {
		e := observePoolReserves(context.Background(), nil, chain, "0x"+strings.Repeat("1", 64), "0x"+strings.Repeat("2", 40), time.Now())
		if e.Status != "unsupported" {
			t.Fatal(e)
		}
	}
}

func TestReserveFilterDoesNotTrustReportedUSD(t *testing.T) {
	reports := []RadarCandidate{
		{ID: "valid", LiquidityUSD: 0, ReserveEvidence: &ReserveEvidence{Status: "observed", ReserveRaw: "1000000000"}},
		{ID: "reported-only", LiquidityUSD: 999999999},
		{ID: "low", LiquidityUSD: 999999999, ReserveEvidence: &ReserveEvidence{Status: "observed", ReserveRaw: "999999999"}},
		{ID: "rpc-failed", LiquidityUSD: 999999999, ReserveEvidence: &ReserveEvidence{Status: "indeterminate", ReserveRaw: "999999999999"}},
		{ID: "v4", LiquidityUSD: 999999999, ReserveEvidence: &ReserveEvidence{Status: "unsupported"}},
	}
	passed, excluded := filterReserveReports(reports, RadarFilter{LiquidityMode: "reserve_usdc", MinReserveUSDC: 1000})
	if len(passed) != 1 || passed[0].ID != "valid" || excluded["indeterminate"] != 2 || excluded["below_minimum"] != 1 || excluded["unsupported"] != 1 {
		t.Fatal(passed, excluded)
	}
}

func TestReserveDeploymentAddresses(t *testing.T) {
	for chain, d := range reserveDeployments {
		if !validMarketAddress(d.factory) || !validMarketAddress(d.usdc) || ChainPresets[chain].ChainID == 0 {
			t.Fatal(chain, d)
		}
	}
}
