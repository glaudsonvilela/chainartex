package evm

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type SandboxExecOptions struct {
	RepoDir       string
	FoundryBinDir string
	TestName      string
	SolidityCode  string
	Mode          string // unit | fuzz_stateful | anvil_fork
	FuzzRuns      int
	ForkURL       string
	ForkBlock     int64
}

type SandboxExecResult struct {
	Compiled      bool   `json:"compiled"`
	Passed        bool   `json:"passed"`
	Mode          string `json:"mode"`
	IsolationMode string `json:"isolation_mode"`
	SrcDir        string `json:"src_dir"`
	DurationMs    int64  `json:"duration_ms"`
	Output        string `json:"output"`
}

// sandboxTempRoot prefers CHAINARTEX_TMPDIR or os.TempDir() so custom volume mounts are respected.
func sandboxTempRoot() string {
	if custom := strings.TrimSpace(os.Getenv("CHAINARTEX_TMPDIR")); custom != "" {
		if err := os.MkdirAll(custom, 0755); err == nil {
			return custom
		}
	}
	return os.TempDir()
}

// buildSanitizedSandboxEnv strips all host secrets/API keys and passes only minimal required variables.
func buildSanitizedSandboxEnv(mode string, tmpRoot string) []string {
	pathVal := os.Getenv("PATH")
	if pathVal == "" {
		pathVal = "/usr/local/bin:/usr/bin:/bin"
	}
	homeVal := os.Getenv("HOME")
	if homeVal == "" {
		homeVal = tmpRoot
	}
	env := []string{
		"PATH=" + pathVal,
		"HOME=" + homeVal,
		"TMPDIR=" + tmpRoot,
		"LANG=C.UTF-8",
		"NO_COLOR=1",
	}
	if mode != "anvil_fork" {
		env = append(env, "FOUNDRY_OFFLINE=true")
	}
	return env
}

// findSystemForgeStdDir locates a pre-installed forge-std library on the host/VM so on-chain fork tests
// that import "forge-std/Test.sol" or "forge-std/console.sol" always compile on the first try.
func findSystemForgeStdDir() string {
	candidates := []string{
		"/opt/chainartex/tools/lib/forge-std",
		"/opt/chainartex/workspaces/coffer-protocol/lib/forge-std",
		"/opt/chainartex/workspaces/metric-immunefi-bounty/pool-contracts/lib/forge-std",
		"/mnt/sherlock-ssd/chainartex/tools/lib/forge-std",
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "src", "Test.sol")); err == nil {
			return c
		}
	}
	return ""
}

