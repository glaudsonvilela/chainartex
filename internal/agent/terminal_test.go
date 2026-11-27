package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chainartex/internal/config"
)

func TestTerminalExecutionAndOutput(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(config.Config{}, nil)
	if out := e.toolRunTerminal(context.Background(), dir, "touch forbidden", "", 1); !strings.Contains(out, "indisponível") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(dir, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("disabled terminal ran")
	}
	e.cfg.AllowTerminal = true
	t.Setenv("NVIDIA_API_KEY", "fixture-private-key")
	out := e.toolRunTerminal(context.Background(), dir, "printf 'fixture terminal'; test -z \"${NVIDIA_API_KEY:-}\" || exit 99; exit 7", "", 3)
	var result struct {
		ExitCode int    `json:"exit_code"`
		Output   string `json:"output"`
		Log      string `json:"log_file"`
		UID      int    `json:"uid"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(out)
	}
	if result.ExitCode != 7 || result.Output != "fixture terminal" || result.UID != os.Geteuid() {
		t.Fatal(out)
	}
	if b, err := os.ReadFile(filepath.Join(dir, result.Log)); err != nil || string(b) != result.Output {
		t.Fatal("log not preserved", err)
	}
}

func TestTerminalTimeoutKillsChildren(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(config.Config{AllowTerminal: true}, nil)
	out := e.toolRunTerminal(context.Background(), dir, "sleep 30 & wait", "", 1)
	if !strings.Contains(out, `"timed_out":true`) {
		t.Fatal(out)
	}
}
