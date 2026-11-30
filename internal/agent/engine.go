package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"chainartex/internal/config"
	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"

	"github.com/google/uuid"
)

type StartAuditRequest struct {
	Name            string `json:"name"`
	TargetPath      string `json:"target_path"`
	Objective       string `json:"objective"`
	Chain           string `json:"chain,omitempty"`
	RPCURL          string `json:"rpc_url,omitempty"`
	RequireApproval *bool  `json:"require_approval,omitempty"`
	MaxTurns        int    `json:"max_turns,omitempty"`
	MaxTokenBudget  int    `json:"max_token_budget,omitempty"`
	HuntMode        *bool  `json:"hunt_mode,omitempty"`
	LLMProvider     string `json:"llm_provider,omitempty"`
	LLMModel        string `json:"llm_model,omitempty"`
	LLMAPIKey       string `json:"llm_api_key,omitempty"`
	LLMBaseURL      string `json:"llm_base_url,omitempty"`
}

type ChatStartRequest struct {
	Message         string               `json:"message"`
	Attachments     []MarkdownAttachment `json:"attachments,omitempty"`
	TargetPath      string               `json:"target_path,omitempty"`
	Chain           string               `json:"chain,omitempty"`
	RPCURL          string               `json:"rpc_url,omitempty"`
	RequireApproval *bool                `json:"require_approval,omitempty"`
	MaxTurns        int                  `json:"max_turns,omitempty"`
	MaxTokenBudget  int                  `json:"max_token_budget,omitempty"`
	HuntMode        *bool                `json:"hunt_mode,omitempty"`
	LLMProvider     string               `json:"llm_provider,omitempty"`
	LLMModel        string               `json:"llm_model,omitempty"`
	LLMAPIKey       string               `json:"llm_api_key,omitempty"`
	LLMBaseURL      string               `json:"llm_base_url,omitempty"`
}

type Engine struct {
	localEvaluation *LocalEvaluation
	cfg             config.Config
	store           *storage.Store

	mu            sync.RWMutex
	lifecycleMu   sync.Mutex
	activeRuns    map[string]bool
	activeCancels map[string]context.CancelFunc
	subscribers   map[string][]chan graph.AuditEvent
	approvals     map[string]chan bool
	sessionKeys   map[string]sessionLLMOverride
	activeGuards  map[string]*ExecutionGuard
	huntModes     map[string]bool
	llmRequests   map[string]map[string]llm.RequestStatus
	llmFailures   map[string]llm.RequestStatus
}

type sessionLLMOverride struct {
	APIKey  string
	BaseURL string
}

var (
	reTxHash  = regexp.MustCompile(`\b0x[a-fA-F0-9]{64}\b`)
	reAddress = regexp.MustCompile(`\b0x[a-fA-F0-9]{40}\b`)
	reRPCURL  = regexp.MustCompile(`https?://[^\s"']+`)
	reAbsPath = regexp.MustCompile(`(/[A-Za-z0-9_.\-/]+)`)
)

func NewEngine(cfg config.Config, store *storage.Store) *Engine {
	return &Engine{
		cfg:           cfg,
		store:         store,
		subscribers:   make(map[string][]chan graph.AuditEvent),
		approvals:     make(map[string]chan bool),
		sessionKeys:   make(map[string]sessionLLMOverride),
		activeGuards:  make(map[string]*ExecutionGuard),
		activeRuns:    make(map[string]bool),
		activeCancels: make(map[string]context.CancelFunc),
		huntModes:     make(map[string]bool),
		llmRequests:   make(map[string]map[string]llm.RequestStatus),
		llmFailures:   make(map[string]llm.RequestStatus),
	}
}

func (e *Engine) registerActiveGuard(auditID string, g *ExecutionGuard) {
	e.mu.Lock()
	e.activeGuards[auditID] = g
	e.mu.Unlock()
}

func (e *Engine) unregisterActiveGuard(auditID string) {
	e.mu.Lock()
	delete(e.activeGuards, auditID)
	e.mu.Unlock()
}

func (e *Engine) getActiveGuard(auditID string) *ExecutionGuard {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeGuards[auditID]
}

func (e *Engine) isHuntMode(auditID string) bool {
	e.mu.RLock()
	v, ok := e.huntModes[auditID]
	e.mu.RUnlock()
	if ok {
		return v
	}
	if e.store != nil {
		if sess, err := e.store.GetAudit(auditID); err == nil {
			return sess.HuntMode
		}
	}
	return false
}

// StopAudit immediately signals and cancels the active mission context (hard cancellation of in-flight LLM streams and subprocesses).
func (e *Engine) StopAudit(auditID string) bool {
	g := e.getActiveGuard(auditID)
	e.mu.RLock()
	cancel := e.activeCancels[auditID]
	active := e.activeRuns[auditID]
	e.mu.RUnlock()

	if g == nil && cancel == nil && !active {
		return false
	}
	if g != nil {
		g.RequestStop()
	}
	if cancel != nil {
		cancel()
	}
	_, _ = e.postChat(auditID, "system", "planner", "tool_card", "Parada Imediata Solicitada pelo Operador",
		"Sinal de parada recebido. Cancelando chamadas e ferramentas em andamento imediatamente e preservando checkpoints salvos...", nil)
	return true
}

// ActiveMissionCount returns the number of currently executing audit missions.
func (e *Engine) ActiveMissionCount() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.activeRuns)
}

// RecoverInterruptedAudits automatically resumes any missions that were in 'running' state
// when the service stopped or restarted, marking partial in-flight checkpoints as interrupted.
func (e *Engine) RecoverInterruptedAudits(ctx context.Context) int {
	if e.store == nil {
		return 0
	}
	running, err := e.store.ListAuditsByStatus(graph.AuditRunning)
	if err != nil || len(running) == 0 {
		return 0
	}
	recovered := 0
	for _, sess := range running {
		e.lifecycleMu.Lock()
		e.mu.Lock()
		if e.activeRuns[sess.ID] {
			e.mu.Unlock()
			e.lifecycleMu.Unlock()
			continue
		}
		e.activeRuns[sess.ID] = true
		e.huntModes[sess.ID] = sess.HuntMode
		e.mu.Unlock()
		e.lifecycleMu.Unlock()

		_, _ = e.store.MarkInterruptedCheckpoints(sess.ID)
		_, _ = e.postChat(sess.ID, "system", "planner", "tool_card",
			"Recuperação Automática de Missão (Checkpoint Resume)",
			fmt.Sprintf("Serviço reiniciado: retomando missão a partir do turno %d com proteção idempotente por checkpoint.", sess.CurrentTurn),
			map[string]any{"recovered": true, "turn": sess.CurrentTurn},
		)
		sessCopy := sess
		go e.runClosedLoop(ctx, sessCopy)
		recovered++
	}
	return recovered
}

// ContinueAudit resumes a completed campaign with fresh turns/tokens and an optional new creative steering focus.
func (e *Engine) ContinueAudit(auditID, focus string, extraTurns, extraTokens int) (graph.AuditSession, error) {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	if g := e.getActiveGuard(auditID); g != nil {
		if strings.TrimSpace(focus) != "" {
			if _, err := e.postChat(auditID, "user", "user", "text", "", strings.TrimSpace(focus), nil); err != nil {
				return graph.AuditSession{}, err
			}
			g.InjectUserHint(focus)
		}
		if extraTurns <= 0 {
			extraTurns = 40
		}
		if extraTokens <= 0 {
			extraTokens = 1000000
		}
		g.ExtendBudget(extraTurns, extraTokens*3/4, extraTokens/4)
		snap, err := e.store.GetAuditSnapshot(auditID)
		if err != nil {
			return graph.AuditSession{}, err
		}
		snap.Session.MaxTurns += extraTurns
		snap.Session.MaxTokenBudget += extraTokens
		if snap.Session.HuntMode {
			g.EnableContinuous()
			snap.Session.MaxTurns, snap.Session.MaxTokenBudget = 0, 0
		}
		_ = e.store.UpdateAudit(snap.Session)
		_, _ = e.postChat(auditID, "system", "planner", "tool_card", "Campanha Estendida ao Vivo",
			fmt.Sprintf("+%d turnos / +%d tokens adicionados à campanha em andamento. Foco: %s", extraTurns, extraTokens, focus), nil)
		return snap.Session, nil
	}

	if e.IsAuditActive(auditID) {
		return graph.AuditSession{}, ErrAuditActive
	}
	snap, err := e.store.GetAuditSnapshot(auditID)
	if err != nil {
		return graph.AuditSession{}, err
	}
	sess := snap.Session
	if extraTurns <= 0 {
		extraTurns = 50
	}
	if extraTokens <= 0 {
		extraTokens = 1200000
	}
	sess.Status = graph.AuditRunning
	sess.MaxTurns = sess.CurrentTurn + extraTurns
	sess.MaxTokenBudget = sess.TokensUsed + extraTokens
	if sess.HuntMode {
		sess.MaxTurns, sess.MaxTokenBudget = 0, 0
	}
	if strings.TrimSpace(focus) != "" {
		if _, err := e.postChat(auditID, "user", "user", "text", "", strings.TrimSpace(focus), nil); err != nil {
			return graph.AuditSession{}, err
		}
	}
	if err := e.store.UpdateAudit(sess); err != nil {
		return graph.AuditSession{}, err
	}
	e.mu.Lock()
	e.activeRuns[sess.ID] = true
	e.mu.Unlock()
	go e.runClosedLoop(context.Background(), sess)
	return sess, nil
}

