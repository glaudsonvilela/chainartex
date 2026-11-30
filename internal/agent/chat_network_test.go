package agent

import (
	"strings"
	"testing"
)

func TestChatNetworkDetection(t *testing.T) {
	address := "0x" + strings.Repeat("1", 40)
	for _, tc := range []struct {
		message, selection, want string
		invalid                  bool
	}{
		{"analise na Base " + address, "auto", "base", false},
		{"https://arbiscan.io/address/" + address, "auto", "arbitrum", false},
		{"https://optimistic.etherscan.io/address/" + address, "", "optimism", false},
		{"use BNB Chain " + address, "", "bsc", false},
		{"na Polygon " + address, "polygon", "polygon", false},
		{"na Ethereum " + address, "base", "", true},
		{"Arbitrum e Ethereum " + address, "auto", "", true},
		{address, "auto", "", true},
		{address, "base", "base", false},
		{"https://etherscan.io.evil.invalid/address/" + address, "auto", "", true},
		{"https://etherscan.io@evil.invalid/address/" + address, "auto", "", true},
		{"https://sepolia.etherscan.io/address/" + address, "auto", "", true},
		{"analise /projects/base/Fixture.sol", "", "", false},
		{"com base no código local", "", "", false},
		{"base de código local", "", "", false},
		{"Base Sepolia " + address, "auto", "", true},
		{"https://basescan.org/address/" + address + " Ethereum", "auto", "", true},
	} {
		t.Run(tc.message, func(t *testing.T) {
			got, err := ResolveChatNetwork(tc.message, tc.selection, "")
			if (err != nil) != tc.invalid || (!tc.invalid && got != tc.want) {
				t.Fatalf("got %q %v; want %+v", got, err, tc)
			}
		})
	}
}
