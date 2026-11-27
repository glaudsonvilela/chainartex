package evm

import (
	"fmt"
	"strings"

	"chainartex/internal/graph"
)

type CallbackSurface struct {
	Contract       string
	FilePath       string
	Function       string
	Line           int
	Kind           string // flashloan_callback | token_hook | fallback_receive | delegatecall_site | readonly_price_view | external_interaction
	Details        string
	HasReentrancyG bool
}

var (
	callbackNames = []string{
		"executeOperation", "uniswapV3SwapCallback", "uniswapV2Call", "receiveFlashLoan",
		"onFlashLoan", "pancakeCall", "callFunction", "onERC721Received", "onERC1155Received",
		"tokensReceived", "receive", "fallback",
	}
	priceViewHints = []string{
		"pricePerShare", "totalValue", "totalAssets", "getVirtualPrice",
		"convertToAssets", "convertToShares", "getPrice", "exchangeRate", "calculateMintage",
	}
)

// ExtractCallAndCallbackGraph maps cross-contract callbacks, delegatecall/flashLoan entrypoints,
// and read-only reentrancy pricing views across the protocol.
func ExtractCallAndCallbackGraph(auditID string, contracts []ContractInfo) ([]CallbackSurface, []graph.AssetEdge) {
	var surfaces []CallbackSurface
	var edges []graph.AssetEdge

	contractNames := map[string]bool{}
	for _, c := range contracts {
		contractNames[c.Name] = true
	}

	for _, c := range contracts {
		if strings.Contains(c.Kind, "interface") || strings.Contains(c.Kind, "library") {
			continue
		}
		cID := fmt.Sprintf("%s:contract:%s", auditID, c.Name)

		for _, fn := range c.Functions {
			hasGuard := hasModifier(fn.Modifiers, "nonReentrant")
			lowerName := strings.ToLower(fn.Name)

			// 1. Flashloan / Token / Fallback callbacks
			for _, cb := range callbackNames {
				if strings.EqualFold(fn.Name, cb) || strings.Contains(lowerName, "callback") || strings.Contains(lowerName, "flashloan") {
					surfaces = append(surfaces, CallbackSurface{
						Contract:       c.Name,
						FilePath:       c.FilePath,
						Function:       fn.Name,
						Line:           fn.StartLine,
						Kind:           "flashloan_callback",
						Details:        fmt.Sprintf("Callback/FlashLoan surface (vis=%s, nonReentrant=%v)", fn.Visibility, hasGuard),
						HasReentrancyG: hasGuard,
					})
					break
				}
			}

			// 2. Delegatecall / low-level call sites
			if strings.Contains(fn.Body, ".delegatecall(") {
				surfaces = append(surfaces, CallbackSurface{
					Contract:       c.Name,
					FilePath:       c.FilePath,
					Function:       fn.Name,
					Line:           fn.StartLine,
					Kind:           "delegatecall_site",
					Details:        "Low-level DELEGATECALL inside function body",
					HasReentrancyG: hasGuard,
				})
			}

			// 3. Read-only reentrancy pricing views
			for _, pv := range priceViewHints {
				if strings.EqualFold(fn.Name, pv) {
					surfaces = append(surfaces, CallbackSurface{
						Contract:       c.Name,
						FilePath:       c.FilePath,
						Function:       fn.Name,
						Line:           fn.StartLine,
						Kind:           "readonly_price_view",
						Details:        "Valuation/pricing view potentially readable mid-callback (check read-only reentrancy)",
						HasReentrancyG: hasGuard,
					})
					break
				}
			}

			// 4. Cross-contract calls to other protocol contracts (adds edges to Asset Graph)
			for targetName := range contractNames {
				if targetName == c.Name || len(targetName) < 4 {
					continue
				}
				if strings.Contains(fn.Body, targetName+"(") || strings.Contains(fn.Body, "I"+targetName+"(") {
					tID := fmt.Sprintf("%s:contract:%s", auditID, targetName)
					edges = append(edges, graph.AssetEdge{
						ID:       fmt.Sprintf("%s:calls:%s:%s:%s", auditID, c.Name, fn.Name, targetName),
						AuditID:  auditID,
						SourceID: cID,
						TargetID: tID,
						Relation: "calls:" + fn.Name,
					})
				}
			}
		}
	}

	return surfaces, edges
}

func FormatCallbackGraphReport(surfaces []CallbackSurface, crossEdges int) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("GRAFO DE CALLBACKS & FLUXO CROSS-CONTRACT (%d superfícies críticas | %d ligações cross-contract):\n", len(surfaces), crossEdges))

	byKind := map[string][]CallbackSurface{}
	for _, s := range surfaces {
		byKind[s.Kind] = append(byKind[s.Kind], s)
	}

	order := []string{"flashloan_callback", "delegatecall_site", "readonly_price_view"}
	for _, k := range order {
		items := byKind[k]
		if len(items) == 0 {
			continue
		}
		sb.WriteString(fmt.Sprintf("\n[%s] (%d):\n", strings.ToUpper(k), len(items)))
		limit := len(items)
		if limit > 15 {
			limit = 15
		}
		for i := 0; i < limit; i++ {
			it := items[i]
			sb.WriteString(fmt.Sprintf("- %s.%s (%s:%d) — %s\n", it.Contract, it.Function, it.FilePath, it.Line, it.Details))
		}
	}
	return sb.String()
}