func (e *Engine) clientForSession(sess graph.AuditSession) *llm.Client {
	provider := sess.LLMProvider
	if provider == "" {
		provider = e.cfg.LLMProvider
	}
	model := sess.LLMModel
	if model == "" && provider == e.cfg.LLMProvider {
		model = e.cfg.LLMModel
	}
	if model == "" {
		model = config.DefaultModel(provider)
	}
	baseURL := e.cfg.LLMBaseURL
	if provider != e.cfg.LLMProvider || baseURL == "" {
		baseURL = config.DefaultBaseURL(provider)
	}
	apiKey := config.ProviderAPIKey(provider)
	if provider == e.cfg.LLMProvider {
		apiKey = e.cfg.LLMAPIKey
	}

	e.mu.RLock()
	ov, hasOv := e.sessionKeys[sess.ID]
	e.mu.RUnlock()
	if hasOv {
		if ov.APIKey != "" {
			apiKey = ov.APIKey
		}
		if ov.BaseURL != "" {
			baseURL = ov.BaseURL
		}
	}
	c := llm.NewClient(provider, baseURL, apiKey, model).WithOutputLimit(e.cfg.MaxOutputTokens)
	c.ReasoningBudget = e.cfg.ReasoningBudget
	c.OnStatus = func(status llm.RequestStatus) { e.recordLLMStatus(sess.ID, status) }
	if e.cfg.ReasoningEffort != "" {
		c.ReasoningEffort = config.NormalizeReasoningEffort(provider, e.cfg.ReasoningEffort)
	}
	if e.cfg.CompactionWindow > 0 {
		c.CompactionWindow = e.cfg.CompactionWindow
	}
	c.ToolSpecs = llm.AutonomousToolSpecs()
	if provider == "nvidia" && !e.cfg.DisableModelFallback {
		// Retry on primary Kimi K3.1 Pro first (or secondary NVIDIA key if configured), then failover to Mistral Large 4 / Nemotron Ultra.
		c.FallbackModels = []string{
			"moonshotai/kimi-k3.1-pro",
			"mistralai/mistral-large-4-1t-a52b",
			"nvidia/nemotron-3-ultra-550b-a55b",
		}
	}
	for _, fb := range e.cfg.FallbackProviders {
		if strings.EqualFold(fb.Provider, provider) && fb.BaseURL == baseURL && fb.APIKey == apiKey {
			continue
		}
		c.FallbackTargets = append(c.FallbackTargets, llm.ProviderTarget{
			Provider:        fb.Provider,
			BaseURL:         fb.BaseURL,
			APIKey:          fb.APIKey,
			Model:           fb.Model,
			ReasoningEffort: config.NormalizeReasoningEffort(fb.Provider, e.cfg.ReasoningEffort),
		})
	}
	return c
}

// fastClientForSession returns the hybrid fast client (faster model and/or low reasoning effort)
// for routine work, preserving the primary model for PoC-Prover and Judge.
func (e *Engine) fastClientForSession(sess graph.AuditSession) *llm.Client {
	base := e.clientForSession(sess)
	if base == nil || !base.Enabled() {
		return base
	}
	// Do not send an unrelated session/provider to the configured explorer model.
	if base.Provider != e.cfg.LLMProvider || strings.TrimSpace(e.cfg.FastLLMModel) == "" {
		return base
	}
	c := base.WithFastMode(e.cfg.FastLLMModel, e.cfg.FastReasoningEffort)
	// A session-specific endpoint may be a different service; never disclose the global key there.
	e.mu.RLock()
	_, overridden := e.sessionKeys[sess.ID]
	e.mu.RUnlock()
	if !overridden && e.cfg.FastLLMAPIKey != "" {
		c.APIKey = e.cfg.FastLLMAPIKey
	}
	c.ReasoningBudget = e.cfg.FastReasoningBudget
	return c.WithOutputLimit(e.cfg.FastMaxOutputTokens)
}

// The fast planner selects actions; callers keep the primary client for proofs and review.
func (e *Engine) clientForPlanning(sess graph.AuditSession, primary *llm.Client) *llm.Client {
	if e.cfg.FastPlanner {
		return e.fastClientForSession(sess)
	}
	return primary
}

// Routine investigation can use the fast model; proof and review retain the primary client.
func (e *Engine) clientForQuest(sess graph.AuditSession, role string) *llm.Client {
	if role == "explorer" || (e.cfg.FastWorkers && (role == "modeler" || role == "experimenter")) {
		return e.fastClientForSession(sess)
	}
	return e.clientForSession(sess)
}

func (e *Engine) Subscribe(auditID string) (chan graph.AuditEvent, func()) {
	ch := make(chan graph.AuditEvent, 64)
	e.mu.Lock()
	e.subscribers[auditID] = append(e.subscribers[auditID], ch)
	e.mu.Unlock()

	return ch, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		subs := e.subscribers[auditID]
		for i, s := range subs {
			if s == ch {
				e.subscribers[auditID] = append(subs[:i], subs[i+1:]...)
				close(ch)
				break
			}
		}
	}
}

func (e *Engine) Approve(auditID string, allow bool) bool {
	e.mu.RLock()
	ch, ok := e.approvals[auditID]
	e.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case ch <- allow:
		return true
	default:
		return false
	}
}

func (e *Engine) resolveTargetSpec(target, chain, rpcURL string) (string, string) {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "http://") {
		return "research:", "Pesquisa autônoma"
	}
	rpc, _ := evm.ResolveChainRPC(firstNonEmpty(rpcURL, chain), e.cfg.DefaultRPCURL)

	if strings.HasPrefix(t, "tx:") || strings.HasPrefix(t, "addr:") {
		return t, filepath.Base(t)
	}
	if tx := reTxHash.FindString(t); tx != "" {
		return fmt.Sprintf("tx:%s@%s", tx, rpc), "TX " + tx[:10] + "…"
	}
	if addr := reAddress.FindString(t); addr != "" {
		return fmt.Sprintf("addr:%s@%s", addr, rpc), "Contract " + addr[:10] + "…"
	}
	absPath, err := filepath.Abs(t)
	if err == nil {
		return absPath, filepath.Base(absPath)
	}
	return t, t
}

func (e *Engine) buildSession(req StartAuditRequest, forceNoApproval bool) (graph.AuditSession, error) {
	if e.localEvaluation != nil {
		root, err := filepath.Abs(req.TargetPath)
		if err != nil || root != e.localEvaluation.Root || req.RPCURL != "" || req.Chain != "" || req.LLMAPIKey != "" || req.LLMBaseURL != "" || (req.HuntMode != nil && *req.HuntMode) {
			return graph.AuditSession{}, fmt.Errorf("evaluation scope violation")
		}
		noHunt := false
		req.HuntMode = &noHunt
	}

	spec, defaultName := e.resolveTargetSpec(req.TargetPath, req.Chain, req.RPCURL)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultName
	}
	obj := strings.TrimSpace(req.Objective)
	if obj == "" {
		obj = "Auditar contratos inteligentes visando falhas de lógica de negócio, controle de acesso, invariantes de estado e vetores econômicos/DeFi."
	}
	if spec == "research:" && strings.TrimSpace(req.Name) == "" {
		name = "Pesquisa · " + truncateText(strings.Join(strings.Fields(obj), " "), 65)
	}
	if spec == "research:" && strings.TrimSpace(req.Chain) != "" {
		obj += "\n\n[REDE SELECIONADA]: " + strings.TrimSpace(req.Chain)
	}
	reqApp := e.cfg.RequireApproval
	if req.RequireApproval != nil {
		reqApp = *req.RequireApproval
	}
	if forceNoApproval {
		reqApp = false
	}
	maxTurns := e.cfg.MaxTurns
	if req.MaxTurns > 0 {
		maxTurns = req.MaxTurns
	}
	maxTokens := e.cfg.MaxTokenBudget
	if req.MaxTokenBudget > 0 {
		maxTokens = req.MaxTokenBudget
	}
	huntMode := true
	if req.HuntMode != nil {
		huntMode = *req.HuntMode
	}
	if huntMode && req.MaxTurns == 0 && maxTurns < 80 {
		maxTurns = 80
	}
	if huntMode && req.MaxTokenBudget == 0 && maxTokens < 1500000 {
		maxTokens = 1500000
	}
	provider := strings.ToLower(strings.TrimSpace(req.LLMProvider))
	if provider == "" {
		provider = e.cfg.LLMProvider
	}
	model := strings.TrimSpace(req.LLMModel)
	if model == "" {
		if provider == e.cfg.LLMProvider {
			model = e.cfg.LLMModel
		} else {
			model = config.DefaultModel(provider)
		}
	}

	sid := uuid.NewString()
	e.mu.Lock()
	e.huntModes[sid] = huntMode
	e.mu.Unlock()

	return graph.AuditSession{
		ID:              sid,
		Name:            name,
		TargetPath:      spec,
		Objective:       obj,
		Status:          graph.AuditRunning,
		CurrentTurn:     0,
		MaxTurns:        maxTurns,
		TokensUsed:      0,
		MaxTokenBudget:  maxTokens,
		RequireApproval: reqApp,
		HuntMode:        huntMode,
		LLMProvider:     provider,
		LLMModel:        model,
	}, nil
}

