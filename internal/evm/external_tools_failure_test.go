package evm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlitherExplicitFailureIsNotSuccess(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "slither")
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do\nif [ \"$1\" = \"--json\" ]; then shift; printf '%s' '{\"success\":false,\"error\":\"Compiler unavailable\",\"results\":{}}' > \"$1\"; exit 1; fi\nshift\ndone\nexit 2\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	findings, report := RunSlither(context.Background(), dir, bin, "")
	if !report.Executed || report.Success || len(findings) != 0 || !strings.Contains(report.Summary, "Compiler unavailable") {
		t.Fatalf("%+v", report)
	}
}