// RunAdversarialSandbox stages an isolated temp copy of ANY Solidity repo (Foundry, Hardhat/contracts, or On-Chain workspace),
// auto-generates foundry.toml + remappings.txt (including global forge-std fallback and EIP-55 checksummed addresses),
// and runs unit, stateful fuzz, or local fork tests inside an OS-isolated boundary.
func RunAdversarialSandbox(ctx context.Context, opts SandboxExecOptions) SandboxExecResult {
	res := SandboxExecResult{Mode: opts.Mode}
	// Validate at the filesystem boundary, even when callers sanitize names.
	if !validSandboxTestName(opts.TestName) {
		res.Output = "invalid test name: use 1-128 ASCII letters, digits or underscores"
		return res
	}
	if res.Mode == "" {
		res.Mode = "unit"
	}

	forgeBin := "forge"
	if opts.FoundryBinDir != "" {
		cand := filepath.Join(opts.FoundryBinDir, "forge")
		if _, err := os.Stat(cand); err == nil {
			forgeBin = cand
		}
	}
	if _, err := exec.LookPath(forgeBin); err != nil {
		res.Output = "forge binary not found"
		return res
	}

	tmpRoot := sandboxTempRoot()
	sandboxDir, err := os.MkdirTemp(tmpRoot, "chainartex-sbx-*")
	if err != nil {
		res.Output = "failed to create temp sandbox: " + err.Error()
		return res
	}
	defer os.RemoveAll(sandboxDir)

	if opts.RepoDir != "" {
		if err := stageRepoPreserveDependencies(opts.RepoDir, sandboxDir); err != nil {
			res.Output = "failed to stage repository: " + err.Error()
			return res
		}
	}

	// Ensure lib/forge-std is always available in sandboxDir even for fresh on-chain workspaces!
	forgeStdTarget := filepath.Join(sandboxDir, "lib", "forge-std")
	if _, err := os.Stat(filepath.Join(forgeStdTarget, "src", "Test.sol")); err != nil {
		if sysForgeStd := findSystemForgeStdDir(); sysForgeStd != "" {
			_ = os.MkdirAll(filepath.Join(sandboxDir, "lib"), 0755)
			_ = os.Remove(forgeStdTarget)
			_ = os.Symlink(sysForgeStd, forgeStdTarget)
		}
	}

	// Auto-detect source root: Hardhat (`contracts/`) vs Foundry (`src/`)
	srcDir := "src"
	if _, err := os.Stat(filepath.Join(sandboxDir, "contracts")); err == nil {
		if _, err2 := os.Stat(filepath.Join(sandboxDir, "src")); err2 != nil {
			srcDir = "contracts"
		}
	} else {
		_ = os.MkdirAll(filepath.Join(sandboxDir, "src"), 0755)
	}
	res.SrcDir = srcDir

	// Preserve existing repo remappings.txt and append missing auto-detected remappings
	remapPath := filepath.Join(sandboxDir, "remappings.txt")
	var mergedRemaps []string
	seenPrefix := map[string]bool{}
	if existingBytes, err := os.ReadFile(remapPath); err == nil {
		for _, line := range strings.Split(string(existingBytes), "\n") {
			t := strings.TrimSpace(line)
			if t == "" {
				continue
			}
			mergedRemaps = append(mergedRemaps, t)
			if eq := strings.Index(t, "="); eq > 0 {
				seenPrefix[t[:eq+1]] = true
			}
		}
	}
	for _, r := range detectAutoRemappings(sandboxDir, srcDir) {
		if eq := strings.Index(r, "="); eq > 0 && seenPrefix[r[:eq+1]] {
			continue
		}
		mergedRemaps = append(mergedRemaps, r)
	}
	if len(mergedRemaps) > 0 {
		_ = os.WriteFile(remapPath, []byte(strings.Join(mergedRemaps, "\n")+"\n"), 0644)
	}

	// Always ensure foundry.toml supports multi-version Solidity auto-detection and the detected srcDir
	if _, err := os.Stat(filepath.Join(sandboxDir, "foundry.toml")); err != nil {
		toml := fmt.Sprintf(`[profile.default]
src = "%s"
out = "out"
libs = ["lib", "node_modules"]
test = "test_chainartex"
auto_detect_solc = true
optimizer = true
optimizer_runs = 200
via_ir = false

[fuzz]
runs = 256

[invariant]
runs = 64
depth = 15
`, srcDir)
		_ = os.WriteFile(filepath.Join(sandboxDir, "foundry.toml"), []byte(toml), 0644)
	}

	testBaseDir := "test_chainartex"
	if opts.RepoDir != "" {
		if _, err := os.Stat(filepath.Join(opts.RepoDir, "foundry.toml")); err == nil {
			testBaseDir = filepath.Join("test", "chainartex")
		}
	}

	relTest := filepath.Join(testBaseDir, opts.TestName+".t.sol")
	absTest := filepath.Join(sandboxDir, relTest)
	_ = os.MkdirAll(filepath.Dir(absTest), 0755)
	normalizedCode := normalizeSolidityAddresses(opts.SolidityCode)
	if err := os.WriteFile(absTest, []byte(normalizedCode), 0644); err != nil {
		res.Output = err.Error()
		return res
	}

	forgeArgs := []string{"test", "--match-path", relTest, "-vvvv"}
	switch res.Mode {
	case "fuzz_stateful":
		runs := opts.FuzzRuns
		if runs <= 0 || runs > 2000 {
			runs = 512
		}
		forgeArgs = append(forgeArgs, "--fuzz-runs", fmt.Sprintf("%d", runs))
	case "anvil_fork":
		if strings.TrimSpace(opts.ForkURL) == "" {
			res.Output = "anvil_fork mode requires fork_url"
			return res
		}
		forgeArgs = append(forgeArgs, "--fork-url", opts.ForkURL)
		if opts.ForkBlock > 0 {
			forgeArgs = append(forgeArgs, "--fork-block-number", fmt.Sprintf("%d", opts.ForkBlock))
		}
	}

	// Only compile the specific test + its imports
	forgeArgs = append(forgeArgs, "--no-match-contract", "__NeverMatch__")

	env := buildSanitizedSandboxEnv(res.Mode, tmpRoot)
	bin, fullArgs, isoMode := wrapWithOSIsolation(forgeBin, forgeArgs, res.Mode)
	res.IsolationMode = isoMode

	runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	start := time.Now()
	outStr, err := executeIsolatedCommand(runCtx, sandboxDir, env, bin, fullArgs)
	if err != nil && strings.HasPrefix(isoMode, "unshare") && (strings.Contains(outStr, "unshare:") || strings.Contains(outStr, "Operation not permitted")) {
		res.IsolationMode = "sanitized-env+pgid"
		outStr, err = executeIsolatedCommand(runCtx, sandboxDir, env, forgeBin, forgeArgs)
	}
	// Repair only an exact missing-compiler diagnostic, once per invocation.
	// Download occurs outside the test process; the retry remains offline and isolated.
	if missing := missingOfflineCompiler.FindStringSubmatch(outStr); err != nil && missing != nil && res.Mode != "anvil_fork" {
		compiler, repairErr := provisionCompiler(runCtx, missing[1])
		if repairErr != nil {
			outStr += "\nPreparação bloqueada: recuperação automática do compilador falhou: " + repairErr.Error()
		} else {
			retryArgs := append(append([]string{}, forgeArgs...), "--use", compiler)
			retryBin, retryFullArgs, retryIsolation := wrapWithOSIsolation(forgeBin, retryArgs, res.Mode)
			res.IsolationMode = retryIsolation
			outStr, err = executeIsolatedCommand(runCtx, sandboxDir, env, retryBin, retryFullArgs)
			if err != nil && strings.HasPrefix(retryIsolation, "unshare") && (strings.Contains(outStr, "unshare:") || strings.Contains(outStr, "Operation not permitted")) {
				res.IsolationMode = "sanitized-env+pgid"
				outStr, err = executeIsolatedCommand(runCtx, sandboxDir, env, forgeBin, retryArgs)
			}
			outStr += "\nRecuperação automática: solc " + missing[1] + " obtido da distribuição oficial e SHA256 conferido; uma repetição offline."
		}
	}
	res.DurationMs = time.Since(start).Milliseconds()
	res.Compiled, res.Passed = classifySandboxExecution(outStr, err)
	res.Output = truncate(outStr, 6000)
	return res
}