// chatTarget identifies only a concrete operator-supplied target; unresolved names stay in research mode.
func chatTarget(message, explicit string) string {
	if target := strings.TrimSpace(explicit); target != "" {
		return target
	}
	if tx := reTxHash.FindString(message); tx != "" {
		return tx
	}
	if addr := reAddress.FindString(message); addr != "" {
		return addr
	}
	withoutURLs := reRPCURL.ReplaceAllString(message, " ")
	for _, match := range reAbsPath.FindAllStringIndex(withoutURLs, -1) {
		if match[0] > 0 && !strings.ContainsRune(" \t\n\"'`(", rune(withoutURLs[match[0]-1])) {
			continue
		}
		candidate := withoutURLs[match[0]:match[1]]
		if !strings.HasPrefix(candidate, "//") {
			return strings.TrimRight(candidate, ".,;")
		}
	}
	return ""
}

// StartFromChat parses a natural-language chat message and automatically selects Tx Forensics, On-Chain Contract Audit, or Local Repo Audit.
func (e *Engine) StartFromChat(req ChatStartRequest) (graph.AuditSession, error) {
	msg, err := ComposeChatMessage(req.Message, req.Attachments)
	if err != nil {
		return graph.AuditSession{}, err
	}

	chain := strings.TrimSpace(req.Chain)
	rpcURL := strings.TrimSpace(req.RPCURL)
	if chain == "" {
		lower := strings.ToLower(req.Message)
		for k := range evm.ChainPresets {
			if strings.Contains(lower, k) {
				chain = k
				break
			}
		}
	}

	target := chatTarget(req.Message, req.TargetPath)
	if target == "" && !e.clientForSession(graph.AuditSession{LLMProvider: req.LLMProvider, LLMModel: req.LLMModel}).Enabled() && req.LLMAPIKey == "" {
		return graph.AuditSession{}, fmt.Errorf("configure um modelo de IA para pesquisar pelo nome, ou informe um contrato/repositório no modo offline")
	}

	return e.StartAudit(StartAuditRequest{
		TargetPath:      target,
		Objective:       msg,
		Chain:           chain,
		RPCURL:          rpcURL,
		RequireApproval: req.RequireApproval,
		MaxTurns:        req.MaxTurns,
		MaxTokenBudget:  req.MaxTokenBudget,
		HuntMode:        req.HuntMode,
		LLMProvider:     req.LLMProvider,
		LLMModel:        req.LLMModel,
		LLMAPIKey:       req.LLMAPIKey,
		LLMBaseURL:      req.LLMBaseURL,
	})
}

func (e *Engine) StartAudit(req StartAuditRequest) (graph.AuditSession, error) {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	sess, err := e.buildSession(req, false)
	if err != nil {
		return sess, err
	}
	if req.LLMAPIKey != "" || req.LLMBaseURL != "" {
		e.mu.Lock()
		e.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: req.LLMAPIKey, BaseURL: req.LLMBaseURL}
		e.mu.Unlock()
	}
	if err := e.store.CreateAudit(sess); err != nil {
		return sess, err
	}
	if _, err := e.postChat(sess.ID, "user", "user", "text", "", sess.Objective, nil); err != nil {
		return sess, err
	}
	e.mu.Lock()
	e.activeRuns[sess.ID] = true
	e.mu.Unlock()
	go e.runClosedLoop(context.Background(), sess)
	return sess, nil
}

func (e *Engine) RunAuditSync(ctx context.Context, req StartAuditRequest) (graph.AuditSnapshot, error) {
	sess, err := e.buildSession(req, true)
	if err != nil {
		return graph.AuditSnapshot{}, err
	}
	if req.LLMAPIKey != "" || req.LLMBaseURL != "" {
		e.mu.Lock()
		e.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: req.LLMAPIKey, BaseURL: req.LLMBaseURL}
		e.mu.Unlock()
	}
	e.mu.Lock()
	e.activeRuns[sess.ID] = true
	e.mu.Unlock()
	if err := e.store.CreateAudit(sess); err != nil {
		e.mu.Lock()
		delete(e.activeRuns, sess.ID)
		e.mu.Unlock()
		return graph.AuditSnapshot{}, err
	}
	if _, err := e.postChat(sess.ID, "user", "user", "text", "", sess.Objective, nil); err != nil {
		e.mu.Lock()
		delete(e.activeRuns, sess.ID)
		e.mu.Unlock()
		return graph.AuditSnapshot{}, err
	}
	e.runClosedLoop(ctx, sess)
	return e.store.GetAuditSnapshot(sess.ID)
}

func (e *Engine) SendChatMessage(ctx context.Context, auditID, userText string) (graph.ChatMessage, error) {
	userText = strings.TrimSpace(userText)
	if userText == "" {
		return graph.ChatMessage{}, fmt.Errorf("empty message")
	}
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	snap, err := e.store.GetAuditSnapshot(auditID)
	if err != nil {
		return graph.ChatMessage{}, err
	}

	msg, err := e.postChat(auditID, "user", "user", "text", "", userText, nil)
	if err != nil {
		return graph.ChatMessage{}, err
	}
	// If the campaign is actively running, inject the user's message directly into the live Planner steering queue!
	if g := e.getActiveGuard(auditID); g != nil {
		g.InjectUserHint(userText)
		_, _ = e.postChat(auditID, "system", "planner", "tool_card", "Diretriz Injetada ao Vivo",
			"Pista recebida e enfileirada para o próximo turno do Planner: "+truncateText(userText, 240), nil)
		return msg, nil
	}
	// Startup restores persisted messages before registering the live guard.
	if e.IsAuditActive(auditID) && e.clientForSession(snap.Session).Enabled() {
		return msg, nil
	}
	if e.clientForSession(snap.Session).Enabled() {
		// A follow-up is a new agent turn with tools, not a one-shot answer about an old report.
		sess := snap.Session
		sess.Status = graph.AuditRunning
		sess.MaxTurns = max(sess.MaxTurns, sess.CurrentTurn+max(1, e.cfg.MaxTurns))
		sess.MaxTokenBudget = max(sess.MaxTokenBudget, sess.TokensUsed+max(10000, e.cfg.MaxTokenBudget))
		if sess.HuntMode {
			sess.MaxTurns, sess.MaxTokenBudget = 0, 0
		}
		if err := e.store.UpdateAudit(sess); err != nil {
			return graph.ChatMessage{}, err
		}
		e.mu.Lock()
		e.activeRuns[auditID] = true
		e.mu.Unlock()
		go e.runClosedLoop(context.Background(), sess)
		return msg, nil
	}
	go e.handleFollowUp(context.Background(), snap, userText)
	return msg, nil
}

