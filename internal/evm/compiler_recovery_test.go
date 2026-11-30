package evm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxCompilationClassification(t *testing.T) {
	cases := []struct {
		name, out                string
		failed, compiled, passed bool
	}{
		{"missing", "Error: can't install missing solc 0.8.23 in offline mode", true, false, false},
		{"permission", "permission denied", true, false, false},
		{"timeout", "context deadline exceeded", true, false, false},
		{"syntax", "Error (2314): invalid syntax\nCompiler run failed", true, false, false},
		{"empty", "", false, false, false},
		{"no tests", "No files changed, compilation skipped", false, false, false},
		{"compiled only", "Compiler run successful!", false, true, false},
		{"pass", "[PASS] testFuzz_Identity(uint256) (runs: 32)", false, true, true},
		{"counterexample", "[FAIL: assertion failed] invariant_balance()", true, true, false},
		{"allowed failure", "[PASS] testFirst()\n[FAIL: assertion failed] testSecond()", false, true, false},
		{"pass marker in failure", "[FAIL: expected [PASS] marker] testFailure()", false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var err error
			if c.failed {
				err = fmt.Errorf("exit 1")
			}
			compiled, passed := classifySandboxExecution(c.out, err)
			if compiled != c.compiled || passed != c.passed {
				t.Fatalf("got compiled=%v passed=%v", compiled, passed)
			}
		})
	}
}

func TestCompilerRecoveryDownloadAndIntegrity(t *testing.T) {
	binary := []byte("fixture compiler; never executed")
	digest := sha256.Sum256(binary)
	name := "solc-linux-amd64-v0.8.23+commit.f704f362"
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint("corrupt=", bad), func(t *testing.T) {
			downloads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/list.json" {
					fmt.Fprintf(w, `{"releases":{"0.8.23":%q},"builds":[{"path":%q,"version":"0.8.23","sha256":"0x%s"}]}`, name, name, hex.EncodeToString(digest[:]))
					return
				}
				downloads++
				if bad {
					w.Write([]byte("tampered"))
				} else {
					w.Write(binary)
				}
			}))
			defer server.Close()
			cache := t.TempDir()
			p, err := fetchVerifiedCompiler(context.Background(), server.Client(), server.URL+"/", cache, "0.8.23")
			if bad {
				if err == nil {
					t.Fatal("accepted corrupted compiler")
				}
				if _, err := os.Stat(filepath.Join(cache, name)); !os.IsNotExist(err) {
					t.Fatal("published corrupted compiler")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(p) != name {
				t.Fatal(p)
			}
			if _, err := fetchVerifiedCompiler(context.Background(), server.Client(), server.URL+"/", cache, "0.8.23"); err != nil {
				t.Fatal(err)
			}
			if downloads != 1 {
				t.Fatalf("downloaded %d times", downloads)
			}
		})
	}
}

func TestCompilerRecoveryRejectsUntrustedMetadata(t *testing.T) {
	for _, metadata := range []string{
		`{"releases":{"0.8.23":"../../executable"}}`,
		`{"releases":{"0.8.23":"https://evil.invalid/solc"}}`,
		`{"releases":{"0.8.23":"solc-linux-amd64-v0.8.23+commit.f704f362"},"builds":[]}`,
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, metadata) }))
		if _, err := fetchVerifiedCompiler(context.Background(), s.Client(), s.URL+"/", t.TempDir(), "0.8.23"); err == nil {
			t.Fatal("accepted invalid metadata")
		}
		s.Close()
	}
}

// Explicit opt-in: downloads an official compiler, uses only a synthetic local fixture.
func TestCompilerRecoveryLocalFixture(t *testing.T) {
	if os.Getenv("CHAINARTEX_TEST_COMPILER_DOWNLOAD") != "1" {
		t.Skip("network smoke is opt-in")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "foundry.toml"), []byte("[profile.default]\nsolc_version=\"0.8.23\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result := RunAdversarialSandbox(context.Background(), SandboxExecOptions{
		RepoDir:  repo,
		TestName: "CompilerProbe", Mode: "fuzz_stateful", FuzzRuns: 32,
		SolidityCode: "// SPDX-License-Identifier: MIT\npragma solidity =0.8.23;\ncontract CompilerProbe { function testFuzz_Identity(uint256 x) public pure { assert(x == x); } }",
	})
	if !result.Compiled || !result.Passed {
		t.Fatalf("%+v", result)
	}
	if !strings.Contains(result.Output, "Recuperação automática: solc 0.8.23") {
		t.Fatalf("recovery was not exercised: %s", result.Output)
	}
	t.Log(result.Output)
}
