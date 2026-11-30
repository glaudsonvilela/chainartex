package evm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxRejectsUnsafeNamesBeforeExecution(t *testing.T) {
	for _, name := range []string{"", "../outside", "../../outside", "/tmp/outside", `..\outside`, "a/b", "a\x00b", "a\nb", strings.Repeat("a", 129)} {
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			r := RunAdversarialSandbox(context.Background(), SandboxExecOptions{TestName: name})
			if r.Compiled || r.Passed || r.IsolationMode != "" || !strings.HasPrefix(r.Output, "invalid test name:") {
				t.Fatalf("invalid input reached executor: %+v", r)
			}
		})
	}
}

func TestSandboxStagingConfinesSourceReads(t *testing.T) {
	for name, stage := range map[string]func(string, string) error{"dependencies": stageRepoPreserveDependencies, "invariants": copyProjectForSandbox} {
		t.Run(name, func(t *testing.T) {
			outside := filepath.Join(t.TempDir(), "secret.sol")
			if err := os.WriteFile(outside, []byte("private fixture sentinel"), 0600); err != nil {
				t.Fatal(err)
			}
			src, dst := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(src, "Escape.sol")); err != nil {
				t.Fatal(err)
			}
			if err := stage(src, dst); err == nil {
				t.Fatal("accepted file symlink outside source root")
			}
			if _, err := os.Stat(filepath.Join(dst, "Escape.sol")); !os.IsNotExist(err) {
				t.Fatal("external source was copied")
			}
		})
	}
}

func TestSandboxStagingPreservesLocalSource(t *testing.T) {
	for name, stage := range map[string]func(string, string) error{"dependencies": stageRepoPreserveDependencies, "invariants": copyProjectForSandbox} {
		t.Run(name, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			code := []byte("pragma solidity ^0.8.20; contract Fixture {}")
			if err := os.WriteFile(filepath.Join(src, "Fixture.sol"), code, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("Fixture.sol", filepath.Join(src, "Alias.sol")); err != nil {
				t.Fatal(err)
			}
			if err := stage(src, dst); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"Fixture.sol", "Alias.sol"} {
				got, err := os.ReadFile(filepath.Join(dst, file))
				if err != nil || string(got) != string(code) {
					t.Fatalf("source changed: %s: %v", file, err)
				}
			}
		})
	}
}

// Execute a fake local tool through the invariant runner, without compiler,
// network, model, production state, or real credentials.
func TestInvariantRunnerDoesNotInheritHostCredentials(t *testing.T) {
	t.Setenv("NVIDIA_API_KEY", "synthetic-provider-secret")
	t.Setenv("CHAINARTEX_API_TOKEN", "synthetic-app-secret")
	t.Setenv("UNRELATED_TEST_SECRET", "synthetic-other-secret")
	repo, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "foundry.toml"), []byte("[profile.default]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
printf 'tool-ran:%s:%s:%s:offline=%s' "$NVIDIA_API_KEY" "$CHAINARTEX_API_TOKEN" "$UNRELATED_TEST_SECRET" "$FOUNDRY_OFFLINE"
`
	if err := os.WriteFile(filepath.Join(bin, "forge"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r, _ := GenerateAndRunInvariants(context.Background(), repo, bin, nil, nil, nil)
	if !r.Executed || r.Output != "tool-ran::::offline=true" {
		t.Fatalf("unexpected environment result: executed=%v output=%q", r.Executed, r.Output)
	}
}