func (e *Engine) handleFollowUp(ctx context.Context, snap graph.AuditSnapshot, userText string) {
	auditID := snap.Session.ID
	lower := strings.ToLower(userText)

	if strings.Contains(lower, "invariante") || strings.Contains(lower, "foundry") || strings.Contains(lower, "forge") {
		if strings.Contains(lower, "rodar") || strings.Contains(lower, "re-exec") || strings.Contains(lower, "executar") || strings.Contains(lower, "testar") {
			if strings.HasPrefix(snap.Session.TargetPath, "tx:") || strings.HasPrefix(snap.Session.TargetPath, "addr:") {
				e.postChat(auditID, "assistant", "planner", "text", "Sandbox Foundry", "Para sessões on-chain sem projeto Foundry local, utilize o código baixado em workspaces ou inicie uma auditoria em repositório Foundry.", nil)
				return
			}
			e.postChat(auditID, "tool", "economic", "tool_card", "Foundry Invariant Re-Run", "Executando novamente a suíte de invariantes em sandbox offline...", nil)
			files, _ := evm.LoadSolidityFiles(snap.Session.TargetPath)
			contracts, _, _ := evm.BuildProtocolGraph(auditID, files)
			findings := evm.RunStaticAndEconomicChecks(contracts)
			invRes, _ := evm.GenerateAndRunInvariants(ctx, snap.Session.TargetPath, e.cfg.FoundryBinDir, contracts, findings, e.clientForSession(snap.Session))
			body := fmt.Sprintf("Execução concluída em %dms (%d invariantes violadas, %d íntegras).\n\n%s",
				invRes.DurationMs, len(invRes.BrokenInvariants), len(invRes.PassedInvariants), strings.Join(invRes.BrokenInvariants, "\n"))
			e.postChat(auditID, "assistant", "economic", "tool_card", fmt.Sprintf("Resultado Foundry (%d quebradas)", len(invRes.BrokenInvariants)), body, nil)
			return
		}
	}

	if strings.Contains(lower, "slither") && (strings.Contains(lower, "rodar") || strings.Contains(lower, "executar") || strings.Contains(lower, "scan")) {
		e.postChat(auditID, "tool", "static", "tool_card", "Slither Static Re-Scan", "Executando Slither no alvo...", nil)
		sFindings, sRep := evm.RunSlither(ctx, snap.Session.TargetPath, e.cfg.SlitherBin, e.cfg.FoundryBinDir)
		e.postChat(auditID, "assistant", "static", "tool_card", fmt.Sprintf("Slither: %d achados", len(sFindings)), sRep.Summary, nil)
		return
	}

	client := e.clientForSession(snap.Session)
	if client.Enabled() {
		var ctxBuf strings.Builder
		ctxBuf.WriteString(fmt.Sprintf("Protocolo/Alvo: %s (%s)\nResumo: %s\n\nAchados:\n", snap.Session.Name, snap.Session.TargetPath, snap.Session.Summary))
		for _, n := range snap.ExplorationNodes {
			if n.Kind == "finding" {
				ctxBuf.WriteString(fmt.Sprintf("- [%s/%s] %s (%v:%v): %s | Remediação: %s\n",
					n.Severity, n.Category, n.Title, n.Evidence["file"], n.Evidence["line"], n.Description, n.Remediation))
			}
		}
		sys := "Você é o Planner & EVM Forensics Architect do ChainArtex. Responda em português brasileiro com precisão técnica, usando os traces, fluxos de fundos e achados reais da sessão."
		resp, err := client.Chat(ctx, sys, ctxBuf.String()+"\n\nPergunta do operador:\n"+userText)
		if err == nil && strings.TrimSpace(resp.Content) != "" {
			snap.Session.TokensUsed += resp.TokensUsed
			_ = e.store.UpdateAudit(snap.Session)
			e.postChat(auditID, "assistant", "planner", "text", "Resposta do Planner ("+snap.Session.LLMProvider+")", resp.Content, nil)
			return
		}
	}

	reply := buildDeterministicChatReply(snap, userText)
	e.postChat(auditID, "assistant", "planner", "text", "Planner Web3 (Análise Contextual)", reply, nil)
}

func buildDeterministicChatReply(snap graph.AuditSnapshot, userText string) string {
	lower := strings.ToLower(userText)
	var findings []graph.ExplorationNode
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" {
			findings = append(findings, n)
		}
	}

	if strings.Contains(lower, "patch") || strings.Contains(lower, "corrig") || strings.Contains(lower, "fix") || strings.Contains(lower, "soluç") {
		var b strings.Builder
		b.WriteString("### Plano de Correção (Solidity)\n\n")
		for i, f := range findings {
			b.WriteString(fmt.Sprintf("%d. **[%s] %s**\n   - **Correção:** %s\n", i+1, strings.ToUpper(f.Severity), f.Title, f.Remediation))
		}
		return b.String()
	}

	var matched []graph.ExplorationNode
	for _, f := range findings {
		hay := strings.ToLower(f.Title + " " + f.Description + " " + f.Category + " " + fmt.Sprintf("%v", f.Evidence["function"]))
		for _, tok := range strings.Fields(lower) {
			if len(tok) >= 4 && strings.Contains(hay, tok) {
				matched = append(matched, f)
				break
			}
		}
	}
	if len(matched) > 0 {
		var b strings.Builder
		b.WriteString(fmt.Sprintf("Encontrei **%d achado(s)** relacionados:\n\n", len(matched)))
		for _, f := range matched {
			b.WriteString(fmt.Sprintf("- **[%s | %s]** `%s`\n  - %s\n  - **Remediação:** %s\n\n",
				strings.ToUpper(f.Severity), f.Category, f.Title, f.Description, f.Remediation))
		}
		return b.String()
	}

	return fmt.Sprintf(
		"Resumo da sessão **%s**:\n- %s\n- **Grafo:** %d nós e %d arestas.\n- Você pode perguntar sobre qualquer achado, pedir patches Solidity, colar outro endereço/tx em um novo chat ou ativar **Ollama/OpenAI/Anthropic** na barra lateral.",
		snap.Session.Name, snap.Session.Summary, len(snap.AssetNodes), len(snap.AssetEdges),
	)
}

func (e *Engine) postChat(auditID, role, agentName, kind, title, content string, meta map[string]any) (graph.ChatMessage, error) {
	if role != "user" {
		copied := make(map[string]any, len(meta)+1)
		for k, v := range meta {
			copied[k] = v
		}
		copied["progress"] = explainProgress(role, agentName, kind, title, content, meta)
		meta = copied
	}

	msg, err := e.store.AppendChatMessage(graph.ChatMessage{
		AuditID:   auditID,
		Role:      role,
		Agent:     agentName,
		Kind:      kind,
		Title:     title,
		Content:   content,
		Metadata:  meta,
		Timestamp: time.Now().UTC(),
	})
	if err == nil {
		e.emit(auditID, agentName, "chat_message", title+": "+truncateText(content, 120), map[string]any{"message_id": msg.ID})
	}
	return msg, err
}

