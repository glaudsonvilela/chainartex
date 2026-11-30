package api

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"

	"chainartex/internal/agent"
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

type Server struct {
	cfg    config.Config
	store  *storage.Store
	engine *agent.Engine
	mux    *http.ServeMux
}

func NewServer(cfg config.Config, store *storage.Store, engine *agent.Engine) *Server {
	s := &Server{
		cfg:    cfg,
		store:  store,
		engine: engine,
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.withAuthAndCORS(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/config", s.handleConfig)
	s.mux.HandleFunc("GET /api/audits", s.handleListAudits)
	s.mux.HandleFunc("POST /api/audits", s.handleCreateAudit)
	s.mux.HandleFunc("POST /api/local-verifications", s.handleLocalVerification)
	s.mux.HandleFunc("POST /api/chat/start", s.handleChatStart)
	s.mux.HandleFunc("POST /api/chat/network", s.handleChatNetwork)
	s.mux.HandleFunc("GET /api/audits/{id}", s.handleGetAudit)
	s.mux.HandleFunc("GET /api/audits/{id}/delta", s.handleGetAuditDelta)
	s.mux.HandleFunc("DELETE /api/audits/{id}", s.handleDeleteAudit)
	s.mux.HandleFunc("POST /api/audits/{id}/chat", s.handleAuditChat)
	s.mux.HandleFunc("GET /api/audits/{id}/stream", s.handleStreamAudit)
	s.mux.HandleFunc("GET /api/audits/{id}/activity", s.handleLLMActivity)
	s.mux.HandleFunc("GET /api/audits/{id}/campaign", s.handleCampaign)
	s.mux.HandleFunc("POST /api/audits/{id}/approve", s.handleApproveAudit)
	s.mux.HandleFunc("POST /api/audits/{id}/stop", s.handleStopAudit)
	s.mux.HandleFunc("POST /api/audits/{id}/continue", s.handleContinueAudit)
	s.mux.HandleFunc("GET /api/audits/{id}/report", s.handleReportAudit)
	s.mux.HandleFunc("GET /api/audits/{id}/invariants", s.handleInvariantsAudit)
	s.mux.HandleFunc("GET /api/radar/scan", s.handleRadarScan)
	s.mux.HandleFunc("POST /api/radar/scan", s.handleRadarScan)
	s.mux.HandleFunc("POST /api/radar/audit", s.handleRadarAudit)
	s.mux.HandleFunc("GET /api/radar/autopilot", s.handleRadarAutoPilot)
	s.mux.HandleFunc("POST /api/radar/autopilot", s.handleRadarAutoPilot)
}

func diskFreeMB(path string) int64 {
	if strings.TrimSpace(path) == "" {
		path = "."
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return -1
	}
	return int64(st.Bavail*uint64(st.Bsize)) / (1024 * 1024)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := true
	if s.store != nil {
		if err := s.store.Ping(r.Context()); err != nil {
			dbOK = false
		}
	}
	wsFreeMB := diskFreeMB(s.cfg.WorkspaceDir)
	rootFreeMB := diskFreeMB("/")
	llmReady := llm.NewClient(s.cfg.LLMProvider, s.cfg.LLMBaseURL, s.cfg.LLMAPIKey, s.cfg.LLMModel).Enabled()
	activeMissions := 0
	if s.engine != nil {
		activeMissions = s.engine.ActiveMissionCount()
	}

	status := "ok"
	if !dbOK || (wsFreeMB >= 0 && wsFreeMB < 256) {
		status = "degraded"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                   status,
		"service":                  "chainartex",
		"db_ok":                    dbOK,
		"disk_workspace_free_mb":   wsFreeMB,
		"disk_root_free_mb":        rootFreeMB,
		"llm_configured":           llmReady,
		"llm_provider":             s.cfg.LLMProvider,
		"llm_model":                s.cfg.LLMModel,
		"reasoning_budget":         s.cfg.ReasoningBudget,
		"model_fallback_disabled":  s.cfg.DisableModelFallback,
		"reasoning_effort":         s.cfg.ReasoningEffort,
		"fast_workers":             s.cfg.FastWorkers,
		"fast_planner":             s.cfg.FastPlanner,
		"fast_llm_model":           s.cfg.FastLLMModel,
		"fast_reasoning_budget":    s.cfg.FastReasoningBudget,
		"fast_max_output_tokens":   s.cfg.FastMaxOutputTokens,
		"fallback_providers_count": len(s.cfg.FallbackProviders),
		"active_missions":          activeMissions,
		"auth_enabled":             strings.TrimSpace(s.cfg.APIToken) != "",
		"running_as_root":          os.Geteuid() == 0,
		"sandbox_mode":             s.cfg.SandboxMode,
		"tools": map[string]bool{
			"foundry":  s.cfg.FoundryBinDir != "",
			"slither":  s.cfg.SlitherBin != "",
			"aderyn":   s.cfg.AderynBin != "",
			"heimdall": s.cfg.HeimdallBin != "",
			"halmos":   s.cfg.HalmosBin != "",
		},
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"llm_provider":             s.cfg.LLMProvider,
		"llm_model":                s.cfg.LLMModel,
		"reasoning_budget":         s.cfg.ReasoningBudget,
		"model_fallback_disabled":  s.cfg.DisableModelFallback,
		"reasoning_effort":         s.cfg.ReasoningEffort,
		"fast_workers":             s.cfg.FastWorkers,
		"fast_planner":             s.cfg.FastPlanner,
		"fast_llm_model":           s.cfg.FastLLMModel,
		"fast_reasoning_budget":    s.cfg.FastReasoningBudget,
		"fast_max_output_tokens":   s.cfg.FastMaxOutputTokens,
		"fast_reasoning_effort":    s.cfg.FastReasoningEffort,
		"compaction_window":        s.cfg.CompactionWindow,
		"fallback_providers_count": len(s.cfg.FallbackProviders),
		"auth_enabled":             strings.TrimSpace(s.cfg.APIToken) != "",
		"sandbox_mode":             s.cfg.SandboxMode,
		"llm_configured":           llm.NewClient(s.cfg.LLMProvider, s.cfg.LLMBaseURL, s.cfg.LLMAPIKey, s.cfg.LLMModel).Enabled(),
		"system_prompt_sha256":     llm.SystemPromptSHA256(),
		"token_economy":            llm.TokenEconomyConfig(),
		"llm_reliability":          llm.ReliabilityConfig(),
		"max_turns":                s.cfg.MaxTurns,
		"max_token_budget":         s.cfg.MaxTokenBudget,
		"require_approval":         s.cfg.RequireApproval,
		"execution":                map[string]any{"terminal_enabled": s.cfg.AllowTerminal, "root": os.Geteuid() == 0, "web_research": true, "sandbox_mode": s.cfg.SandboxMode},
		"default_rpc":              s.cfg.DefaultRPCURL,
		"tools": map[string]bool{
			"foundry":  s.cfg.FoundryBinDir != "",
			"slither":  s.cfg.SlitherBin != "",
			"aderyn":   s.cfg.AderynBin != "",
			"heimdall": s.cfg.HeimdallBin != "",
			"halmos":   s.cfg.HalmosBin != "",
		},
	})
}

func (s *Server) handleListAudits(w http.ResponseWriter, r *http.Request) {
	audits, err := s.store.ListAudits()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	type auditListItem struct {
		graph.AuditSession
		CanDelete bool `json:"can_delete"`
	}
	items := make([]auditListItem, 0, len(audits))
	for _, audit := range audits {
		items = append(items, auditListItem{audit, !s.engine.IsAuditActive(audit.ID)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"audits": items})
}

func (s *Server) handleDeleteAudit(w http.ResponseWriter, r *http.Request) {
	err := s.engine.DeleteAudit(r.PathValue("id"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, http.StatusNotFound, "Missão não encontrada.")
	case errors.Is(err, agent.ErrAuditActive):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "Não foi possível excluir a missão.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleCreateAudit(w http.ResponseWriter, r *http.Request) {
	var req agent.StartAuditRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.TargetPath == "" {
		writeErr(w, http.StatusBadRequest, "target_path is required")
		return
	}
	sess, err := s.engine.StartAudit(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleChatStart(w http.ResponseWriter, r *http.Request) {
	var req agent.ChatStartRequest
	if !decodeChatRequest(w, r, &req) {
		return
	}
	sess, err := s.engine.StartFromChat(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleAuditChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Message     string                     `json:"message"`
		Attachments []agent.MarkdownAttachment `json:"attachments,omitempty"`
	}
	if !decodeChatRequest(w, r, &body) {
		return
	}
	message, err := agent.ComposeChatMessage(body.Message, body.Attachments)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := s.engine.SendChatMessage(r.Context(), id, message)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, msg)
}

func decodeChatRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	// JSON escaping may expand each input byte up to six characters.
	r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
	decoder := json.NewDecoder(r.Body)
	err := decoder.Decode(target)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			if trailing == nil {
				err = fmt.Errorf("trailing JSON")
			} else {
				err = trailing
			}
		}
	}
	if err == nil {
		return true
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		writeErr(w, http.StatusRequestEntityTooLarge, "Mensagem e anexos excedem o tamanho máximo da requisição.")
	} else {
		writeErr(w, http.StatusBadRequest, "JSON inválido na mensagem.")
	}
	return false
}

func (s *Server) handleGetAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetAuditSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleGetAuditDelta(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sinceMsgID, _ := strconv.ParseInt(r.URL.Query().Get("since_msg_id"), 10, 64)
	sinceEventID, _ := strconv.ParseInt(r.URL.Query().Get("since_event_id"), 10, 64)
	delta, err := s.store.GetAuditDelta(id, sinceMsgID, sinceEventID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, delta)
}

func (s *Server) handleLLMActivity(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetAudit(id); err != nil {
		writeErr(w, http.StatusNotFound, "Missão não encontrada.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.engine.LLMActivity(id))
}

func (s *Server) handleApproveAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Allow bool `json:"allow"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	ok := s.engine.Approve(id, body.Allow)
	writeJSON(w, http.StatusOK, map[string]any{"accepted": ok, "allow": body.Allow})
}

func (s *Server) handleStopAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok := s.engine.StopAudit(id)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": ok, "audit_id": id})
}

func (s *Server) handleContinueAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Focus       string `json:"focus"`
		ExtraTurns  int    `json:"extra_turns"`
		ExtraTokens int    `json:"extra_tokens"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	sess, err := s.engine.ContinueAudit(id, body.Focus, body.ExtraTurns, body.ExtraTokens)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, sess)
}

func (s *Server) handleReportAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetAuditSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	md := agent.RenderMarkdownReport(snap)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(md))
}

