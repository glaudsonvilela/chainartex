package discoverybench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Execution struct {
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	CodeHash   string `json:"code_sha256"`
	SourceHash string `json:"source_sha256"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output"`
}
type Sandbox struct{ Forge, Solc string }

var forbiddenTest = regexp.MustCompile(`(?i)\b(assembly|vm|ffi|etch|mockCall|delegatecall|staticcall|selfdestruct|createSelectFork)\b|\.\s*(call|code|codehash)\b|hevm|7109709ecfa91a80626ff3989d68f67f5b1dd12d`)
var imports = regexp.MustCompile(`(?m)\bimport\s+[^;]+;`)

func ValidateTest(code string) error {
	if len(code) == 0 || len(code) > 32000 {
		return fmt.Errorf("test size outside bounds")
	}
	if forbiddenTest.MatchString(code) {
		return fmt.Errorf("test uses unsupported introspection, low-level call or cheatcode")
	}
	matches := imports.FindAllString(code, -1)
	if len(matches) != 1 || strings.TrimSpace(matches[0]) != `import "../src/Subject.sol";` {
		return fmt.Errorf("only the local Subject import is allowed")
	}
	return nil
}
func (s Sandbox) Run(ctx context.Context, source, code string) Execution {
	start := time.Now()
	result := Execution{Status: "Invalid", CodeHash: fmt.Sprintf("%x", sha256.Sum256([]byte(code))), SourceHash: fmt.Sprintf("%x", sha256.Sum256([]byte(source)))}
	if err := ValidateTest(code); err != nil {
		result.Reason = err.Error()
		return result
	}
	dir, err := os.MkdirTemp("", "chainartex-proof-")
	if err != nil {
		result.Status = "InfrastructureError"
		result.Reason = err.Error()
		return result
	}
	defer os.RemoveAll(dir)
	for name, contents := range map[string]string{"src/Subject.sol": source, "test/Property.t.sol": code, "foundry.toml": "[profile.default]\nsrc = \"src\"\ntest = \"test\"\nlibs = []\nevm_version = \"paris\"\noptimizer = false\nffi = false\nfs_permissions = []\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			result.Status = "InfrastructureError"
			result.Reason = err.Error()
			return result
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			result.Status = "InfrastructureError"
			result.Reason = err.Error()
			return result
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Private mount/PID/network namespaces: no home, evaluator or repository.
	args := []string{"--as=4294967296", "--cpu=25", "--nofile=256", "--", "bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--ro-bind", "/usr", "/usr", "--ro-bind", "/lib", "/lib", "--ro-bind", "/lib64", "/lib64", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--dir", "/tools", "--ro-bind", s.Forge, "/tools/forge", "--ro-bind", s.Solc, "/tools/solc", "--bind", dir, "/work", "--chdir", "/work", "/tools/forge", "test", "--offline", "--use", "/tools/solc", "--json", "--match-contract", "PropertyTest", "--match-test", "testProperty"}
	cmd := exec.CommandContext(runCtx, "prlimit", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/tmp", "RAYON_NUM_THREADS=2", "NO_COLOR=1"}
	var out, errs bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errs
	runErr := cmd.Run()
	result.DurationMS = time.Since(start).Milliseconds()
	result.Output = out.String()
	if runCtx.Err() != nil {
		result.Status = "InfrastructureError"
		result.Reason = "proof deadline exceeded"
		return result
	}
	var suites map[string]struct {
		Tests map[string]struct {
			Status string  `json:"status"`
			Reason *string `json:"reason"`
		} `json:"test_results"`
	}
	if err := json.Unmarshal(out.Bytes(), &suites); err != nil {
		result.Reason = "compilation or execution did not produce test evidence"
		compileFailure := strings.Contains(errs.String(), "Compiler run failed:")
		if runErr != nil && !compileFailure && (strings.Contains(errs.String(), "bwrap:") || strings.Contains(errs.String(), "prlimit:") || out.Len() == 0) {
			result.Status = "InfrastructureError"
		}
		result.Output += errs.String()
		return result
	}
	suite, ok := suites["test/Property.t.sol:PropertyTest"]
	test, exists := suite.Tests["testProperty()"]
	if !ok || !exists || len(suites) != 1 || len(suite.Tests) != 1 || (test.Status != "Success" && test.Status != "Failure") {
		result.Reason = "expected exactly one executed PropertyTest.testProperty"
		return result
	}
	if runErr != nil {
		if exit, ok := runErr.(*exec.ExitError); !ok || exit.ExitCode() != 1 || test.Status != "Failure" {
			result.Status = "InfrastructureError"
			result.Reason = "unexpected process exit"
			return result
		}
	}
	result.Status = test.Status
	if test.Reason != nil {
		result.Reason = *test.Reason
	}
	return result
}