func (e *Engine) emit(auditID, agentName, evType, message string, payload map[string]any) {
	ev, err := e.store.AppendEvent(graph.AuditEvent{
		AuditID:   auditID,
		Timestamp: time.Now().UTC(),
		Agent:     agentName,
		Type:      evType,
		Message:   message,
		Payload:   payload,
	})
	if err != nil {
		return
	}
	e.mu.RLock()
	subs := append([]chan graph.AuditEvent(nil), e.subscribers[auditID]...)
	e.mu.RUnlock()
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (e *Engine) advanceTurn(sess *graph.AuditSession, tokens int) bool {
	sess.CurrentTurn++
	sess.TokensUsed += tokens
	_ = e.store.UpdateAudit(*sess)
	if sess.CurrentTurn > sess.MaxTurns {
		e.emit(sess.ID, "planner", "budget_exceeded", "Limite máximo de turnos atingido.", nil)
		return false
	}
	if sess.TokensUsed > sess.MaxTokenBudget {
		e.emit(sess.ID, "planner", "budget_exceeded", "Orçamento máximo de tokens atingido.", nil)
		return false
	}
	return true
}

func (e *Engine) runClosedLoop(ctx context.Context, sess graph.AuditSession) {
	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.activeCancels[sess.ID] = cancel
	e.mu.Unlock()
	defer cancel()
	defer e.finishRun(runCtx, sess.ID)

	// When an LLM is enabled (e.g., NVIDIA Kimi K3.1 Pro, Ollama, OpenAI, Anthropic),
	// give the Unified Autonomous Agent full control over on-chain inspection, GitHub search/clone,
	// Heimdall decompilation, code reading, Slither, and Foundry proofs — regardless of target type!
	if llmClient := e.clientForSession(sess); e.localEvaluation != nil || llmClient.Enabled() {
		e.runUnifiedAutonomousAgent(runCtx, sess, llmClient)
		return
	}

	if strings.HasPrefix(sess.TargetPath, "tx:") {
		e.runTxForensicsLoop(runCtx, sess)
		return
	}
	if strings.HasPrefix(sess.TargetPath, "addr:") {
		e.runAddressAuditLoop(runCtx, sess)
		return
	}
	e.runLocalRepoAuditLoop(runCtx, sess, sess.TargetPath, "")
}

// MODE 1: AUTONOMOUS ON-CHAIN TRANSACTION FORENSICS LOOP
func (e *Engine) runTxForensicsLoop(ctx context.Context, sess graph.AuditSession) {
	spec := strings.TrimPrefix(sess.TargetPath, "tx:")
	parts := strings.SplitN(spec, "@", 2)
	txHash := parts[0]
	rpcURL := e.cfg.DefaultRPCURL
	if len(parts) == 2 && parts[1] != "" {
		rpcURL = parts[1]
	}

	_, _ = e.postChat(sess.ID, "assistant", "planner", "plan", "Plano Forense EVM On-Chain (Tx Replay)",
		fmt.Sprintf("Alvo: `%s` via `%s`\n1. `Forensics Worker` → Buscar transação/recibo, decodificar eventos ERC-20/Swap/WETH e calcular **Balance Deltas**.\n2. `Graph Worker` → Construir **Fund-Flow Graph** interativo.\n3. `Replay Worker` → Executar `cast run --quick` para reconstruir call trace interno.\n4. `Contract Worker` → Inspecionar contrato alvo (`tx.To`) quanto a proxies EIP-1967 e código/bytecode.", txHash, rpcURL), nil)

	rootID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "intent",
		Title:       "Investigação Forense EVM: " + txHash[:14] + "…",
		Description: sess.Objective,
		Status:      "running",
		Severity:    "info",
		Category:    "economic",
		Confidence:  1.0,
	})
	if !e.advanceTurn(&sess, 0) {
		return
	}

	txRep, fNodes, fEdges, err := evm.InvestigateTransaction(ctx, sess.ID, txHash, rpcURL, e.cfg.FoundryBinDir)
	if err != nil {
		sess.Status = graph.AuditFailed
		sess.Summary = "Falha na consulta RPC/forense: " + err.Error()
		_ = e.store.UpdateAudit(sess)
		_, _ = e.postChat(sess.ID, "assistant", "recon", "tool_card", "Erro Forense On-Chain", sess.Summary, nil)
		return
	}

	for _, n := range fNodes {
		_ = e.store.UpsertAssetNode(n)
	}
	for _, ed := range fEdges {
		_ = e.store.UpsertAssetEdge(ed)
	}

	var deltaLines []string
	for k, v := range txRep.BalanceDeltas {
		deltaLines = append(deltaLines, fmt.Sprintf("- `%s`: `%s`", k, v))
		if len(deltaLines) >= 12 {
			break
		}
	}
	txBody := fmt.Sprintf(
		"Bloco: **#%d** (ChainID `%d`) | Status: **%s** | Gas: **%d**\nFrom: `%s` → To: `%s`\nLogs: **%d** | Transfers ERC-20: **%d** | Swaps DEX: **%d** | Approvals: **%d**",
		txRep.BlockNumber, txRep.ChainID, txRep.Status, txRep.GasUsed, txRep.From, txRep.To, txRep.LogCount, len(txRep.Transfers), txRep.SwapEvents, txRep.ApprovalCount,
	)
	if len(deltaLines) > 0 {
		txBody += "\n\n**Net Balance Deltas:**\n" + strings.Join(deltaLines, "\n")
	}
	_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", "Fund-Flow & Receipt Decoder", txBody, map[string]any{"transfers": len(txRep.Transfers), "swaps": txRep.SwapEvents})

	traceNodeID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          traceNodeID,
		AuditID:     sess.ID,
		ParentID:    rootID,
		Worker:      "logic",
		Kind:        "test_run",
		Title:       fmt.Sprintf("Call Trace & Replay (Bloco #%d, %d transfers)", txRep.BlockNumber, len(txRep.Transfers)),
		Description: fmt.Sprintf("Status=%s, Gas=%d, Swaps=%d", txRep.Status, txRep.GasUsed, txRep.SwapEvents),
		Status:      "confirmed",
		Severity:    "info",
		Category:    "economic",
		Confidence:  1.0,
		Evidence: map[string]any{
			"tx_hash":        txRep.TxHash,
			"block_number":   txRep.BlockNumber,
			"balance_deltas": txRep.BalanceDeltas,
			"cast_trace":     txRep.CastTrace,
		},
	})
	_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: traceNodeID, Relation: "verifies"})

	if txRep.CastTrace != "" {
		_, _ = e.postChat(sess.ID, "tool", "logic", "tool_card", "Foundry `cast run` Historical Replay Trace", "```text\n"+truncateText(txRep.CastTrace, 2200)+"\n```", nil)
	}
	if !e.advanceTurn(&sess, 0) {
		return
	}

	// Record detected forensic anomalies as findings
	for _, anom := range txRep.Anomalies {
		aID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID:          aID,
			AuditID:     sess.ID,
			ParentID:    traceNodeID,
			Worker:      "economic",
			Kind:        "finding",
			Title:       "Anomalia Forense On-Chain Detectada",
			Description: anom,
			Status:      "confirmed",
			Severity:    "medium",
			Category:    "economic",
			Confidence:  0.82,
			Remediation: "Correlacionar o bloco N-1 em fork Anvil e validar invariantes de preço/liquidez nos contratos chamados.",
			Evidence:    map[string]any{"tx_hash": txRep.TxHash, "block": txRep.BlockNumber},
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: traceNodeID, ToID: aID, Relation: "supports"})
	}

	// Inspect target contract if present
	if txRep.To != "" {
		if cRep, err := evm.InspectContractOnChain(ctx, txRep.To, rpcURL, e.cfg.WorkspaceDir, e.cfg.EtherscanAPIKey, e.cfg.HeimdallBin); err == nil && cRep.IsContract {
			cMsg := fmt.Sprintf("Alvo `%s` | Proxy: **%v** (impl=`%s`) | Fonte: **%s**\n%s",
				cRep.Address, cRep.Proxy.IsProxy, cRep.Proxy.Implementation, cRep.SourceProvider, evm.FormatBytecodeSummary(cRep.Bytecode))
			_, _ = e.postChat(sess.ID, "tool", "static", "tool_card", "Target Contract & Proxy Inspection", cMsg, nil)
		}
	}

	riskScore := computeRiskScore(0, 0, len(txRep.Anomalies), 0, 0)
	if txRep.Status == "reverted" {
		riskScore += 15
	}
	summary := fmt.Sprintf("Forense Tx #%d concluída (Chain %d): %d transfers ERC-20, %d swaps DEX, %d anomalias sinalizadas. Fund-Flow Graph: %d nós / %d arestas.",
		txRep.BlockNumber, txRep.ChainID, len(txRep.Transfers), txRep.SwapEvents, len(txRep.Anomalies), len(fNodes), len(fEdges))
	sess.Status = graph.AuditCompleted
	sess.Summary = summary
	_ = e.store.UpdateAudit(sess)
	_, _ = e.postChat(sess.ID, "assistant", "remediation", "summary", fmt.Sprintf("Forense On-Chain Concluída — Risk %d/100", riskScore), summary, map[string]any{"risk_score": riskScore})
}

