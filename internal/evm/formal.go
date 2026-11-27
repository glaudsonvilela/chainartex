package evm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type FormalVerificationReport struct {
	Tool       string `json:"tool"`
	Available  bool   `json:"available"`
	Executed   bool   `json:"executed"`
	Success    bool   `json:"success"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	DurationMs int64  `json:"duration_ms"`
	Output     string `json:"output"`
}

// RunHalmos runs Halmos symbolic execution on Foundry symbolic tests (`check_*`) if installed.
func RunHalmos(ctx context.Context, targetPath, halmosBin, foundryBinDir string) FormalVerificationReport {
	rep := FormalVerificationReport{Tool: "halmos"}
	if halmosBin == "" {
		rep.Output = "halmos not detected (pip install halmos to enable symbolic verification)"
		return rep
	}
	if _, err := os.Stat(halmosBin); err != nil {
		if _, err2 := exec.LookPath(halmosBin); err2 != nil {
			rep.Output = "halmos binary not accessible"
			return rep
		}
	}
	rep.Available = true
	if _, err := os.Stat(filepath.Join(targetPath, "foundry.toml")); err != nil {
		rep.Output = "no foundry.toml in target directory"
		return rep
	}

	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, halmosBin, "--root", targetPath, "--solver-timeout-assertion", "10000")
	if foundryBinDir != "" {
		cmd.Env = append(os.Environ(), "PATH="+foundryBinDir+":"+os.Getenv("PATH"))
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	err := cmd.Run()
	rep.DurationMs = time.Since(start).Milliseconds()
	rep.Executed = true
	rep.Success = err == nil
	rep.Output = truncate(out.String(), 4000)

	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "[PASS]") {
			rep.Passed++
		}
		if strings.Contains(line, "[FAIL]") {
			rep.Failed++
		}
	}
	return rep
}

// CheckAnvilForkAvailable confirms anvil binary is present for isolated historical fork replay.
func CheckAnvilForkAvailable(foundryBinDir string) bool {
	anvilBin := "anvil"
	if foundryBinDir != "" {
		cand := filepath.Join(foundryBinDir, "anvil")
		if _, err := os.Stat(cand); err == nil {
			return true
		}
	}
	_, err := exec.LookPath(anvilBin)
	return err == nil
}

func FormatBytecodeSummary(b BytecodeReport) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Tamanho do bytecode: **%d bytes** | Seletores 4-byte: **%d**", b.CodeSizeBytes, len(b.Selectors)))
	if len(b.DangerousOpcodes) > 0 {
		sb.WriteString(fmt.Sprintf(" | Opcodes sensíveis: `%s`", strings.Join(b.DangerousOpcodes, ", ")))
	}
	if len(b.ResolvedFuncs) > 0 {
		sb.WriteString("\n\n**Assinaturas resolvidas (OpenChain 4byte):**\n")
		limit := len(b.ResolvedFuncs)
		if limit > 12 {
			limit = 12
		}
		for _, fn := range b.ResolvedFuncs[:limit] {
			sb.WriteString("- `" + fn + "`\n")
		}
	}
	return sb.String()
}
