package evm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

var missingOfflineCompiler = regexp.MustCompile(`(?m)^Error: can't install missing solc (0\.[0-9]+\.[0-9]+) in offline mode\s*$`)
var compilerBuildName = regexp.MustCompile(`^solc-linux-amd64-v0\.[0-9]+\.[0-9]+\+commit\.[a-f0-9]+$`)
var compilerRecoveryLock sync.Mutex
var compilerProvisionLock sync.Mutex
var compilerFailures = map[string]time.Time{}

// Only a fixed official origin is used; model output cannot choose a download URL.
const compilerOrigin = "https://binaries.soliditylang.org/linux-amd64/"

type compilerIndex struct {
	Releases map[string]string `json:"releases"`
	Builds   []struct {
		Path    string `json:"path"`
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
	} `json:"builds"`
}

func provisionCompiler(ctx context.Context, version string) (string, error) {
	compilerProvisionLock.Lock()
	defer compilerProvisionLock.Unlock()
	if os.Getenv("CHAINARTEX_COMPILER_AUTO_INSTALL") == "false" {
		return "", fmt.Errorf("automatic compiler installation disabled by operator")
	}
	if until := compilerFailures[version]; time.Now().Before(until) {
		return "", fmt.Errorf("compiler recovery deferred after failure; retry after %s", until.UTC().Format(time.RFC3339))
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return "", fmt.Errorf("automatic compiler recovery supports linux/amd64 only")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return fmt.Errorf("compiler redirects are not allowed")
	}}
	path, err := fetchVerifiedCompiler(ctx, client, compilerOrigin, filepath.Join(cache, "chainartex", "solc"), version)
	if err != nil {
		compilerFailures[version] = time.Now().Add(5 * time.Minute)
	} else {
		delete(compilerFailures, version)
	}
	return path, err
}

func fetchVerifiedCompiler(ctx context.Context, client *http.Client, origin, cache, version string) (string, error) {
	compilerRecoveryLock.Lock()
	defer compilerRecoveryLock.Unlock()
	if !regexp.MustCompile(`^0\.[0-9]+\.[0-9]+$`).MatchString(version) {
		return "", fmt.Errorf("invalid compiler version")
	}
	get := func(url string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("compiler download HTTP %d", res.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("compiler response exceeds size limit")
		}
		return b, nil
	}
	raw, err := get(origin+"list.json", 4<<20)
	if err != nil {
		return "", err
	}
	var index compilerIndex
	if err = json.Unmarshal(raw, &index); err != nil {
		return "", err
	}
	name := index.Releases[version]
	if !compilerBuildName.MatchString(name) {
		return "", fmt.Errorf("released compiler %s not found", version)
	}
	digest := ""
	for _, b := range index.Builds {
		if b.Path == name && b.Version == version {
			digest = strings.TrimPrefix(b.SHA256, "0x")
			break
		}
	}
	expected, err := hex.DecodeString(digest)
	if err != nil || len(expected) != sha256.Size {
		return "", fmt.Errorf("missing valid compiler SHA256")
	}
	valid := func(b []byte) bool { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) == strings.ToLower(digest) }
	if err = os.MkdirAll(cache, 0700); err != nil {
		return "", err
	}
	target := filepath.Join(cache, name)
	if info, e := os.Lstat(target); e == nil && info.Mode().IsRegular() {
		if b, e := os.ReadFile(target); e == nil && valid(b) {
			return target, os.Chmod(target, 0700)
		}
	}
	binary, err := get(origin+name, 32<<20)
	if err != nil {
		return "", err
	}
	if !valid(binary) {
		return "", fmt.Errorf("compiler SHA256 mismatch")
	}
	f, err := os.CreateTemp(cache, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(binary); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Chmod(0700); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), target); err != nil {
		return "", err
	}
	return target, nil
}

// Positive execution markers are required. An arbitrary infrastructure error is
// never evidence of compilation, a passing test, or a counterexample.
func classifySandboxExecution(output string, runErr error) (compiled, passed bool) {
	if missingOfflineCompiler.MatchString(output) || strings.Contains(output, "Compiler run failed") || strings.Contains(output, "Error (") {
		return false, false
	}
	executed := regexp.MustCompile(`(?m)^\[(PASS|FAIL[^]]*)\] `).MatchString(output)
	compiled = executed || strings.Contains(output, "Compiler run successful")
	// Foundry can be configured to exit successfully despite failing tests.
	// A passing neighbour must never mask a reported failure.
	hasFailure := regexp.MustCompile(`(?m)^\[FAIL[^]]*\] `).MatchString(output)
	passed = runErr == nil && executed && !hasFailure && regexp.MustCompile(`(?m)^\[PASS\] `).MatchString(output)
	return
}