// MODE 2: AUTONOMOUS ON-CHAIN CONTRACT AUDIT (PROXY + SOURCIFY/ETHERSCAN + BYTECODE/HEIMDALL -> FULL PIPELINE)
func (e *Engine) runAddressAuditLoop(ctx context.Context, sess graph.AuditSession) {
	spec := strings.TrimPrefix(sess.TargetPath, "addr:")
	parts := strings.SplitN(spec, "@", 2)
	addr := parts[0]
	rpcURL := e.cfg.DefaultRPCURL
	if len(parts) == 2 && parts[1] != "" {
		rpcURL = parts[1]
	}

	_, _ = e.postChat(sess.ID, "assistant", "planner", "plan", "Plano de Auditoria On-Chain (EVM Mainnet/L2)",
		fmt.Sprintf("Contrato alvo: `%s` via `%s`\n1. `On-Chain Recon` → Checar bytecode, saldo ETH e slots **EIP-1967** (Implementation/Admin/Beacon).\n2. `Source Fetcher` → Baixar Solidity verificado via **Sourcify / Etherscan** ou acionar **Bytecode 4-byte + Heimdall-rs**.\n3. `Audit Pipeline` → Construir Protocol Asset Graph, rodar detectores econômicos, **Slither** e **Aderyn**.", addr, rpcURL), nil)

	cRep, err := evm.InspectContractOnChain(ctx, addr, rpcURL, e.cfg.WorkspaceDir, e.cfg.EtherscanAPIKey, e.cfg.HeimdallBin)
	if err != nil {
		sess.Status = graph.AuditFailed
		sess.Summary = "Erro ao inspecionar contrato on-chain: " + err.Error()
		_ = e.store.UpdateAudit(sess)
		_, _ = e.postChat(sess.ID, "assistant", "recon", "tool_card", "Erro RPC On-Chain", sess.Summary, nil)
		return
	}

	proxyLine := "Não é proxy EIP-1967"
	if cRep.Proxy.IsProxy {
		proxyLine = fmt.Sprintf("**Proxy detectado!** Implementation=`%s` | Admin=`%s` | Beacon=`%s`", cRep.Proxy.Implementation, cRep.Proxy.Admin, cRep.Proxy.Beacon)
	}
	onChainMsg := fmt.Sprintf(
		"ChainID: `%d` | Contrato: **%v** | Saldo ETH (wei): `%s`\n%s\nFonte: **%s** (%d arquivo(s) `.sol`)\n\n%s",
		cRep.ChainID, cRep.IsContract, cRep.ETHBalanceWei, proxyLine, cRep.SourceProvider, len(cRep.StagedFiles), evm.FormatBytecodeSummary(cRep.Bytecode),
	)
	_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", "On-Chain Inspection & Proxy Resolution", onChainMsg, nil)

	// Record on-chain proxy topology in Protocol Asset Graph
	mainNodeID := fmt.Sprintf("%s:onchain:%s", sess.ID, cRep.Address)
	_ = e.store.UpsertAssetNode(graph.AssetNode{
		ID:       mainNodeID,
		AuditID:  sess.ID,
		Type:     "contract",
		Name:     "OnChain " + cRep.Address[:10] + "…",
		FilePath: cRep.Address,
		Metadata: map[string]any{"chain_id": cRep.ChainID, "source_provider": cRep.SourceProvider, "code_bytes": cRep.Bytecode.CodeSizeBytes},
	})
	if cRep.Proxy.Implementation != "" {
		implID := fmt.Sprintf("%s:onchain:%s", sess.ID, cRep.Proxy.Implementation)
		_ = e.store.UpsertAssetNode(graph.AssetNode{ID: implID, AuditID: sess.ID, Type: "contract", Name: "Impl " + cRep.Proxy.Implementation[:10] + "…", FilePath: cRep.Proxy.Implementation})
		_ = e.store.UpsertAssetEdge(graph.AssetEdge{ID: uuid.NewString(), AuditID: sess.ID, SourceID: mainNodeID, TargetID: implID, Relation: "upgrades_to"})
	}
	if cRep.Proxy.Admin != "" {
		admID := fmt.Sprintf("%s:role:%s", sess.ID, cRep.Proxy.Admin)
		_ = e.store.UpsertAssetNode(graph.AssetNode{ID: admID, AuditID: sess.ID, Type: "role", Name: "ProxyAdmin " + cRep.Proxy.Admin[:10] + "…", FilePath: cRep.Proxy.Admin})
		_ = e.store.UpsertAssetEdge(graph.AssetEdge{ID: uuid.NewString(), AuditID: sess.ID, SourceID: mainNodeID, TargetID: admID, Relation: "guarded_by"})
	}

	// If verified Solidity source was downloaded, chain directly into full Solidity + Slither + Economic audit!
	if cRep.VerifiedSource && cRep.StagedDir != "" {
		e.runLocalRepoAuditLoop(ctx, sess, cRep.StagedDir, "onchain")
		return
	}

	// Bytecode-only forensics completion
	rootID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "recon",
		Kind:        "intent",
		Title:       "Bytecode Forensics: " + cRep.Address[:10] + "…",
		Description: onChainMsg,
		Status:      "confirmed",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
		Evidence:    map[string]any{"selectors": cRep.Bytecode.Selectors, "dangerous_opcodes": cRep.Bytecode.DangerousOpcodes},
	})
	if cRep.Bytecode.HeimdallOutput != "" {
		_, _ = e.postChat(sess.ID, "tool", "static", "tool_card", "Heimdall-rs Decompiler Output", "```solidity\n"+truncateText(cRep.Bytecode.HeimdallOutput, 2200)+"\n```", nil)
	}
	for _, op := range cRep.Bytecode.DangerousOpcodes {
		sev := "medium"
		if op == "SELFDESTRUCT" || op == "DELEGATECALL" {
			sev = "high"
		}
		fID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID:          fID,
			AuditID:     sess.ID,
			ParentID:    rootID,
			Worker:      "static",
			Kind:        "finding",
			Title:       fmt.Sprintf("Dangerous Opcode %s in Unverified Bytecode", op),
			Description: fmt.Sprintf("O bytecode on-chain em %s contém o opcode %s sem código-fonte verificado no Sourcify.", cRep.Address, op),
			Status:      "confirmed",
			Severity:    sev,
			Category:    "logic",
			Confidence:  0.85,
			Remediation: "Auditar o fluxo de controle via Heimdall/disassembly para confirmar proteção de acesso sobre o opcode.",
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: fID, Relation: "supports"})
	}

	sess.Status = graph.AuditCompleted
	sess.Summary = fmt.Sprintf("Auditoria on-chain (bytecode-only) em %s (Chain %d): %d bytes, %d seletores resolvidos, %d opcodes sensíveis.",
		cRep.Address, cRep.ChainID, cRep.Bytecode.CodeSizeBytes, len(cRep.Bytecode.ResolvedFuncs), len(cRep.Bytecode.DangerousOpcodes))
	_ = e.store.UpdateAudit(sess)
	_, _ = e.postChat(sess.ID, "assistant", "remediation", "summary", "Auditoria On-Chain Concluída", sess.Summary, nil)
}

