package agent

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ExecutionGuard enforces hard ARTEX-style boundaries between LLM decisions and tool execution.
// ChainArtex v5 separates:
//  1. Exploration token budget (Planner + Squad Workers) vs Reserved Verification Vault (PoC-Prover, Auto-Fuzzer, LLM Judge),
//  2. Planner turns vs Worker steps,
//  3. Shared Code Knowledge Digest (preventing 90+ redundant re-reads of the same files),
//  4. Live Stop & User-Hint Steering channels for continuous Hunt-Until-Critical campaigns.
type ExecutionGuard struct {
	mu                  sync.Mutex
	seenIntents         map[string]bool
	readFiles           map[string]bool
	readCounts          map[string]int
	codeDigests         map[string]string
	turnsUsed           int
	previousTurns       int
	previousTokens      int
	maxTurns            int
	workerStepsUsed     int
	maxWorkerSteps      int
	explorationTokens   int
	maxExploreTokens    int
	verificationTokens  int
	maxVerifyTokens     int
	stopRequested       bool
	continuous          bool
	userHints           []string
	verifiedCriticalCnt int
	creativeWavesRun    int
	invariantCampaigns  int
}

// Continuous missions count usage but have no cumulative turn/token ceiling.
// Per-request timeouts and explicit operator stops remain effective.
const unlimitedBudget = int(^uint(0) >> 1)

func (g *ExecutionGuard) EnableContinuous() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.continuous = true
}

func NewExecutionGuard(maxTurns, maxTokens int) *ExecutionGuard {
	if maxTurns <= 0 {
		maxTurns = 80
	}
	if maxTokens <= 0 {
		maxTokens = 1000000
	}
	maxW := maxTurns * 6
	if maxW < 60 {
		maxW = 60
	}
	// Reserve 25% (minimum 250k tokens if budget allows) exclusively for PoC-Prover, Auto-Fuzzer, and Judge!
	verifyReserve := maxTokens / 4
	if verifyReserve < 250000 && maxTokens >= 500000 {
		verifyReserve = 250000
	}
	exploreCap := maxTokens - verifyReserve
	if exploreCap < 10000 {
		exploreCap = maxTokens
		verifyReserve = maxTokens / 2
	}
	return &ExecutionGuard{
		seenIntents:      make(map[string]bool),
		readFiles:        make(map[string]bool),
		readCounts:       make(map[string]int),
		codeDigests:      make(map[string]string),
		maxTurns:         maxTurns,
		maxWorkerSteps:   maxW,
		maxExploreTokens: exploreCap,
		maxVerifyTokens:  verifyReserve,
	}
}

// Continue from persisted totals without replenishing an interrupted budget.
// The remaining tokens get a fresh exploration/verification split because the
// old split is not persisted; total historical usage is still counted exactly.
func newExecutionGuardWithUsage(maxTurns, maxTokens, usedTurns, usedTokens int) *ExecutionGuard {
	remainingTurns, remainingTokens := max(0, maxTurns-usedTurns), max(0, maxTokens-usedTokens)
	g := NewExecutionGuard(max(1, remainingTurns), max(1, remainingTokens))
	g.maxTurns = remainingTurns
	g.previousTurns, g.previousTokens = usedTurns, usedTokens
	if g.maxExploreTokens+g.maxVerifyTokens > remainingTokens {
		g.maxVerifyTokens = remainingTokens / 4
		g.maxExploreTokens = remainingTokens - g.maxVerifyTokens
	}
	return g
}

// Consume accounts for Planner turns and Exploration tokens.
func (g *ExecutionGuard) Consume(turns, tokens int) (curTurns, totalTokens int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.turnsUsed += turns
	g.explorationTokens += tokens
	totalTokens = g.previousTokens + g.explorationTokens + g.verificationTokens
	ok = !g.stopRequested && (g.continuous || (g.turnsUsed <= g.maxTurns && g.explorationTokens <= g.maxExploreTokens))
	return g.previousTurns + g.turnsUsed, totalTokens, ok
}

// ConsumeWorkerStep accounts for an individual Worker step without consuming Planner turns.
func (g *ExecutionGuard) ConsumeWorkerStep(tokens int) (curSteps, totalTokens int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.workerStepsUsed++
	g.explorationTokens += tokens
	totalTokens = g.previousTokens + g.explorationTokens + g.verificationTokens
	ok = !g.stopRequested && (g.continuous || (g.workerStepsUsed <= g.maxWorkerSteps && g.explorationTokens <= g.maxExploreTokens))
	return g.workerStepsUsed, totalTokens, ok
}

// ConsumeVerificationTokens draws from the dedicated Verification Reserve vault (PoC-Prover, Auto-Fuzzer, Judge)
// so verification is NEVER starved by heavy exploration waves.
func (g *ExecutionGuard) ConsumeVerificationTokens(tokens int) (verifyLeft, totalTokens int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.verificationTokens += tokens
	verifyLeft = g.maxVerifyTokens - g.verificationTokens
	if g.continuous {
		verifyLeft = unlimitedBudget
	}
	totalTokens = g.previousTokens + g.explorationTokens + g.verificationTokens
	ok = !g.stopRequested && verifyLeft > 0
	return verifyLeft, totalTokens, ok
}

func (g *ExecutionGuard) VerificationBudgetRemaining() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopRequested {
		return 0
	}
	if g.continuous {
		return unlimitedBudget
	}
	return g.maxVerifyTokens - g.verificationTokens
}

func (g *ExecutionGuard) BudgetRemaining() (turnsLeft, exploreTokensLeft int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopRequested {
		return 0, 0
	}
	if g.continuous {
		return unlimitedBudget, unlimitedBudget
	}
	return g.maxTurns - g.turnsUsed, g.maxExploreTokens - g.explorationTokens
}

