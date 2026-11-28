package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestResearchRelevance(t *testing.T) {
	cases := []struct {
		query, link, title string
		want               bool
	}{
		{`"0x5dbd43785954d43c1643a0caf2ecef9e0056ff13"`, "https://ge.globo.com/futebol", "Tabela do campeonato", false},
		{`site:github.com/ourzora/coins "contractVersion" "2.6.0"`, "https://web.whatsapp.com", "WhatsApp", false},
		{`site:github.com/ourzora "contractVersion"`, "https://github.com.evil.example/ourzora", "contractVersion", false},
		{`site:github.com/ourzora "contractVersion"`, "https://github.com/ourzora/zora-protocol", "contractVersion", true},
		{`"0x5dbd43785954d43c1643a0caf2ecef9e0056ff13"`, "https://example.org/contracts/0x5dbd43785954d43c1643a0caf2ecef9e0056ff13", "Contract", true},
	}
	for _, c := range cases {
		if got := relevantResearchResult(c.query, c.link, c.title, ""); got != c.want {
			t.Errorf("%s: got %v", c.link, got)
		}
	}
}

func TestRepositorySearchRejectsCodeQuery(t *testing.T) {
	e := &Engine{}
	got := e.toolSearchGitHub(context.Background(), "org:ourzora coins Coin.sol")
	if !strings.Contains(got, "não arquivos") {
		t.Fatal(got)
	}
}

type reconTransport func(*http.Request) (*http.Response, error)

func (f reconTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubSearchPreservesHTTPFailure(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = reconTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"message":"rate limit"}`)), Header: make(http.Header)}, nil
	})
	got := (&Engine{}).toolSearchGitHub(context.Background(), "org:ourzora coins")
	if !strings.Contains(got, "HTTP 403") || strings.Contains(got, "Nenhum repositório") {
		t.Fatal(got)
	}
}