// MODE 3: LOCAL REPO (OR STAGED ON-CHAIN VERIFIED SOURCE) CLOSED-LOOP AUDIT
func (e *Engine) runLocalRepoAuditLoop(ctx context.Context, sess graph.AuditSession, repoDir string, origin string) {
	llmClient := e.clientForSession(sess)

	// When an LLM is configured (NVIDIA Kimi/Ollama/LM Studio/OpenAI/Anthropic), run the authentic ARTEX Dual-Graph Planner + 3 Concurrent Workers engine!
	if llmClient.Enabled() {
		e.runArtexDualGraphScheduler(ctx, sess, repoDir, llmClient)
		return
	}

	if origin == "" {
		planText := fmt.Sprintf(
			"Missão recebida para `%s`.\n\n**Plano Autônomo (Closed-Loop):**\n1. `Recon Worker` → Indexar contratos Solidity, heranças, oráculos, papéis e fluxos de valor no **Protocol Asset Graph**.\n2. `Static Worker` → Executar detectores econômicos nativos + **Slither** + **Aderyn** com deduplicação.\n3. `Logic & Formal Worker` → Validar testes Foundry offline, sintetizar invariantes (`.t.sol`) e rodar **Halmos** (se disponível).\n4. `Economic & Remediation Worker` → Calcular Risk Score, consolidar evidências e gerar recomendações técnicas.",
			repoDir,
		)
		_, _ = e.postChat(sess.ID, "assistant", "planner", "plan", "Plano de Execução Multiagente", planText, nil)
	}

	rootID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "intent",
		Title:       "Plano Mestre de Auditoria Blockchain & Economia",
		Description: sess.Objective,
		Status:      "running",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
	})
	if !e.advanceTurn(&sess, 0) {
		return
	}

	files, err := evm.LoadSolidityFiles(repoDir)
	if err != nil || len(files) == 0 {
		msg := "Nenhum arquivo .sol encontrado em: " + repoDir
		if err != nil {
			msg = err.Error()
		}
		sess.Status = graph.AuditFailed
		sess.Summary = msg
		_ = e.store.UpdateAudit(sess)
		_, _ = e.postChat(sess.ID, "assistant", "recon", "tool_card", "Erro no Recon Worker", msg, nil)
		return
	}

	contracts, assetNodes, assetEdges := evm.BuildProtocolGraph(sess.ID, files)
	for _, n := range assetNodes {
		_ = e.store.UpsertAssetNode(n)
	}
	for _, ed := range assetEdges {
		_ = e.store.UpsertAssetEdge(ed)
	}

	reconNodeID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          reconNodeID,
		AuditID:     sess.ID,
		ParentID:    rootID,
		Worker:      "recon",
		Kind:        "evidence",
		Title:       fmt.Sprintf("Protocol Asset Graph: %d contratos, %d nós, %d arestas", len(contracts), len(assetNodes), len(assetEdges)),
		Description: fmt.Sprintf("Arquivos analisados: %d. Superfícies de entrada, oráculos e fluxos ERC-20/Vault indexados.", len(files)),
		Status:      "confirmed",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
		Evidence:    map[string]any{"files": len(files), "contracts": len(contracts), "nodes": len(assetNodes), "edges": len(assetEdges)},
	})
	_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: reconNodeID, Relation: "decomposes"})
	_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card",
		fmt.Sprintf("Recon Worker → %d contratos mapeados", len(contracts)),
		fmt.Sprintf("Protocol Asset Graph atualizado com **%d nós** e **%d relações** em %d arquivo(s) Solidity.", len(assetNodes), len(assetEdges), len(files)), nil)
	if !e.advanceTurn(&sess, 0) {
		return
	}

	builtinFindings := evm.RunStaticAndEconomicChecks(contracts)
	slitherFindings, slitherRep := evm.RunSlither(ctx, repoDir, e.cfg.SlitherBin, e.cfg.FoundryBinDir)
	aderynFindings, aderynRep := evm.RunAderyn(ctx, repoDir, e.cfg.AderynBin)

	for _, tr := range []evm.ToolRunReport{slitherRep, aderynRep} {
		trID := uuid.NewString()
		status := "confirmed"
		if !tr.Available {
			status = "discarded"
		}
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID:          trID,
			AuditID:     sess.ID,
			ParentID:    reconNodeID,
			Worker:      "static",
			Kind:        "tool_run",
			Title:       fmt.Sprintf("Static Tool: %s (%d achados)", strings.ToUpper(tr.Tool), tr.FindingCount),
			Description: tr.Summary,
			Status:      status,
			Severity:    "info",
			Category:    "logic",
			Confidence:  1.0,
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: reconNodeID, ToID: trID, Relation: "verifies"})
	}

	mergedFindings := evm.DeduplicateFindings(builtinFindings, slitherFindings, aderynFindings)
	confirmedFindings := make([]graph.ExplorationNode, 0, len(mergedFindings))
	var findingLines []string
	for _, f := range mergedFindings {
		fID := uuid.NewString()
		node := graph.ExplorationNode{
			ID:          fID,
			AuditID:     sess.ID,
			ParentID:    reconNodeID,
			Worker:      workerForCategory(f.Category),
			Kind:        "finding",
			Title:       f.Title,
			Description: f.Description,
			Status:      "confirmed",
			Severity:    f.Severity,
			Category:    f.Category,
			Confidence:  f.Confidence,
			Remediation: f.Remediation,
			Evidence: map[string]any{
				"rule_id":  f.RuleID,
				"file":     f.FilePath,
				"line":     f.Line,
				"function": f.Function,
				"impact":   f.Impact,
				"snippet":  f.Snippet,
			},
		}
		_ = e.store.UpsertExplorationNode(node)
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: reconNodeID, ToID: fID, Relation: "supports"})
		confirmedFindings = append(confirmedFindings, node)
		findingLines = append(findingLines, fmt.Sprintf("- **[%s | %s]** %s (`%s:%d`)", strings.ToUpper(f.Severity), f.Category, f.Title, f.FilePath, f.Line))
	}

	_, _ = e.postChat(sess.ID, "tool", "static", "finding_card",
		fmt.Sprintf("Static & Economic Workers → %d achados únicos", len(mergedFindings)),
		fmt.Sprintf("Fontes: Built-in=%d | Slither=%d | Aderyn=%d\n\n%s", len(builtinFindings), len(slitherFindings), len(aderynFindings), strings.Join(findingLines, "\n")), nil)
	if !e.advanceTurn(&sess, 0) {
		return
	}

	if sess.RequireApproval {
		ch := make(chan bool, 1)
		e.mu.Lock()
		e.approvals[sess.ID] = ch
		e.mu.Unlock()

		sess.Status = graph.AuditWaitingApproval
		_ = e.store.UpdateAudit(sess)
		_, _ = e.postChat(sess.ID, "system", "planner", "approval", "Aprovação Humana Necessária",
			"O Planner solicita confirmação para executar o sandbox Foundry offline e a suíte de invariantes econômicas (`.t.sol`).", nil)

		select {
		case allowed := <-ch:
			if !allowed {
				sess.Status = graph.AuditCompleted
				sess.Summary = "Execução encerrada pelo operador no gate de aprovação após fase estática."
				_ = e.store.UpdateAudit(sess)
				_, _ = e.postChat(sess.ID, "assistant", "planner", "summary", "Auditoria Encerrada", sess.Summary, nil)
				return
			}
			sess.Status = graph.AuditRunning
			_ = e.store.UpdateAudit(sess)
		case <-time.After(30 * time.Minute):
			sess.Status = graph.AuditFailed
			sess.Summary = "Timeout aguardando aprovação humana."
			_ = e.store.UpdateAudit(sess)
			return
		}
	}

	forgeRes := evm.RunFoundrySandbox(ctx, repoDir, e.cfg.FoundryBinDir)
	forgeNodeID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          forgeNodeID,
		AuditID:     sess.ID,
		ParentID:    rootID,
		Worker:      "logic",
		Kind:        "test_run",
		Title:       fmt.Sprintf("Foundry Project Suite (%d pass / %d fail)", forgeRes.PassedTests, forgeRes.FailedTests),
		Description: fmt.Sprintf("Execução isolada (FOUNDRY_OFFLINE=true) em %dms.", forgeRes.DurationMs),
		Status:      "confirmed",
		Severity:    "info",
		Category:    "invariant",
		Confidence:  1.0,
		Evidence:    map[string]any{"passed": forgeRes.PassedTests, "failed": forgeRes.FailedTests, "output": forgeRes.Output},
	})
	_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: forgeNodeID, Relation: "verifies"})

	invRes, invTokens := evm.GenerateAndRunInvariants(ctx, repoDir, e.cfg.FoundryBinDir, contracts, mergedFindings, llmClient)
	invNodeID := uuid.NewString()
	invSev := "info"
	if len(invRes.BrokenInvariants) > 0 {
		invSev = "critical"
	}
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          invNodeID,
		AuditID:     sess.ID,
		ParentID:    rootID,
		Worker:      "economic",
		Kind:        "invariant_run",
		Title:       fmt.Sprintf("Foundry Invariants (%d quebradas / %d íntegras)", len(invRes.BrokenInvariants), len(invRes.PassedInvariants)),
		Description: fmt.Sprintf("Suíte %s (%s) executada em %dms no sandbox isolado.", invRes.SourceFile, invRes.Mode, invRes.DurationMs),
		Status:      "confirmed",
		Severity:    invSev,
		Category:    "invariant",
		Confidence:  0.95,
		Remediation: "Corrigir cada invariante violada e incorporar ChainArtexInvariants.t.sol ao CI.",
		Evidence: map[string]any{
			"generated":         invRes.Generated,
			"executed":          invRes.Executed,
			"mode":              invRes.Mode,
			"source_file":       invRes.SourceFile,
			"passed_invariants": invRes.PassedInvariants,
			"broken_invariants": invRes.BrokenInvariants,
			"duration_ms":       invRes.DurationMs,
			"solidity_code":     invRes.SolidityCode,
			"output":            invRes.Output,
		},
	})
	_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: invNodeID, Relation: "verifies"})

	invChatBody := fmt.Sprintf("Suíte `%s` (%s) executada em **%dms** (FOUNDRY_OFFLINE=true).\n- **Invariantes violadas:** %d\n- **Invariantes íntegras:** %d",
		invRes.SourceFile, invRes.Mode, invRes.DurationMs, len(invRes.BrokenInvariants), len(invRes.PassedInvariants))
	if len(invRes.BrokenInvariants) > 0 {
		invChatBody += "\n\n**Evidências reproduzíveis:**\n"
		for _, bLine := range invRes.BrokenInvariants {
			invChatBody += "- `" + bLine + "`\n"
		}
	}
	_, _ = e.postChat(sess.ID, "tool", "economic", "tool_card", fmt.Sprintf("Foundry Invariants → %d quebradas", len(invRes.BrokenInvariants)), invChatBody, nil)
	if !e.advanceTurn(&sess, invTokens) {
		return
	}

	// Optional Halmos Symbolic Verification
	if halmosRep := evm.RunHalmos(ctx, repoDir, e.cfg.HalmosBin, e.cfg.FoundryBinDir); halmosRep.Available {
		hID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID:          hID,
			AuditID:     sess.ID,
			ParentID:    rootID,
			Worker:      "logic",
			Kind:        "tool_run",
			Title:       fmt.Sprintf("Halmos Symbolic (%d pass / %d fail)", halmosRep.Passed, halmosRep.Failed),
			Description: truncateText(halmosRep.Output, 300),
			Status:      "confirmed",
			Severity:    "info",
			Category:    "invariant",
			Confidence:  1.0,
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: hID, Relation: "verifies"})
	}

	econDesc, econRemediation, extraFindings, llmTokens := e.runEconomicReasoning(ctx, llmClient, sess, contracts, confirmedFindings)
	econNodeID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          econNodeID,
		AuditID:     sess.ID,
		ParentID:    rootID,
		Worker:      "economic",
		Kind:        "hypothesis",
		Title:       "Modelagem Econômica e Invariantes do Protocolo",
		Description: econDesc,
		Status:      "confirmed",
		Severity:    "info",
		Category:    "economic",
		Confidence:  0.88,
		Remediation: econRemediation,
	})
	_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: econNodeID, Relation: "decomposes"})
	for _, ef := range extraFindings {
		ef.ID = uuid.NewString()
		ef.AuditID = sess.ID
		ef.ParentID = econNodeID
		ef.Worker = "economic"
		ef.Kind = "finding"
		ef.Status = "confirmed"
		_ = e.store.UpsertExplorationNode(ef)
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: econNodeID, ToID: ef.ID, Relation: "supports"})
		confirmedFindings = append(confirmedFindings, ef)
	}
	if !e.advanceTurn(&sess, llmTokens) {
		return
	}

	crit, high, med, low := countSeverities(confirmedFindings)
	riskScore := computeRiskScore(crit, high, med, low, len(invRes.BrokenInvariants))
	summary := fmt.Sprintf(
		"Risk Score: %d/100 | %d contratos (%d arquivos). Achados únicos: %d Critical, %d High, %d Medium, %d Low. Invariantes Foundry: %d quebradas / %d íntegras.",
		riskScore, len(contracts), len(files), crit, high, med, low, len(invRes.BrokenInvariants), len(invRes.PassedInvariants),
	)

	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "intent",
		Title:       "Plano Mestre de Auditoria Blockchain & Economia",
		Description: summary,
		Status:      "confirmed",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
		Evidence:    map[string]any{"risk_score": riskScore, "broken_invariants": len(invRes.BrokenInvariants)},
	})

	sess.Status = graph.AuditCompleted
	sess.Summary = summary
	_ = e.store.UpdateAudit(sess)

	_, _ = e.postChat(sess.ID, "assistant", "remediation", "summary",
		fmt.Sprintf("Auditoria Concluída — Economic Risk Score: %d/100", riskScore),
		summary+"\n\nVocê pode continuar conversando aqui para pedir **patches Solidity**, aprofundar funções específicas ou iniciar uma análise forense de qualquer **endereço `0x...` ou Tx Hash**.",
		map[string]any{"risk_score": riskScore},
	)
}

