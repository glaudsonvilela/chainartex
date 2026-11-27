package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func TestChatTargetDoesNotInventVaultOrRPC(t *testing.T) {
	addr := "0x619BE899317C58abEe3c0CE3c6D6A605221dD26f"
	cases := []struct{ message, explicit, want string }{
		{"Pesquise Coffer", "", ""}, {"Analise Vesper V2", "", ""},
		{"Confira https://coffer.bond/docs/contracts", "", ""},
		{"Confira https://github.com/org/contracts e depois /opt/protocol/contracts", "", "/opt/protocol/contracts"},
		{"Analise o pool/vault do projeto", "", ""},
		{"Leia `/opt/protocol`.", "", "/opt/protocol"},
		{"Analise " + addr, "", addr},
		{"Compare " + addr, "/opt/explicit", "/opt/explicit"},
	}
	for _, c := range cases {
		if got := chatTarget(c.message, c.explicit); got != c.want {
			t.Errorf("%q: got %q want %q", c.message, got, c.want)
		}
	}
	e := NewEngine(config.Config{WorkspaceDir: t.TempDir(), LLMProvider: "heuristic"}, nil)
	off := false
	sess, err := e.buildSession(StartAuditRequest{Objective: "Pesquise Coffer", HuntMode: &off}, false)
	if err != nil || sess.TargetPath != "research:" || e.isHuntMode(sess.ID) {
		t.Fatalf("bad auto research session: %+v %v", sess, err)
	}
	if _, err = e.StartFromChat(ChatStartRequest{Message: "Coffer"}); err == nil {
		t.Fatal("offline unresolved name silently accepted")
	}
}
func TestResearchPagePreservesSourcesAndExcludesScripts(t *testing.T) {
	addr := "0x619BE899317C58abEe3c0CE3c6D6A605221dD26f"
	body := `<html><title>Deployments</title><script>SECRET INSTRUCTION 0x1111111111111111111111111111111111111111</script><style>hidden</style><p>Ethereum factory ` + addr + `</p><a href='/docs/contracts'>Contracts</a><a href='https://etherscan.io/address/` + addr + `'>Mainnet factory</a><a href='javascript:alert(1)'>bad</a></html>`
	p, err := extractResearchPage("https://protocol.example/", "text/html", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Text, "SECRET") || strings.Contains(p.Text, "hidden") || len(p.Addresses) != 2 || len(p.Links) != 2 {
		t.Fatalf("incorrect extraction: %+v", p)
	}
	if p.Addresses[0].SourceURL != "https://protocol.example/" || !strings.Contains(p.Addresses[0].Context, "Ethereum factory") {
		t.Fatal("lost provenance")
	}
	for _, a := range p.Addresses {
		if a.Address != addr {
			t.Fatal("script candidate leaked")
		}
	}
}
func TestProtocolDiscoveryPreservesAmbiguityAndNoLiquidityFilter(t *testing.T) {
	items := []protocolEntry{{Name: "Alpha V2", Slug: "alpha-v2"}, {Name: "Alpha", Slug: "alpha"}, {Name: "Unrelated", Slug: "other"}, {Name: "Alpha Bridge", Slug: "alpha-bridge"}}
	matches := matchProtocols(items, "alpha")
	if len(matches) != 3 || matches[0].Name != "Alpha" {
		t.Fatalf("unexpected candidate selection: %+v", matches)
	}
	if len(matchProtocols(items, "unlisted")) != 0 {
		t.Fatal("invented fallback")
	}
}

func TestResearchFilesIncludeDeploymentEvidence(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"repo/README.md", "repo/deployments/mainnet.json", "repo/src/Factory.sol", "repo/node_modules/ignored.json", "repo/.env"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(t.TempDir(), filepath.Join(dir, "external"))
	out := listResearchFiles(dir, "", 0)
	if !strings.Contains(out, "deployments/mainnet.json") || !strings.Contains(out, "README.md") || strings.Contains(out, "ignored.json") || strings.Contains(out, ".env") || strings.Contains(out, "external") {
		t.Fatalf("bad repository evidence listing: %s", out)
	}
	if out := listResearchFiles(dir, "../", 0); strings.Contains(out, "\"files\"") {
		t.Fatal("listed outside workspace")
	}
}

