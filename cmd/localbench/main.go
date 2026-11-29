// localbench executes only the repository's allowlisted local fixtures in a fresh
// temporary project. No RPC, external source imports, keys, LLM or broadcast.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"chainartex/internal/evm"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	solcFlag := flag.String("solc", "", "absolute path to preinstalled solc 0.8.20")
	forgeFlag := flag.String("forge", "forge", "preinstalled forge executable")
	outFlag := flag.String("out", "", "output directory for evidence (required)")
	flag.Parse()
	if *solcFlag == "" || *outFlag == "" {
		return fmt.Errorf("-solc and -out are required; run from repository root")
	}
	solc, err := filepath.Abs(*solcFlag)
	if err != nil {
		return err
	}
	forge, err := exec.LookPath(*forgeFlag)
	if err != nil {
		return err
	}
	forge, err = filepath.Abs(forge)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(*outFlag)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	project, err := os.MkdirTemp("", "chainartex-localbench-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(project)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := []string{"PATH=" + filepath.Dir(forge) + ":/usr/bin:/bin", "HOME=" + project, "FOUNDRY_DISABLE_NIGHTLY_WARNING=1"}
	execute := func(name string, input []byte, args ...string) ([]byte, []byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = project
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(input)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stdout.Bytes(), stderr.Bytes(), err
	}
	sv, _, err := execute(solc, nil, "--version")
	if err != nil {
		return err
	}
	if !strings.Contains(string(sv), "Version: 0.8.20+commit.a1b79de6") {
		return fmt.Errorf("requires solc 0.8.20+commit.a1b79de6")
	}
	fv, _, err := execute(forge, nil, "--version")
	if err != nil {
		return err
	}
	sourceInputs := map[string]any{}
	sourceContents := map[string]string{}
	hashes := map[string]string{}
	for _, name := range []string{"foundry.toml", "src/Vault.sol", "test/Properties.t.sol"} {
		b, err := os.ReadFile(filepath.Join("benchmarks/local", name))
		if err != nil {
			return err
		}
		path := filepath.Join(project, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, b, 0644); err != nil {
			return err
		}
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(b))
		if strings.HasSuffix(name, ".sol") {
			sourceInputs[name] = map[string]string{"content": string(b)}
		}
		if strings.HasPrefix(name, "src/") {
			sourceContents[name] = string(b)
		}
	}
	input, err := json.Marshal(map[string]any{"language": "Solidity", "sources": sourceInputs, "settings": map[string]any{"evmVersion": "paris", "outputSelection": map[string]any{"*": map[string]any{"": []string{"ast"}, "*": []string{"abi", "storageLayout", "evm.methodIdentifiers"}}}}})
	if err != nil {
		return err
	}
	started := time.Now()
	compiled, stderr, err := execute(solc, input, "--standard-json")
	if err != nil {
		return fmt.Errorf("compiler: %w: %s", err, stderr)
	}
	model, err := evm.ParseCompilerModel(compiled)
	if err != nil {
		return err
	}
	tests, testErrOutput, testErr := execute(forge, nil, "test", "--offline", "--use", solc, "--json")
	metrics, err := evm.InterpretLocalBenchmark(tests)
	if err != nil {
		return fmt.Errorf("test results: %w (%v; %s)", err, testErr, testErrOutput)
	}
	if testErr != nil && metrics.TruePositive+metrics.FalsePositive == 0 {
		return testErr
	}
	cov, covErrOutput, covErr := execute(forge, nil, "coverage", "--offline", "--use", solc, "--report", "lcov", "--report-file", "lcov.info")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Expected fixture violations make forge exit 1. Any other exit is infrastructure failure.
	if covErr != nil {
		if exit, ok := covErr.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
			return fmt.Errorf("coverage: %w", covErr)
		}
	}
	lcov, err := os.ReadFile(filepath.Join(project, "lcov.info"))
	if err != nil {
		return err
	}
	coverage, err := evm.ParseLocalLCOV(string(lcov), sourceContents)
	if err != nil {
		return err
	}
	elapsed := time.Since(started)
	artifacts := map[string][]byte{"compiler-input.json": input, "compiler-output.json": compiled, "tests.json": tests, "coverage.log": append(cov, covErrOutput...), "lcov.info": lcov}
	for name, data := range artifacts {
		if err := os.WriteFile(filepath.Join(out, name), data, 0644); err != nil {
			return err
		}
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	report := map[string]any{"scope": "local hand-written property checks; not autonomous discovery", "metrics": metrics, "coverage": coverage, "compiler_model": model, "solc": strings.TrimSpace(string(sv)), "forge": strings.TrimSpace(string(fv)), "duration_ms": elapsed.Milliseconds(), "sha256": hashes, "limitations": []string{"line hits do not verify properties or state coupling", "coverage anchor warnings retained in coverage.log", "no ARTEX comparison run; no discovery gain measured", "two known defect families, four fixtures; no generalization"}}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "report.json"), encoded, 0644); err != nil {
		return err
	}
	fmt.Printf("Local cases=%d TP=%d TN=%d FP=%d FN=%d; %dms; report=%s\n", metrics.Cases, metrics.TruePositive, metrics.TrueNegative, metrics.FalsePositive, metrics.FalseNegative, elapsed.Milliseconds(), filepath.Join(out, "report.json"))
	if metrics.FalsePositive+metrics.FalseNegative > 0 {
		return fmt.Errorf("benchmark regression")
	}
	return nil
}