func (e *Engine) runEconomicReasoning(
	ctx context.Context,
	client *llm.Client,
	sess graph.AuditSession,
	contracts []evm.ContractInfo,
	findings []graph.ExplorationNode,
) (string, string, []graph.ExplorationNode, int) {
	if !client.Enabled() {
		invariants := []string{
			"1. Solvência: totalAssets() >= soma de todos os direitos de resgate após taxas.",
			"2. Conservação de Valor: nenhuma sequência de operações extrai mais ativos do que o aportado + rendimento legítimo.",
			"3. Integridade de Oráculo: preços em colateralização/liquidação resistem a manipulação intra-bloco (flash loans).",
			"4. Arredondamento Defensivo: arredondar sempre a favor do protocolo.",
		}
		desc := fmt.Sprintf("Análise econômica determinística sobre %d contratos e %d achados:\n%s", len(contracts), len(findings), strings.Join(invariants, "\n"))
		return desc, "Incorporar ChainArtexInvariants.t.sol ao CI e corrigir os vetores identificados.", nil, 0
	}

	var sb strings.Builder
	sb.WriteString("Protocolo: " + sess.Name + "\nObjetivo: " + sess.Objective + "\nContratos:\n")
	for _, c := range contracts {
		sb.WriteString(fmt.Sprintf("- %s (%s) funções=%d oracles=%v roles=%v\n", c.Name, c.FilePath, len(c.Functions), c.Oracles, c.Roles))
	}
	sb.WriteString("\nAchados:\n")
	for _, f := range findings {
		sb.WriteString(fmt.Sprintf("- [%s/%s] %s: %s\n", f.Severity, f.Category, f.Title, f.Description))
	}

	systemPrompt := `Você é o Economic & Logic Auditor Worker do ChainArtex. Responda estritamente em JSON válido: {"summary":"...","remediation":"...","findings":[{"title":"...","description":"...","severity":"critical|high|medium|low","category":"economic|logic|oracle|rounding|accounting|invariant","confidence":0.8,"remediation":"..."}]}`
	resp, err := client.Chat(ctx, systemPrompt, sb.String())
	if err != nil {
		return "Fallback heurístico acionado (erro LLM: " + err.Error() + ")", "Verificar endpoint LLM.", nil, 0
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(resp.Content), "```json"), "```"), "```")
	var parsed struct {
		Summary     string `json:"summary"`
		Remediation string `json:"remediation"`
		Findings    []struct {
			Title       string  `json:"title"`
			Description string  `json:"description"`
			Severity    string  `json:"severity"`
			Category    string  `json:"category"`
			Confidence  float64 `json:"confidence"`
			Remediation string  `json:"remediation"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return resp.Content, "Validar invariantes no Foundry.", nil, resp.TokensUsed
	}
	extras := make([]graph.ExplorationNode, 0, len(parsed.Findings))
	for _, pf := range parsed.Findings {
		if strings.TrimSpace(pf.Title) != "" {
			extras = append(extras, graph.ExplorationNode{
				Title: pf.Title, Description: pf.Description, Severity: pf.Severity,
				Category: pf.Category, Confidence: pf.Confidence, Remediation: pf.Remediation,
			})
		}
	}
	return parsed.Summary, parsed.Remediation, extras, resp.TokensUsed
}

func computeRiskScore(crit, high, med, low, brokenInv int) int {
	score := crit*25 + high*15 + med*8 + low*3 + brokenInv*12
	if score > 100 {
		return 100
	}
	return score
}

func workerForCategory(cat string) string {
	switch cat {
	case "economic", "oracle", "rounding", "accounting":
		return "economic"
	case "reentrancy", "access_control", "logic", "invariant":
		return "logic"
	default:
		return "static"
	}
}

func countSeverities(nodes []graph.ExplorationNode) (crit, high, med, low int) {
	for _, n := range nodes {
		switch strings.ToLower(n.Severity) {
		case "critical":
			crit++
		case "high":
			high++
		case "medium":
			med++
		case "low":
			low++
		}
	}
	return
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func ExtractInvariantSolidity(snap graph.AuditSnapshot) string {
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "invariant_run" {
			if code, ok := n.Evidence["solidity_code"].(string); ok && code != "" {
				return code
			}
		}
	}
	return ""
}

func RenderMarkdownReport(snap graph.AuditSnapshot) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Relatório Forense & Auditoria ChainArtex — %s\n\n", snap.Session.Name))
	b.WriteString(fmt.Sprintf("- **Audit ID:** `%s`\n", snap.Session.ID))
	b.WriteString(fmt.Sprintf("- **Alvo:** `%s`\n", snap.Session.TargetPath))
	b.WriteString(fmt.Sprintf("- **Status:** `%s` (Turnos: %d/%d | Tokens: %d/%d)\n",
		snap.Session.Status, snap.Session.CurrentTurn, snap.Session.MaxTurns, snap.Session.TokensUsed, snap.Session.MaxTokenBudget))
	b.WriteString(fmt.Sprintf("- **Provider/Model:** `%s` / `%s`\n\n", snap.Session.LLMProvider, snap.Session.LLMModel))
	b.WriteString("## Resumo Executivo\n\n" + snap.Session.Summary + "\n\n")
	b.WriteString(fmt.Sprintf("## Grafo (Protocol / Fund-Flow)\n\n- **Nós:** %d | **Relações:** %d\n\n", len(snap.AssetNodes), len(snap.AssetEdges)))

	b.WriteString("## Achados Confirmados\n\n")
	idx := 0
	for _, n := range snap.ExplorationNodes {
		if n.Kind != "finding" {
			continue
		}
		idx++
		b.WriteString(fmt.Sprintf("### %d. [%s] %s\n\n", idx, strings.ToUpper(n.Severity), n.Title))
		b.WriteString(fmt.Sprintf("- **Categoria:** `%s` | **Worker:** `%s` | **Confiança:** `%.0f%%`\n", n.Category, n.Worker, n.Confidence*100))
		if file, ok := n.Evidence["file"]; ok {
			b.WriteString(fmt.Sprintf("- **Local:** `%v:%v`\n", file, n.Evidence["line"]))
		}
		b.WriteString("\n" + n.Description + "\n\n")
		if n.Remediation != "" {
			b.WriteString("**Remediação:** " + n.Remediation + "\n\n")
		}
	}
	if idx == 0 {
		b.WriteString("Nenhum achado crítico ou de alta severidade registrado.\n")
	}
	return b.String()
}