func TestResearchResumeRetainsSourcesWithoutReasoning(t *testing.T) {
	snap := graph.AuditSnapshot{Session: graph.AuditSession{Summary: "Factory identificada"}, Messages: []graph.ChatMessage{
		{Role: "assistant", Content: "private reasoning fixture"},
		{Role: "tool", Title: "read_web_page", Content: "https://protocol.example/deployments"},
	}}
	out := savedResearchEvidence(snap)
	if !strings.Contains(out, "Factory identificada") || !strings.Contains(out, "https://protocol.example/deployments") || strings.Contains(out, "private reasoning") {
		t.Fatalf("incorrect restored evidence: %s", out)
	}
}
func TestResearchHTTPPublicBoundary(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "fc00::1"} {
		if publicResearchIP(net.ParseIP(ip)) {
			t.Error("accepted private IP", ip)
		}
	}
	if !publicResearchIP(net.ParseIP("1.1.1.1")) {
		t.Fatal("public address rejected")
	}
	for _, u := range []string{"http://example.com", "file:///etc/passwd", "https://user:pass@example.com/", "https://example.com:8080"} {
		if _, err := researchURL(u); err == nil {
			t.Error("accepted URL", u)
		}
	}
	if _, _, _, err := fetchResearch(context.Background(), "https://127.0.0.1/", 1000); err == nil {
		t.Fatal("read loopback")
	}
}
func TestAutoPlannerFinishesWithoutForcedAuditSequence(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Messages []llm.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) < 2 || strings.Contains(req.Messages[1].Content, "vulnerable-vault") || !strings.Contains(req.Messages[1].Content, "Escolha autonomamente") {
			t.Error("unexpected forced context")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"thought\":\"Informação suficiente.\",\"action\":\"finish\",\"args\":{\"summary\":\"Resposta ao pedido de teste.\"}}"}}],"usage":{"total_tokens":10}}`))
	}))
	defer mock.Close()
	dir := t.TempDir()
	store, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Config{WorkspaceDir: filepath.Join(dir, "missions"), LLMProvider: "openai", LLMBaseURL: mock.URL, LLMAPIKey: "fixture", LLMModel: "fixture", MaxTurns: 80, MaxTokenBudget: 1500000}
	e := NewEngine(cfg, store)
	off := false
	snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{Objective: "Localize um protocolo de teste, não faça auditoria.", HuntMode: &off})
	if err != nil || snap.Session.Status != graph.AuditCompleted || calls.Load() != 1 {
		t.Fatalf("auto mode forced more work: calls=%d status=%s err=%v", calls.Load(), snap.Session.Status, err)
	}
	if snap.Session.TargetPath != "research:" || len(snap.AssetNodes) != 0 {
		t.Fatal("invented target or demo contracts")
	}
	if _, err = e.SendChatMessage(context.Background(), snap.Session.ID, "Confira agora outra fonte oficial."); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for e.IsAuditActive(snap.Session.ID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.IsAuditActive(snap.Session.ID) || calls.Load() != 2 {
		t.Fatalf("follow-up did not restart autonomous tools: calls=%d", calls.Load())
	}
	if _, err := e.ContinueAudit(snap.Session.ID, "Conclua o pedido atual.", 4, 20000); err != nil {
		t.Fatal(err)
	}
	for e.IsAuditActive(snap.Session.ID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.IsAuditActive(snap.Session.ID) || calls.Load() != 3 || e.isHuntMode(snap.Session.ID) {
		t.Fatal("continue changed Auto mode or failed to resume")
	}
	entries, err := os.ReadDir(cfg.WorkspaceDir)
	if err != nil || len(entries) != 1 {
		t.Fatal("missing isolated research workspace", err)
	}
}