func (s *Server) handleInvariantsAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.store.GetAuditSnapshot(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	sol := agent.ExtractInvariantSolidity(snap)
	if sol == "" {
		writeErr(w, http.StatusNotFound, "no invariant solidity suite generated for this audit")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="ChainArtexInvariants.t.sol"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(sol))
}

func (s *Server) handleStreamAudit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.engine.Subscribe(id)
	defer unsub()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", string(b))
			flusher.Flush()
		}
	}
}

func (s *Server) withAuthAndCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The local API can execute VM commands; unrelated websites cannot control it.
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			allowed := false
			if err == nil && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "http" || u.Scheme == "https") {
				ip := net.ParseIP(u.Hostname())
				allowed = u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
			}
			if !allowed {
				writeErr(w, http.StatusForbidden, "Origem não autorizada para a API local.")
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-ChainArtex-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		expectedToken := strings.TrimSpace(s.cfg.APIToken)
		if expectedToken != "" && r.URL.Path != "/api/health" {
			provided := strings.TrimSpace(r.Header.Get("X-ChainArtex-Token"))
			if provided == "" {
				authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
				if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
					provided = strings.TrimSpace(authHdr[7:])
				}
			}
			if provided == "" {
				provided = strings.TrimSpace(r.URL.Query().Get("token"))
			}
			if subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) != 1 {
				writeErr(w, http.StatusUnauthorized, "Autenticação obrigatória: informe Authorization: Bearer <token> ou X-ChainArtex-Token.")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleCampaign(w http.ResponseWriter, r *http.Request) {
	view, err := s.engine.Campaign(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// Pure preview: does not create a mission or contact any blockchain/provider.
func (s *Server) handleChatNetwork(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Message string `json:"message"`
		Chain   string `json:"chain"`
		RPCURL  string `json:"rpc_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Mensagem inválida")
		return
	}
	chain, err := agent.ResolveChatNetwork(req.Message, req.Chain, req.RPCURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"chain": chain})
}