func wrapWithOSIsolation(forgeBin string, forgeArgs []string, mode string) (string, []string, string) {
	unsharePath, errUnshare := exec.LookPath("unshare")
	prlimitPath, errPrlimit := exec.LookPath("prlimit")

	if mode != "anvil_fork" && errUnshare == nil && errPrlimit == nil {
		args := []string{
			"--user", "--net",
			prlimitPath, "--cpu=90", "--nofile=512", "--",
			forgeBin,
		}
		args = append(args, forgeArgs...)
		return unsharePath, args, "unshare-user-net+prlimit+sanitized-env"
	}
	if errPrlimit == nil {
		args := []string{"--cpu=90", "--nofile=512", "--", forgeBin}
		args = append(args, forgeArgs...)
		return prlimitPath, args, "prlimit+sanitized-env"
	}
	return forgeBin, forgeArgs, "sanitized-env+pgid"
}

func executeIsolatedCommand(ctx context.Context, dir string, env []string, bin string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func detectAutoRemappings(sandboxDir, srcDir string) []string {
	var remaps []string
	addIfExists := func(prefix, relTarget string) {
		if _, err := os.Stat(filepath.Join(sandboxDir, relTarget)); err == nil {
			remaps = append(remaps, fmt.Sprintf("%s=%s/", prefix, strings.TrimRight(relTarget, "/")))
		}
	}

	addIfExists("@openzeppelin/contracts/", "node_modules/@openzeppelin/contracts")
	addIfExists("@openzeppelin/contracts-upgradeable/", "node_modules/@openzeppelin/contracts-upgradeable")
	addIfExists("@openzeppelin/", "contracts/dependencies/openzeppelin")
	addIfExists("@uniswap/", "node_modules/@uniswap")
	addIfExists("@aave/", "node_modules/@aave")
	addIfExists("@chainlink/", "node_modules/@chainlink")
	addIfExists("forge-std/", "lib/forge-std/src")
	addIfExists("contracts/", "contracts")
	addIfExists("src/", "src")
	_ = srcDir
	return remaps
}

// validSandboxTestName accepts a filename component, never a path.
func validSandboxTestName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// stageRepoPreserveDependencies confines copied source reads to the repository.
// Vendored dependency directory links retain their existing behavior.
func stageRepoPreserveDependencies(src, dst string) error {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	skip := map[string]bool{".git": true, "out": true, "cache": true, "artifacts": true, "releases": true, "deployments": true}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		if d.IsDir() {
			if skip[d.Name()] {
				return filepath.SkipDir
			}
			// Symlink node_modules and top-level lib/ instead of copying thousands of dependency files
			if d.Name() == "node_modules" || rel == "lib" {
				_ = os.Symlink(path, filepath.Join(dst, rel))
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0755)
		}
		// Copy .sol, foundry.toml, remappings.txt
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".sol" && d.Name() != "foundry.toml" && d.Name() != "remappings.txt" {
			return nil
		}
		b, err := root.ReadFile(rel)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0644)
	})
}

