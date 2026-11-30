package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalVerificationScope(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "Fixture.sol")
	if err := os.WriteFile(source, []byte("pragma solidity ^0.8.20; contract Fixture {}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path       string
		authorized bool
	}{
		{source, false}, {"0x1111111111111111111111111111111111111111", true},
		{"https://example.invalid/contract.sol", true}, {"Fixture.sol", true}, {filepath.Join(dir, "missing.sol"), true},
	} {
		if _, err := localVerificationRequest(tc.path, tc.authorized); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	req, err := localVerificationRequest(source, true)
	if err != nil {
		t.Fatal(err)
	}
	if req.TargetPath != source || req.Chain != "" || req.RPCURL != "" || req.HuntMode == nil || *req.HuntMode || req.MaxTurns != 14 || req.MaxTokenBudget != 120000 {
		t.Fatalf("scope leaked: %+v", req)
	}
}
