package agent

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"chainartex/internal/evm"
)

var explorerChains = map[string]string{
	"etherscan.io": "ethereum", "arbiscan.io": "arbitrum", "basescan.org": "base",
	"optimistic.etherscan.io": "optimism", "polygonscan.com": "polygon", "bscscan.com": "bsc",
}
var unsupportedChatNetwork = regexp.MustCompile(`(?i)\b(sepolia|goerli|amoy|testnet)\b`)

var networkNames = map[string]*regexp.Regexp{
	"ethereum": regexp.MustCompile(`(?i)\b(ethereum|eth mainnet)\b`),
	"arbitrum": regexp.MustCompile(`(?i)\barbitrum\b`),
	"base":     regexp.MustCompile(`(?i)(\b(rede|network|chain|na|on)\s+base\b|\bbase\s+(mainnet|network|chain)|^\s*base(?:\s+0x|:|\s*$))`),
	"optimism": regexp.MustCompile(`(?i)\b(optimism|op mainnet)\b`),
	"polygon":  regexp.MustCompile(`(?i)\b(polygon|matic mainnet)\b`),
	"bsc":      regexp.MustCompile(`(?i)\b(bsc|bnb chain|binance smart chain)\b`),
}

// ResolveChatNetwork does no RPC probing. An EVM address is not chain identity.
// Only the user's message is considered, never attached third-party instructions.
func ResolveChatNetwork(message, selected, rpc string) (string, error) {
	selected = strings.ToLower(strings.TrimSpace(selected))
	if selected == "auto" {
		selected = ""
	}
	if selected != "" {
		if _, ok := evm.ChainPresets[selected]; !ok {
			return "", fmt.Errorf("rede selecionada não suportada")
		}
	}
	if unsupportedChatNetwork.MatchString(message) {
		return "", fmt.Errorf("rede de teste não suportada pela detecção automática; não será usada como mainnet")
	}
	found := map[string]bool{}
	for _, link := range reRPCURL.FindAllString(message, -1) {
		u, err := url.Parse(strings.TrimRight(link, ").,;"))
		if err != nil {
			continue
		}
		host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
		if chain, ok := explorerChains[host]; ok {
			found[chain] = true
		} else {
			for domain := range explorerChains {
				if strings.HasSuffix(host, "."+domain) {
					return "", fmt.Errorf("explorador de rede não suportada: %s; não será usado como mainnet", host)
				}
			}
		}
	}
	text := reRPCURL.ReplaceAllString(message, " ")
	// Avoid treating a directory name such as /projects/base as network intent.
	text = reAbsPath.ReplaceAllString(text, " ")
	for chain, pattern := range networkNames {
		if pattern.MatchString(text) {
			found[chain] = true
		}
	}
	networks := make([]string, 0, len(found))
	for chain := range found {
		networks = append(networks, chain)
	}
	sort.Strings(networks)
	if len(networks) > 1 {
		return "", fmt.Errorf("a mensagem indica várias redes (%s); informe uma rede por análise", strings.Join(networks, ", "))
	}
	if len(networks) == 1 {
		detected := networks[0]
		if selected != "" && selected != detected {
			return "", fmt.Errorf("a rede selecionada (%s) conflita com a mensagem (%s); ajuste a seleção", selected, detected)
		}
		return detected, nil
	}
	if selected != "" {
		return selected, nil
	}
	if strings.TrimSpace(rpc) == "" && (reAddress.MatchString(message) || reTxHash.MatchString(message)) {
		return "", fmt.Errorf("não é possível identificar a rede apenas pelo endereço/hash; informe a rede ou cole o link do explorador")
	}
	return "", nil
}
