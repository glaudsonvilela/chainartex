package main

import (
	"chainartex/internal/agent"
	"chainartex/internal/config"
	"chainartex/internal/discoverybench"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func save(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}
func binary(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}
func fileHash(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func run() error {
	model := flag.String("model", "", "explicit authenticated Codex model")
	effort := flag.String("effort", "medium", "reasoning effort")
	solcFlag := flag.String("solc", "", "preinstalled solc 0.8.20")
	forgeFlag := flag.String("forge", "forge", "preinstalled forge")
	codexFlag := flag.String("codex", "codex", "authenticated Codex CLI")
	outFlag := flag.String("out", "", "new evidence directory")
	reps := flag.Int("repetitions", 1, "independent repetitions (1..5)")
	seed := flag.Int64("seed", 29, "case-order seed")
	turns := flag.Int("turns", 8, "maximum planner turns per case")
	tokens := flag.Int("tokens", 60000, "token budget checked between responses")
	seconds := flag.Int("seconds", 240, "deadline per case")
	flag.Parse()
	if *model == "" || *solcFlag == "" || *outFlag == "" || *reps < 1 || *reps > 5 || *turns < 1 || *turns > 20 || *tokens < 1000 || *tokens > 250000 || *seconds < 1 || *seconds > 900 {
		return fmt.Errorf("provide model/solc/new out; bounded repetitions, turns, tokens and seconds required")
	}
	forge, err := binary(*forgeFlag)
	if err != nil {
		return err
	}
	solc, err := binary(*solcFlag)
	if err != nil {
		return err
	}
	codex, err := binary(*codexFlag)
	if err != nil {
		return err
	}
	for _, name := range []string{"bwrap", "prlimit"} {
		if _, err := binary(name); err != nil {
			return err
		}
	}
	versions := map[string]string{"go": runtime.Version()}
	toolHashes := map[string]string{}
	for name, path := range map[string]string{"solc": solc, "forge": forge, "codex": codex} {
		digest, err := fileHash(path)
		if err != nil {
			return err
		}
		toolHashes[name] = digest
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executableHash, err := fileHash(executable)
	if err != nil {
		return err
	}
	revision, _ := exec.Command("git", "rev-parse", "HEAD").Output()
	dirty, _ := exec.Command("git", "status", "--porcelain").Output()
	for name, path := range map[string]string{"solc": solc, "forge": forge, "codex": codex} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		b, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
		cancel()
		if err != nil {
			return err
		}
		versions[name] = strings.TrimSpace(string(b))
	}
	if !strings.Contains(versions["solc"], "0.8.20+commit.a1b79de6") {
		return fmt.Errorf("requires pinned solc 0.8.20")
	}
	out, err := filepath.Abs(*outFlag)
	if err != nil {
		return err
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		return fmt.Errorf("output must not exist: preserve earlier measurements")
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	cases := discoverybench.Cases()
	random := rand.New(rand.NewSource(*seed))
	var outcomes []discoverybench.Outcome
	var entries []map[string]any
	var allInput, allOutput, allCached int
	usageComplete := true
	start := time.Now()
	sandbox := discoverybench.Sandbox{Forge: forge, Solc: solc}
	for repeat := 1; repeat <= *reps; repeat++ {
		order := random.Perm(len(cases))
		for _, index := range order {
			c := cases[index]
			number := len(entries) + 1
			label := fmt.Sprintf("case-%03d", number)
			caseOut := filepath.Join(out, label)
			if err := os.Mkdir(caseOut, 0700); err != nil {
				return err
			}
			workspace, err := os.MkdirTemp("", "chainartex-discovery-")
			if err != nil {
				return err
			}
			if err := os.Mkdir(filepath.Join(workspace, "src"), 0700); err != nil {
				os.RemoveAll(workspace)
				return err
			}
			if err := os.WriteFile(filepath.Join(workspace, "src", "Subject.sol"), []byte(c.Source), 0600); err != nil {
				os.RemoveAll(workspace)
				return err
			}
			store, err := storage.Open(filepath.Join(workspace, "audit.db"))
			if err != nil {
				os.RemoveAll(workspace)
				return err
			}
			inference := &discoverybench.Codex{Binary: codex, Model: *model, Effort: *effort}
			evaluator := &discoverybench.Evaluator{Case: c, Sandbox: sandbox}
			cfg := config.Config{WorkspaceDir: workspace, LLMProvider: "heuristic", LLMModel: *model, MaxTurns: *turns, MaxTokenBudget: *tokens}
			engine, err := agent.NewLocalEvaluationEngine(cfg, store, agent.LocalEvaluation{Root: workspace, Prompt: discoverybench.Prompt, Infer: inference.Infer, Tool: evaluator.Tool})
			if err != nil {
				store.Close()
				os.RemoveAll(workspace)
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*seconds)*time.Second)
			before := time.Now()
			fmt.Printf("%s repetition=%d: planner started\n", label, repeat)
			snap, runErr := engine.RunAuditSync(ctx, agent.StartAuditRequest{Name: label, TargetPath: workspace, Objective: discoverybench.Objective(c), MaxTurns: *turns, MaxTokenBudget: *tokens})
			deadline := ctx.Err() != nil
			cancel()
			gradeCtx, gradeCancel := context.WithTimeout(context.Background(), 40*time.Second)
			score := evaluator.Grade(gradeCtx, runErr == nil && !deadline && snap.Session.Status == graph.AuditCompleted)
			gradeCancel()
			elapsed := time.Since(before).Milliseconds()
			outcome := discoverybench.Outcome{Vulnerable: c.Vulnerable, Decision: evaluator.Decision, Score: score}
			outcomes = append(outcomes, outcome)
			input, output, cached := 0, 0, 0
			for _, record := range inference.Records {
				input += record.InputTokens
				output += record.OutputTokens
				cached += record.CachedTokens
			}
			usageComplete = usageComplete && !inference.IncompleteUsage
			allInput += input
			allOutput += output
			allCached += cached
			entry := map[string]any{"id": label, "case_key": c.Key, "repetition": repeat, "outcome": outcome, "duration_ms": elapsed, "turns": snap.Session.CurrentTurn, "usage_complete": !inference.IncompleteUsage, "input_tokens": input, "output_tokens": output, "cached_input_tokens": cached, "status": snap.Session.Status, "deadline": deadline, "rejected_actions": evaluator.RejectedActions, "source_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(c.Source))), "control_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(c.Repaired)))}
			if runErr != nil {
				entry["error"] = runErr.Error()
			}
			entries = append(entries, entry)
			for name, contents := range map[string]string{"Subject.sol": c.Source, "control.sol": c.Repaired, "specification.txt": c.Specification} {
				if err := os.WriteFile(filepath.Join(caseOut, name), []byte(contents), 0600); err != nil {
					store.Close()
					os.RemoveAll(workspace)
					return err
				}
			}
			for name, value := range map[string]any{"result.json": entry, "inference.json": inference.Records, "proofs.json": evaluator.Proofs, "snapshot.json": snap} {
				if err := save(filepath.Join(caseOut, name), value); err != nil {
					store.Close()
					os.RemoveAll(workspace)
					return err
				}
			}
			store.Close()
			os.RemoveAll(workspace)
			fmt.Printf("%s: %s; %d turns; %d tokens; %dms\n", label, score.Class, snap.Session.CurrentTurn, input+output, elapsed)
			report := map[string]any{"profile": "ChainArtex Norma local evaluation, closed tool registry, Codex inference; not full worker/judge pipeline", "agent_runtime": "BaaRai/Norma v0.4.13", "git_revision": strings.TrimSpace(string(revision)), "git_dirty": len(dirty) > 0, "runner_sha256": executableHash, "tool_sha256": toolHashes, "usage_complete": usageComplete, "model": *model, "effort": *effort, "versions": versions, "seed": *seed, "limits": map[string]int{"turns": *turns, "tokens_between_responses": *tokens, "seconds": *seconds}, "metrics": discoverybench.Summarize(outcomes), "completed_cases": len(entries), "planned_cases": len(cases) * *reps, "cases": entries, "input_tokens": allInput, "cached_input_tokens": allCached, "output_tokens": allOutput, "cost_usd": nil, "duration_ms": time.Since(start).Milliseconds(), "prompt_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(discoverybench.Prompt)))}
			if err := save(filepath.Join(out, "report.json"), report); err != nil {
				return err
			}
		}
	}
	fmt.Printf("Report: %s\n", filepath.Join(out, "report.json"))
	return nil
}