// normalizeSolidityAddresses converts any 40-hex-char Ethereum address literal (0x...) in generated Solidity test code
// into its exact EIP-55 mixed-case checksum address using Keccak-256, so Solc 0.8+ NEVER fails with
// "Error (9429): This looks like an address but has an invalid checksum".
func normalizeSolidityAddresses(code string) string {
	var out strings.Builder
	out.Grow(len(code))
	i := 0
	for i < len(code) {
		if i+42 <= len(code) && code[i] == '0' && (code[i+1] == 'x' || code[i+1] == 'X') {
			prevOK := i == 0 || !isHexOrIdentChar(code[i-1])
			nextOK := i+42 == len(code) || !isHexOrIdentChar(code[i+42])
			if prevOK && nextOK && isAllHex40(code[i+2:i+42]) {
				out.WriteString(ToEIP55Checksum(code[i+2 : i+42]))
				i += 42
				continue
			}
		}
		out.WriteByte(code[i])
		i++
	}
	return out.String()
}

// ToEIP55Checksum returns "0x" + the EIP-55 checksummed 40-char hex address.
func ToEIP55Checksum(hex40 string) string {
	low := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(hex40, "0x"), "0X"))
	if len(low) != 40 {
		return "0x" + low
	}
	hashHex := hex.EncodeToString(keccak256([]byte(low)))
	var b strings.Builder
	b.Grow(42)
	b.WriteString("0x")
	for i := 0; i < 40; i++ {
		ch := low[i]
		if ch >= 'a' && ch <= 'f' && hashHex[i] >= '8' {
			b.WriteByte(ch - 'a' + 'A')
		} else {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// Compact pure-Go Keccak-256 (original Keccak padding 0x01 used by Ethereum EIP-55 and function selectors).
var keccakRoundConstants = [24]uint64{
	0x0000000000000001, 0x0000000000008082, 0x800000000000808a, 0x8000000080008000,
	0x000000000000808b, 0x0000000080000001, 0x8000000080008081, 0x8000000000008009,
	0x000000000000008a, 0x0000000000000088, 0x0000000080008009, 0x000000008000000a,
	0x000000008000808b, 0x800000000000008b, 0x8000000000008089, 0x8000000000008003,
	0x8000000000008002, 0x8000000000000080, 0x000000000000800a, 0x800000008000000a,
	0x8000000080008081, 0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
}

var keccakRotOffsets = [24]int{
	1, 3, 6, 10, 15, 21, 28, 36, 45, 55, 2, 14, 27, 41, 56, 8, 25, 43, 62, 18, 39, 61, 20, 44,
}

var keccakPiln = [24]int{
	10, 7, 11, 17, 18, 3, 5, 16, 8, 21, 24, 4, 15, 23, 19, 13, 12, 2, 20, 14, 22, 9, 6, 1,
}

func keccak256(data []byte) []byte {
	const rate = 136 // 1088 bits for Keccak-256
	var st [25]uint64

	for len(data) >= rate {
		for i := 0; i < rate/8; i++ {
			b := data[i*8 : (i+1)*8]
			st[i] ^= uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
				uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
		}
		keccakF1600(&st)
		data = data[rate:]
	}

	var block [rate]byte
	copy(block[:], data)
	block[len(data)] = 0x01
	block[rate-1] |= 0x80
	for i := 0; i < rate/8; i++ {
		b := block[i*8 : (i+1)*8]
		st[i] ^= uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
			uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
	}
	keccakF1600(&st)

	out := make([]byte, 32)
	for i := 0; i < 4; i++ {
		v := st[i]
		out[i*8+0] = byte(v)
		out[i*8+1] = byte(v >> 8)
		out[i*8+2] = byte(v >> 16)
		out[i*8+3] = byte(v >> 24)
		out[i*8+4] = byte(v >> 32)
		out[i*8+5] = byte(v >> 40)
		out[i*8+6] = byte(v >> 48)
		out[i*8+7] = byte(v >> 56)
	}
	return out
}

func keccakF1600(a *[25]uint64) {
	var bc [5]uint64
	for round := 0; round < 24; round++ {
		// Theta
		for i := 0; i < 5; i++ {
			bc[i] = a[i] ^ a[i+5] ^ a[i+10] ^ a[i+15] ^ a[i+20]
		}
		for i := 0; i < 5; i++ {
			t := bc[(i+4)%5] ^ bits.RotateLeft64(bc[(i+1)%5], 1)
			for j := 0; j < 25; j += 5 {
				a[j+i] ^= t
			}
		}
		// Rho & Pi
		t := a[1]
		for i := 0; i < 24; i++ {
			j := keccakPiln[i]
			bc[0] = a[j]
			a[j] = bits.RotateLeft64(t, keccakRotOffsets[i])
			t = bc[0]
		}
		// Chi
		for j := 0; j < 25; j += 5 {
			for i := 0; i < 5; i++ {
				bc[i] = a[j+i]
			}
			for i := 0; i < 5; i++ {
				a[j+i] ^= (^bc[(i+1)%5]) & bc[(i+2)%5]
			}
		}
		// Iota
		a[0] ^= keccakRoundConstants[round]
	}
}

func isAllHex40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < 40; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isHexOrIdentChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}