func (g *ExecutionGuard) WorkerBudgetRemaining() (stepsLeft, exploreTokensLeft int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopRequested {
		return 0, 0
	}
	if g.continuous {
		return unlimitedBudget, unlimitedBudget
	}
	return g.maxWorkerSteps - g.workerStepsUsed, g.maxExploreTokens - g.explorationTokens
}

func (g *ExecutionGuard) TokensUsed() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.previousTokens + g.explorationTokens + g.verificationTokens
}

// ExtendBudget adds fresh turns and tokens for continuous Hunt-Until-Critical / Continue Campaign mode.
func (g *ExecutionGuard) ExtendBudget(extraTurns, extraExploreTokens, extraVerifyTokens int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopRequested = false
	g.maxTurns += extraTurns
	g.maxWorkerSteps += extraTurns * 6
	g.maxExploreTokens += extraExploreTokens
	g.maxVerifyTokens += extraVerifyTokens
}

func (g *ExecutionGuard) RequestStop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopRequested = true
}

func (g *ExecutionGuard) StopRequested() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopRequested
}

func (g *ExecutionGuard) InjectUserHint(hint string) {
	h := strings.TrimSpace(hint)
	if h == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.userHints = append(g.userHints, h)
}

func (g *ExecutionGuard) DrainUserHints() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.userHints) == 0 {
		return nil
	}
	out := append([]string(nil), g.userHints...)
	g.userHints = nil
	return out
}

func (g *ExecutionGuard) MarkVerifiedCritical() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.verifiedCriticalCnt++
}

func (g *ExecutionGuard) VerifiedCriticalCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.verifiedCriticalCnt
}

func (g *ExecutionGuard) RecordCreativeWave() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.creativeWavesRun++
	return g.creativeWavesRun
}

func (g *ExecutionGuard) CreativeWavesRun() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.creativeWavesRun
}

func (g *ExecutionGuard) RecordInvariantCampaign() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.invariantCampaigns++
	return g.invariantCampaigns
}

func (g *ExecutionGuard) InvariantCampaignsRun() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.invariantCampaigns
}

// RecordFileRead marks a repository file as genuinely inspected for honest subsystem coverage
// and tracks read frequency to avoid wasteful 90x re-reads of the same code.
func (g *ExecutionGuard) RecordFileRead(relFile string) int {
	clean := strings.TrimPrefix(filepath.Clean(strings.TrimSpace(relFile)), "./")
	if clean == "" || clean == "." {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.readFiles[clean] = true
	g.readCounts[clean]++
	return g.readCounts[clean]
}

// RecordCodeDigest stores a compact reusable summary for a file/function so workers share knowledge without re-reading.
func (g *ExecutionGuard) RecordCodeDigest(key, digest string) {
	key = strings.TrimSpace(key)
	digest = strings.TrimSpace(digest)
	if key == "" || digest == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.codeDigests[key] = digest
}

// FormatSharedDigest returns a compact shared knowledge digest of already-inspected contracts/functions.
func (g *ExecutionGuard) FormatSharedDigest(maxEntries int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.codeDigests) == 0 {
		return ""
	}
	keys := make([]string, 0, len(g.codeDigests))
	for k := range g.codeDigests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if maxEntries > 0 && len(keys) > maxEntries {
		keys = keys[:maxEntries]
	}
	var sb strings.Builder
	sb.WriteString("MEMÓRIA COMPARTILHADA DE CÓDIGO JÁ LIDO (NÃO releia arquivos inteiros sem necessidade — foque em testar/provar em Foundry!):\n")
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", k, g.codeDigests[k]))
	}
	return sb.String()
}

func (g *ExecutionGuard) ReadFilesSnapshot() map[string]bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cp := make(map[string]bool, len(g.readFiles))
	for k, v := range g.readFiles {
		cp[k] = v
	}
	return cp
}

// RegisterIntent deduplicates intents by (anchor, normalized title) so workers never duplicate work.
func (g *ExecutionGuard) RegisterIntent(anchorID, title string) bool {
	key := strings.ToLower(strings.TrimSpace(anchorID)) + "|" + strings.ToLower(strings.TrimSpace(title))
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seenIntents[key] {
		return false
	}
	g.seenIntents[key] = true
	return true
}

// ValidateReadPath enforces a strict path jail inside repoDir.
func ValidateReadPath(repoDir, relFile string) (string, error) {
	if strings.TrimSpace(relFile) == "" {
		return "", fmt.Errorf("guard: empty file path (passe o argumento 'file', ex: {\"file\": \"contracts/Pool.sol\"})")
	}
	if filepath.IsAbs(relFile) {
		return "", fmt.Errorf("guard: absolute paths are blocked (%s)", relFile)
	}
	clean := filepath.Clean(relFile)
	if strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("guard: path traversal blocked (%s)", relFile)
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(filepath.Join(absRepo, clean))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(absTarget, absRepo+string(filepath.Separator)) && absTarget != absRepo {
		return "", fmt.Errorf("guard: target escapes repository root")
	}
	return absTarget, nil
}

// ValidateFoundryCode ensures LLM-generated Solidity proofs stay strictly inside the offline EVM sandbox.
func ValidateFoundryCode(code string) error {
	lower := strings.ToLower(code)
	blocked := []string{
		".ffi(",
		"vm.writefile",
		"vm.removefile",
		"vm.writejson",
		"vm.envstring",
		"vm.envuint",
		"vm.envbytes",
		"vm.broadcast",
		"vm.startbroadcast",
	}
	for _, b := range blocked {
		if strings.Contains(lower, b) {
			return fmt.Errorf("guard: blocked unsafe Foundry cheatcode '%s' in sandbox proof", b)
		}
	}
	return nil
}
