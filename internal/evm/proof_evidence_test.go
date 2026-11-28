package evm

import "testing"

func TestProofLexicalEvidence(t *testing.T) {
	for _, code := range []string{`/* Vault(1); assert(x); */`, `string s = "Vault(1); assert(x)";`, `// Vault(1)\n`, `contract VaultTest { function testVault() public { assert(1 == 1); } }`} {
		if HasTargetInvocation(code, "Vault", "") {
			t.Fatalf("accepted non-executable mention: %s", code)
		}
	}
	for _, code := range []string{`assert(1 == 1);`, `assertEq(42,42);`, `assert(true);`, `assert(`} {
		if HasMeaningfulAssertion(code) {
			t.Fatalf("accepted vacuous assertion: %s", code)
		}
	}
	if !HasTargetInvocation(`Vault v = Vault(addr); v.withdraw(1);`, "Vault", "withdraw") || !HasMeaningfulAssertion(`assertEq(v.balance(), beforeBalance);`) {
		t.Fatal("rejected executable check")
	}
}
