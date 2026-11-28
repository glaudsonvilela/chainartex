package evm

import "testing"

func TestMinimalProxyImplementation(t *testing.T) {
	addr := "5dbd43785954d43c1643a0caf2ecef9e0056ff13"
	code := "0x363d3d373d3d3d363d73" + addr + "5af43d82803e903d91602b57fd5bf3"
	if got := MinimalProxyImplementation(code); got != "0x"+addr {
		t.Fatalf("got %q", got)
	}
	for _, invalid := range []string{code + "00", code[:len(code)-2], "0x73" + addr, "0x363d3d373d3d3d363d73gggg43785954d43c1643a0caf2ecef9e0056ff135af43d82803e903d91602b57fd5bf3"} {
		if got := MinimalProxyImplementation(invalid); got != "" {
			t.Fatalf("accepted unrelated runtime %s", invalid)
		}
	}
}
