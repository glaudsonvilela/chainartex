package evm

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// InspectContractsWithForge enriches static regex contract analysis with compiler-grade
// ABI method identifiers and storage slot layouts via `forge inspect` when Foundry is available.
func InspectContractsWithForge(
	ctx context.Context,
	repoDir string,
	foundryBinDir string,
	contracts []ContractInfo,
) map[string]map[string]any {
	out := make(map[string]map[string]any)
	if strings.TrimSpace(repoDir) == "" || len(contracts) == 0 {
		return out
	}

	forgeBin := "forge"
	if foundryBinDir != "" {
		cand := filepath.Join(foundryBinDir, "forge")
		if _, err := os.Stat(cand); err == nil {
			forgeBin = cand
		}
	}
	if _, err := exec.LookPath(forgeBin); err != nil {
		return out
	}

	limit := len(contracts)
	if limit > 8 {
		limit = 8
	}

	env := buildSanitizedSandboxEnv("unit", sandboxTempRoot())
	for i := 0; i < limit; i++ {
		c := contracts[i]
		if strings.Contains(c.Kind, "interface") || strings.Contains(c.Kind, "library") || strings.TrimSpace(c.Name) == "" {
			continue
		}
		meta := map[string]any{}

		// 1. Method identifiers (compiler-verified 4-byte selectors)
		if raw, err := runForgeInspect(ctx, forgeBin, repoDir, env, c.Name, "methodIdentifiers"); err == nil {
			var selectors map[string]string
			if json.Unmarshal(raw, &selectors) == nil && len(selectors) > 0 {
				meta["compiler_selectors"] = selectors
				meta["compiler_method_count"] = len(selectors)
			}
		}

		// 2. Storage layout (compiler-verified storage slots and types)
		if raw, err := runForgeInspect(ctx, forgeBin, repoDir, env, c.Name, "storageLayout"); err == nil {
			var layout struct {
				Storage []struct {
					Label string `json:"label"`
					Slot  string `json:"slot"`
					Type  string `json:"type"`
				} `json:"storage"`
			}
			if json.Unmarshal(raw, &layout) == nil && len(layout.Storage) > 0 {
				var slots []string
				for _, s := range layout.Storage {
					slots = append(slots, s.Label+"@slot"+s.Slot)
				}
				meta["compiler_storage_slots"] = slots
			}
		}

		if len(meta) > 0 {
			out[c.Name] = meta
		}
	}
	return out
}

func runForgeInspect(ctx context.Context, forgeBin, repoDir string, env []string, contractName, field string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, forgeBin, "inspect", contractName, field, "--json")
	cmd.Dir = repoDir
	cmd.Env = env
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
