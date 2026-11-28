package evm

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"chainartex/internal/graph"
)

const (
	// EIP-1967 & Legacy ZeppelinOS (e.g., USDC) proxy storage slots
	slotEIP1967Impl   = "0x360894a13ba1a3210667c828492db98dca3e2076cc3735a920a3ca505d382bbc"
	slotEIP1967Admin  = "0xb53127684a568b3173ae13b9f8a6016e243e63b6e8ee1178d6a717850b5d6103"
	slotEIP1967Beacon = "0xa3f0ad74e5423aebfd80d3ef4346578335a9a72aeaee59ff6cb3582b35133d50"
	slotZeppelinImpl  = "0x7050c9e0f4ca769c69bd3a8ef740bc37934f8e2c036e5a723fd8ee048ed3f8c3"
	slotZeppelinAdmin = "0x10d6a54a4754c8869d6886b5f5d7fbfa5b4522237ea5c60d11bc4e7a1ff9390b"

	// Common ERC-20 / DeFi event topics
	topicTransfer  = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"
	topicApproval  = "0x8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b925"
	topicUniV2Swap = "0xd78ad95fa46c994b6551d0da85fc275fe613ce37657fb8d5e3d130840159d822"
	topicUniV3Swap = "0xc42079f94a6350d7e6235f29174924f928cc2ac818eb64fed8004e115fbcca67"
	topicWETHDep   = "0xe1fffcc4923d04b559f4d29a8bfc6cda04eb5b0d3c460751c2402c5c5cc9109c"
	topicWETHWdr   = "0x7fcf532c15f0a6db0bd6d0e038bea71d30d808c7d98cb3bf7268a95bf5081b65"
)

type ChainPreset struct {
	Name    string `json:"name"`
	ChainID int64  `json:"chain_id"`
	RPCURL  string `json:"rpc_url"`
}

var ChainPresets = map[string]ChainPreset{
	"ethereum": {Name: "Ethereum Mainnet", ChainID: 1, RPCURL: "https://ethereum-rpc.publicnode.com"},
	"arbitrum": {Name: "Arbitrum One", ChainID: 42161, RPCURL: "https://arbitrum-one-rpc.publicnode.com"},
	"base":     {Name: "Base Mainnet", ChainID: 8453, RPCURL: "https://base-rpc.publicnode.com"},
	"optimism": {Name: "OP Mainnet", ChainID: 10, RPCURL: "https://optimism-rpc.publicnode.com"},
	"polygon":  {Name: "Polygon PoS", ChainID: 137, RPCURL: "https://polygon-bor-rpc.publicnode.com"},
	"bsc":      {Name: "BNB Smart Chain", ChainID: 56, RPCURL: "https://bsc-rpc.publicnode.com"},
}

func ResolveChainRPC(chainOrURL string, fallback string) (string, int64) {
	s := strings.TrimSpace(chainOrURL)
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s, 0
	}
	if p, ok := ChainPresets[strings.ToLower(s)]; ok {
		return p.RPCURL, p.ChainID
	}
	if fallback != "" {
		return fallback, 1
	}
	return ChainPresets["ethereum"].RPCURL, 1
}

type RPCClient struct {
	URL  string
	HTTP *http.Client
}

func NewRPCClient(url string) *RPCClient {
	return &RPCClient{
		URL:  url,
		HTTP: &http.Client{Timeout: 25 * time.Second},
	}
}

func (c *RPCClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rpc %s: %w", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("rpc decode %s: %w", method, err)
	}
	if out.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	return out.Result, nil
}

func (c *RPCClient) ChainID(ctx context.Context) (int64, error) {
	res, err := c.Call(ctx, "eth_chainId", []any{})
	if err != nil {
		return 0, err
	}
	var hexStr string
	_ = json.Unmarshal(res, &hexStr)
	return parseHexInt64(hexStr), nil
}

func (c *RPCClient) GetCode(ctx context.Context, addr string) (string, error) {
	res, err := c.Call(ctx, "eth_getCode", []any{addr, "latest"})
	if err != nil {
		return "", err
	}
	var code string
	_ = json.Unmarshal(res, &code)
	return code, nil
}

func (c *RPCClient) GetStorageAt(ctx context.Context, addr, slot string) (string, error) {
	res, err := c.Call(ctx, "eth_getStorageAt", []any{addr, slot, "latest"})
	if err != nil {
		return "", err
	}
	var val string
	_ = json.Unmarshal(res, &val)
	return val, nil
}

func (c *RPCClient) GetBalance(ctx context.Context, addr string) (*big.Int, error) {
	res, err := c.Call(ctx, "eth_getBalance", []any{addr, "latest"})
	if err != nil {
		return big.NewInt(0), err
	}
	var hexStr string
	_ = json.Unmarshal(res, &hexStr)
	return parseHexBigInt(hexStr), nil
}

// MinimalProxyImplementation recognizes only the exact EIP-1167 runtime, not
// an arbitrary PUSH20 or a delegatecall embedded in unrelated bytecode.
func MinimalProxyImplementation(code string) string {
	clean := strings.TrimPrefix(strings.ToLower(code), "0x")
	if len(clean) != 90 || !strings.HasPrefix(clean, "363d3d373d3d3d363d73") || !strings.HasSuffix(clean, "5af43d82803e903d91602b57fd5bf3") {
		return ""
	}
	raw, err := hex.DecodeString(clean)
	if err != nil || len(raw) != 45 {
		return ""
	}
	addr := clean[20:60]
	if addr == strings.Repeat("0", 40) {
		return ""
	}
	return "0x" + addr
}

type ProxyInfo struct {
	Type           string `json:"type,omitempty"`
	IsProxy        bool   `json:"is_proxy"`
	Implementation string `json:"implementation,omitempty"`
	Admin          string `json:"admin,omitempty"`
	Beacon         string `json:"beacon,omitempty"`
}

type BytecodeReport struct {
	CodeSizeBytes    int      `json:"code_size_bytes"`
	Selectors        []string `json:"selectors"`
	ResolvedFuncs    []string `json:"resolved_funcs"`
	DangerousOpcodes []string `json:"dangerous_opcodes"`
	HeimdallOutput   string   `json:"heimdall_output,omitempty"`
}

type OnChainContractReport struct {
	Address        string         `json:"address"`
	ChainID        int64          `json:"chain_id"`
	RPCURL         string         `json:"rpc_url"`
	ETHBalanceWei  string         `json:"eth_balance_wei"`
	IsContract     bool           `json:"is_contract"`
	Proxy          ProxyInfo      `json:"proxy"`
	VerifiedSource bool           `json:"verified_source"`
	SourceProvider string         `json:"source_provider"` // sourcify | etherscan | bytecode-only
	StagedDir      string         `json:"staged_dir,omitempty"`
	StagedFiles    []string       `json:"staged_files,omitempty"`
	Bytecode       BytecodeReport `json:"bytecode"`
}

// InspectContractOnChain resolves EIP-1967 proxies, downloads verified Solidity from Sourcify/Etherscan, or runs bytecode/Heimdall forensics.
func InspectContractOnChain(
	ctx context.Context,
	address string,
	rpcURL string,
	workspaceDir string,
	etherscanKey string,
	heimdallBin string,
) (OnChainContractReport, error) {
	rpc := NewRPCClient(rpcURL)
	chainID, err := rpc.ChainID(ctx)
	if err != nil {
		return OnChainContractReport{}, fmt.Errorf("connect rpc %s: %w", rpcURL, err)
	}

	bal, _ := rpc.GetBalance(ctx, address)
	code, err := rpc.GetCode(ctx, address)
	if err != nil {
		return OnChainContractReport{}, err
	}

	rep := OnChainContractReport{
		Address:       strings.ToLower(address),
		ChainID:       chainID,
		RPCURL:        rpcURL,
		ETHBalanceWei: bal.String(),
		IsContract:    len(code) > 2 && code != "0x",
	}
	if !rep.IsContract {
		rep.SourceProvider = "eoa"
		return rep, nil
	}

	// 1. Resolve EIP-1967 & Legacy ZeppelinOS Proxy Slots
	for _, slot := range []string{slotEIP1967Impl, slotZeppelinImpl} {
		if implSlot, err := rpc.GetStorageAt(ctx, address, slot); err == nil {
			if implAddr := extractSlotAddress(implSlot); implAddr != "" {
				rep.Proxy.IsProxy = true
				rep.Proxy.Type = "storage_proxy"
				rep.Proxy.Implementation = implAddr
				break
			}
		}
	}
	for _, slot := range []string{slotEIP1967Admin, slotZeppelinAdmin} {
		if adminSlot, err := rpc.GetStorageAt(ctx, address, slot); err == nil {
			if adminAddr := extractSlotAddress(adminSlot); adminAddr != "" {
				rep.Proxy.Admin = adminAddr
				break
			}
		}
	}
	if beaconSlot, err := rpc.GetStorageAt(ctx, address, slotEIP1967Beacon); err == nil {
		if beaconAddr := extractSlotAddress(beaconSlot); beaconAddr != "" {
			rep.Proxy.IsProxy = true
			rep.Proxy.Beacon = beaconAddr
			rep.Proxy.Type = "beacon"
		}
	}

	// A minimal clone has its immutable target in runtime code, not storage.
	if impl := MinimalProxyImplementation(code); impl != "" {
		rep.Proxy.IsProxy = true
		rep.Proxy.Implementation = impl
		rep.Proxy.Type = "eip1167"
		rep.Proxy.Admin = ""
		rep.Proxy.Beacon = ""
	}
	// Target code/source address: implementation if proxy, else contract itself
	inspectAddr := address
	inspectCode := code
	if rep.Proxy.Implementation != "" {
		inspectAddr = rep.Proxy.Implementation
		if c2, err := rpc.GetCode(ctx, inspectAddr); err == nil && len(c2) > 2 {
			inspectCode = c2
		}
	}

	// 2. Multi-Explorer Verified Source Resolution:
	//    Sourcify -> Blockscout v2 (keyless) -> Routescan (keyless) -> Etherscan V2 (if key provided)
	stagedDir := filepath.Join(workspaceDir, fmt.Sprintf("onchain-%d-%s", chainID, strings.TrimPrefix(strings.ToLower(inspectAddr), "0x")))
	if files, err := fetchSourcifySources(ctx, chainID, inspectAddr, stagedDir); err == nil && len(files) > 0 {
		rep.VerifiedSource = true
		rep.SourceProvider = "sourcify"
		rep.StagedDir = stagedDir
		rep.StagedFiles = files
	} else if files, err := fetchBlockscoutSources(ctx, chainID, inspectAddr, stagedDir); err == nil && len(files) > 0 {
		rep.VerifiedSource = true
		rep.SourceProvider = "blockscout"
		rep.StagedDir = stagedDir
		rep.StagedFiles = files
	} else if files, err := fetchRoutescanSources(ctx, chainID, inspectAddr, stagedDir); err == nil && len(files) > 0 {
		rep.VerifiedSource = true
		rep.SourceProvider = "routescan"
		rep.StagedDir = stagedDir
		rep.StagedFiles = files
	} else if etherscanKey != "" {
		if files, err := fetchEtherscanSources(ctx, chainID, inspectAddr, etherscanKey, stagedDir); err == nil && len(files) > 0 {
			rep.VerifiedSource = true
			rep.SourceProvider = "etherscan"
			rep.StagedDir = stagedDir
			rep.StagedFiles = files
		}
	}

	// 3. Bytecode Forensics (always compute opcode risk + 4byte selectors; run Heimdall if unverified)
	rep.Bytecode = analyzeBytecode(ctx, inspectCode, inspectAddr, rpcURL, heimdallBin, !rep.VerifiedSource)
	if !rep.VerifiedSource {
		rep.SourceProvider = "bytecode-only"
	}

	return rep, nil
}

func fetchSourcifySources(ctx context.Context, chainID int64, addr, outDir string) ([]string, error) {
	url := fmt.Sprintf("https://sourcify.dev/server/files/any/%d/%s", chainID, addr)
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) ChainArtex/2.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("sourcify status %d", resp.StatusCode)
	}
	var parsed struct {
		Files []struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}

	srcDir := filepath.Join(outDir, "src")
	_ = os.MkdirAll(srcDir, 0755)
	var saved []string
	for _, f := range parsed.Files {
		if !strings.HasSuffix(f.Name, ".sol") || strings.TrimSpace(f.Content) == "" {
			continue
		}
		dest := filepath.Join(srcDir, filepath.Base(f.Name))
		if err := os.WriteFile(dest, []byte(f.Content), 0644); err == nil {
			saved = append(saved, dest)
		}
	}
	if len(saved) > 0 {
		_ = os.WriteFile(filepath.Join(outDir, "foundry.toml"), []byte("[profile.default]\nsrc = \"src\"\nout = \"out\"\nlibs = [\"lib\"]\n"), 0644)
	}
	return saved, nil
}

func fetchEtherscanSources(ctx context.Context, chainID int64, addr, apiKey, outDir string) ([]string, error) {
	url := fmt.Sprintf("https://api.etherscan.io/v2/api?chainid=%d&module=contract&action=getsourcecode&address=%s&apikey=%s", chainID, addr, apiKey)
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var parsed struct {
		Status string `json:"status"`
		Result []struct {
			ContractName string `json:"ContractName"`
			SourceCode   string `json:"SourceCode"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || len(parsed.Result) == 0 {
		return nil, fmt.Errorf("etherscan empty")
	}
	rawSrc := strings.TrimSpace(parsed.Result[0].SourceCode)
	if rawSrc == "" {
		return nil, fmt.Errorf("unverified")
	}

	srcDir := filepath.Join(outDir, "src")
	_ = os.MkdirAll(srcDir, 0755)
	var saved []string

	// Handle Solidity Standard JSON Input wrapped in {{ ... }}
	if strings.HasPrefix(rawSrc, "{{") && strings.HasSuffix(rawSrc, "}}") {
		inner := rawSrc[1 : len(rawSrc)-1]
		var std struct {
			Sources map[string]struct {
				Content string `json:"content"`
			} `json:"sources"`
		}
		if err := json.Unmarshal([]byte(inner), &std); err == nil {
			for k, v := range std.Sources {
				if strings.HasSuffix(k, ".sol") {
					dest := filepath.Join(srcDir, filepath.Base(k))
					if err := os.WriteFile(dest, []byte(v.Content), 0644); err == nil {
						saved = append(saved, dest)
					}
				}
			}
		}
	}
	if len(saved) == 0 {
		name := parsed.Result[0].ContractName
		if name == "" {
			name = "Contract"
		}
		dest := filepath.Join(srcDir, name+".sol")
		if err := os.WriteFile(dest, []byte(rawSrc), 0644); err == nil {
			saved = append(saved, dest)
		}
	}
	return saved, nil
}

func blockscoutBaseURL(chainID int64) string {
	switch chainID {
	case 1:
		return "https://eth.blockscout.com"
	case 42161:
		return "https://arbitrum.blockscout.com"
	case 8453:
		return "https://base.blockscout.com"
	case 10:
		return "https://optimism.blockscout.com"
	case 137:
		return "https://polygon.blockscout.com"
	default:
		return ""
	}
}

func fetchBlockscoutSources(ctx context.Context, chainID int64, addr, outDir string) ([]string, error) {
	base := blockscoutBaseURL(chainID)
	if base == "" {
		return nil, fmt.Errorf("unsupported blockscout chain %d", chainID)
	}
	url := fmt.Sprintf("%s/api/v2/smart-contracts/%s", base, addr)
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("blockscout status %d", resp.StatusCode)
	}
	var parsed struct {
		Name              string `json:"name"`
		SourceCode        string `json:"source_code"`
		AdditionalSources []struct {
			FilePath   string `json:"file_path"`
			SourceCode string `json:"source_code"`
		} `json:"additional_sources"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if strings.TrimSpace(parsed.SourceCode) == "" {
		return nil, fmt.Errorf("blockscout unverified")
	}
	srcDir := filepath.Join(outDir, "src")
	_ = os.MkdirAll(srcDir, 0755)
	var saved []string
	mainName := strings.TrimSpace(parsed.Name)
	if mainName == "" {
		mainName = "Contract"
	}
	mainDest := filepath.Join(srcDir, mainName+".sol")
	if err := os.WriteFile(mainDest, []byte(parsed.SourceCode), 0644); err == nil {
		saved = append(saved, mainDest)
	}
	for _, add := range parsed.AdditionalSources {
		if strings.TrimSpace(add.SourceCode) == "" {
			continue
		}
		baseName := filepath.Base(add.FilePath)
		if !strings.HasSuffix(baseName, ".sol") {
			baseName += ".sol"
		}
		dest := filepath.Join(srcDir, baseName)
		if err := os.WriteFile(dest, []byte(add.SourceCode), 0644); err == nil {
			saved = append(saved, dest)
		}
	}
	if len(saved) > 0 {
		_ = os.WriteFile(filepath.Join(outDir, "foundry.toml"), []byte("[profile.default]\nsrc = \"src\"\nout = \"out\"\nlibs = [\"lib\"]\n"), 0644)
	}
	return saved, nil
}

func fetchRoutescanSources(ctx context.Context, chainID int64, addr, outDir string) ([]string, error) {
	url := fmt.Sprintf("https://api.routescan.io/v2/network/mainnet/evm/%d/etherscan/api?module=contract&action=getsourcecode&address=%s", chainID, addr)
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("routescan status %d", resp.StatusCode)
	}
	var parsed struct {
		Status string `json:"status"`
		Result []struct {
			ContractName string `json:"ContractName"`
			SourceCode   string `json:"SourceCode"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || len(parsed.Result) == 0 {
		return nil, fmt.Errorf("routescan empty")
	}
	rawSrc := strings.TrimSpace(parsed.Result[0].SourceCode)
	if rawSrc == "" {
		return nil, fmt.Errorf("routescan unverified")
	}
	srcDir := filepath.Join(outDir, "src")
	_ = os.MkdirAll(srcDir, 0755)
	var saved []string
	if strings.HasPrefix(rawSrc, "{{") && strings.HasSuffix(rawSrc, "}}") {
		inner := rawSrc[1 : len(rawSrc)-1]
		var std struct {
			Sources map[string]struct {
				Content string `json:"content"`
			} `json:"sources"`
		}
		if err := json.Unmarshal([]byte(inner), &std); err == nil {
			for k, v := range std.Sources {
				if strings.HasSuffix(k, ".sol") {
					dest := filepath.Join(srcDir, filepath.Base(k))
					if err := os.WriteFile(dest, []byte(v.Content), 0644); err == nil {
						saved = append(saved, dest)
					}
				}
			}
		}
	}
	if len(saved) == 0 {
		name := strings.TrimSpace(parsed.Result[0].ContractName)
		if name == "" {
			name = "Contract"
		}
		dest := filepath.Join(srcDir, name+".sol")
		if err := os.WriteFile(dest, []byte(rawSrc), 0644); err != nil {
			return nil, err
		}
		saved = append(saved, dest)
	}
	return saved, nil
}

func analyzeBytecode(ctx context.Context, hexCode, addr, rpcURL, heimdallBin string, runDecompiler bool) BytecodeReport {
	clean := strings.TrimPrefix(strings.ToLower(hexCode), "0x")
	rawFull, err := hex.DecodeString(clean)
	rep := BytecodeReport{CodeSizeBytes: len(rawFull)}
	if err != nil || len(rawFull) == 0 {
		return rep
	}

	// Strip trailing CBOR compiler metadata so bytes inside the IPFS/Swarm hash are never misread as SELFDESTRUCT/DELEGATECALL opcodes
	raw := StripSolidityCBORMetadata(rawFull)

	// Disassemble minimally to find PUSH4 selectors & dangerous opcodes (skipping PUSH data)
	selSet := map[string]bool{}
	opSet := map[string]bool{}
	for i := 0; i < len(raw); i++ {
		op := raw[i]
		if op >= 0x60 && op <= 0x7f {
			n := int(op-0x60) + 1
			if op == 0x63 && i+4 < len(raw) {
				sel := "0x" + hex.EncodeToString(raw[i+1:i+5])
				if sel != "0x00000000" && sel != "0xffffffff" {
					selSet[sel] = true
				}
			}
			i += n
			continue
		}
		switch op {
		case 0xf4:
			opSet["DELEGATECALL"] = true
		case 0xff:
			opSet["SELFDESTRUCT"] = true
		case 0xf5:
			opSet["CREATE2"] = true
		case 0xf2:
			opSet["CALLCODE"] = true
		}
	}

	for sel := range selSet {
		rep.Selectors = append(rep.Selectors, sel)
	}
	sort.Strings(rep.Selectors)
	if len(rep.Selectors) > 25 {
		rep.Selectors = rep.Selectors[:25]
	}
	for op := range opSet {
		rep.DangerousOpcodes = append(rep.DangerousOpcodes, op)
	}
	sort.Strings(rep.DangerousOpcodes)

	// Resolve 4-byte selectors via OpenChain signature database
	if len(rep.Selectors) > 0 {
		rep.ResolvedFuncs = lookupOpenChainSelectors(ctx, rep.Selectors)
	}

	// Run Heimdall-rs decompiler if available and contract is unverified
	if runDecompiler && heimdallBin != "" {
		runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		tmpOut := filepath.Join(os.TempDir(), fmt.Sprintf("chainartex-heimdall-%d", time.Now().UnixNano()))
		defer os.RemoveAll(tmpOut)
		cmd := exec.CommandContext(runCtx, heimdallBin, "decompile", addr, "--rpc-url", rpcURL, "--output", tmpOut, "--default")
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		_ = cmd.Run()
		if decomp, err := os.ReadFile(filepath.Join(tmpOut, "decompiled.sol")); err == nil && len(decomp) > 0 {
			rep.HeimdallOutput = truncate(string(decomp), 4000)
		} else if out.Len() > 0 {
			rep.HeimdallOutput = truncate(out.String(), 1500)
		}
	}

	return rep
}

func lookupOpenChainSelectors(ctx context.Context, selectors []string) []string {
	if len(selectors) == 0 {
		return nil
	}
	url := "https://api.openchain.xyz/signature-database/v1/lookup?function=" + strings.Join(selectors, ",")
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	var parsed struct {
		Result struct {
			Function map[string][]struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil
	}
	var out []string
	for _, sel := range selectors {
		if items := parsed.Result.Function[sel]; len(items) > 0 {
			out = append(out, fmt.Sprintf("%s -> %s", sel, items[0].Name))
		}
	}
	return out
}

// --- TRANSACTION FORENSICS & FUND-FLOW GRAPH ---

type TransferEvent struct {
	Token  string `json:"token"`
	From   string `json:"from"`
	To     string `json:"to"`
	Amount string `json:"amount"`
	Hop    int    `json:"hop"`
}

type TxForensicReport struct {
	TxHash        string            `json:"tx_hash"`
	ChainID       int64             `json:"chain_id"`
	RPCURL        string            `json:"rpc_url"`
	BlockNumber   int64             `json:"block_number"`
	From          string            `json:"from"`
	To            string            `json:"to"`
	ValueWei      string            `json:"value_wei"`
	Status        string            `json:"status"` // success | reverted
	GasUsed       int64             `json:"gas_used"`
	LogCount      int               `json:"log_count"`
	Transfers     []TransferEvent   `json:"transfers"`
	SwapEvents    int               `json:"swap_events"`
	ApprovalCount int               `json:"approval_count"`
	BalanceDeltas map[string]string `json:"balance_deltas"`
	CastTrace     string            `json:"cast_trace"`
	Anomalies     []string          `json:"anomalies"`
}

// InvestigateTransaction performs full on-chain tx forensics: receipt decoding, balance deltas, multi-hop fund flow, and `cast run` call trace replay.
func InvestigateTransaction(
	ctx context.Context,
	auditID string,
	txHash string,
	rpcURL string,
	foundryBinDir string,
) (TxForensicReport, []graph.AssetNode, []graph.AssetEdge, error) {
	rpc := NewRPCClient(rpcURL)
	chainID, err := rpc.ChainID(ctx)
	if err != nil {
		return TxForensicReport{}, nil, nil, fmt.Errorf("connect rpc %s: %w", rpcURL, err)
	}

	txRaw, err := rpc.Call(ctx, "eth_getTransactionByHash", []any{txHash})
	if err != nil {
		return TxForensicReport{}, nil, nil, err
	}
	if string(txRaw) == "null" || len(txRaw) == 0 {
		return TxForensicReport{}, nil, nil, fmt.Errorf("transaction %s not found on %s", txHash, rpcURL)
	}
	var tx struct {
		From        string `json:"from"`
		To          string `json:"to"`
		Value       string `json:"value"`
		BlockNumber string `json:"blockNumber"`
		Input       string `json:"input"`
	}
	_ = json.Unmarshal(txRaw, &tx)

	rcptRaw, err := rpc.Call(ctx, "eth_getTransactionReceipt", []any{txHash})
	if err != nil {
		return TxForensicReport{}, nil, nil, err
	}
	var rcpt struct {
		Status  string `json:"status"`
		GasUsed string `json:"gasUsed"`
		Logs    []struct {
			Address string   `json:"address"`
			Topics  []string `json:"topics"`
			Data    string   `json:"data"`
		} `json:"logs"`
	}
	_ = json.Unmarshal(rcptRaw, &rcpt)

	statusStr := "reverted"
	if rcpt.Status == "0x1" {
		statusStr = "success"
	}

	rep := TxForensicReport{
		TxHash:        txHash,
		ChainID:       chainID,
		RPCURL:        rpcURL,
		BlockNumber:   parseHexInt64(tx.BlockNumber),
		From:          strings.ToLower(tx.From),
		To:            strings.ToLower(tx.To),
		ValueWei:      parseHexBigInt(tx.Value).String(),
		Status:        statusStr,
		GasUsed:       parseHexInt64(rcpt.GasUsed),
		LogCount:      len(rcpt.Logs),
		BalanceDeltas: map[string]string{},
	}

	// Track balance deltas per (address + token)
	deltaMap := map[string]*big.Int{}
	addDelta := func(addr, token string, delta *big.Int) {
		k := fmt.Sprintf("%s @ %s", shortAddr(addr), shortAddr(token))
		if _, ok := deltaMap[k]; !ok {
			deltaMap[k] = big.NewInt(0)
		}
		deltaMap[k].Add(deltaMap[k], delta)
	}

	// Build Fund-Flow Graph nodes & edges
	nodes := []graph.AssetNode{}
	edges := []graph.AssetEdge{}
	seenNode := map[string]bool{}
	addNode := func(addr, nodeType, label string) string {
		id := fmt.Sprintf("%s:addr:%s", auditID, strings.ToLower(addr))
		if !seenNode[id] {
			seenNode[id] = true
			nodes = append(nodes, graph.AssetNode{
				ID:       id,
				AuditID:  auditID,
				Type:     nodeType,
				Name:     label,
				FilePath: strings.ToLower(addr),
				Metadata: map[string]any{"address": strings.ToLower(addr), "chain_id": chainID},
			})
		}
		return id
	}

	fromID := addNode(rep.From, "role", "EOA "+shortAddr(rep.From))
	if rep.To != "" {
		toID := addNode(rep.To, "contract", "Target "+shortAddr(rep.To))
		edges = append(edges, graph.AssetEdge{
			ID:       fmt.Sprintf("%s:txcall:%s:%s", auditID, rep.From, rep.To),
			AuditID:  auditID,
			SourceID: fromID,
			TargetID: toID,
			Relation: "tx_call",
		})
	}

	for idx, lg := range rcpt.Logs {
		if len(lg.Topics) == 0 {
			continue
		}
		t0 := strings.ToLower(lg.Topics[0])
		switch t0 {
		case topicTransfer:
			if len(lg.Topics) >= 3 {
				from := extractTopicAddress(lg.Topics[1])
				to := extractTopicAddress(lg.Topics[2])
				amt := parseHexBigInt(lg.Data)
				tok := strings.ToLower(lg.Address)
				rep.Transfers = append(rep.Transfers, TransferEvent{
					Token:  tok,
					From:   from,
					To:     to,
					Amount: amt.String(),
					Hop:    1,
				})
				neg := new(big.Int).Neg(amt)
				addDelta(from, tok, neg)
				addDelta(to, tok, amt)

				sID := addNode(from, "token", shortAddr(from))
				dID := addNode(to, "token", shortAddr(to))
				edges = append(edges, graph.AssetEdge{
					ID:       fmt.Sprintf("%s:xfer:%d", auditID, idx),
					AuditID:  auditID,
					SourceID: sID,
					TargetID: dID,
					Relation: fmt.Sprintf("ERC20(%s)", shortAddr(tok)),
				})
			}
		case topicApproval:
			rep.ApprovalCount++
		case topicUniV2Swap, topicUniV3Swap:
			rep.SwapEvents++
			addNode(lg.Address, "oracle", "DEX Pool "+shortAddr(lg.Address))
		case topicWETHDep, topicWETHWdr:
			addNode(lg.Address, "token", "WETH "+shortAddr(lg.Address))
		}
	}

	for k, v := range deltaMap {
		if v.Sign() != 0 {
			rep.BalanceDeltas[k] = v.String()
		}
	}

	// Flag forensic anomalies automatically
	if rep.SwapEvents >= 2 && len(rep.Transfers) >= 6 {
		rep.Anomalies = append(rep.Anomalies, fmt.Sprintf("Padrão multi-swap/arbitragem ou flash-loan detectado (%d swaps, %d transferências ERC-20 em uma única transação).", rep.SwapEvents, len(rep.Transfers)))
	}
	if rep.Status == "reverted" {
		rep.Anomalies = append(rep.Anomalies, "Transação revertida on-chain (possível tentativa de exploração bloqueada ou slippage/invariante violada).")
	}
	if rep.GasUsed > 1_000_000 {
		rep.Anomalies = append(rep.Anomalies, fmt.Sprintf("Consumo elevado de gas (%d gas), característico de interações compostas multi-contrato ou loops complexos.", rep.GasUsed))
	}

	// Local historical replay + call trace via `cast run`
	rep.CastTrace = runCastTxTrace(ctx, txHash, rpcURL, foundryBinDir)

	return rep, nodes, edges, nil
}

func runCastTxTrace(ctx context.Context, txHash, rpcURL, foundryBinDir string) string {
	castBin := "cast"
	if foundryBinDir != "" {
		cand := filepath.Join(foundryBinDir, "cast")
		if _, err := os.Stat(cand); err == nil {
			castBin = cand
		}
	}
	if _, err := exec.LookPath(castBin); err != nil {
		return "cast binary not found"
	}
	runCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, castBin, "run", txHash, "--rpc-url", rpcURL, "--quick")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	_ = cmd.Run()
	if out.Len() == 0 {
		return "cast run returned no trace output (archive state may be required by RPC)"
	}
	return truncate(out.String(), 5000)
}

func extractSlotAddress(slotHex string) string {
	clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(slotHex)), "0x")
	if len(clean) < 40 {
		return ""
	}
	addr := clean[len(clean)-40:]
	if strings.Trim(addr, "0") == "" {
		return ""
	}
	return "0x" + addr
}

func extractTopicAddress(topic string) string {
	return extractSlotAddress(topic)
}

func parseHexInt64(h string) int64 {
	clean := strings.TrimPrefix(strings.TrimSpace(h), "0x")
	if clean == "" {
		return 0
	}
	v, _ := strconv.ParseInt(clean, 16, 64)
	return v
}

func parseHexBigInt(h string) *big.Int {
	clean := strings.TrimPrefix(strings.TrimSpace(h), "0x")
	if clean == "" {
		return big.NewInt(0)
	}
	v := new(big.Int)
	v.SetString(clean, 16)
	return v
}

func shortAddr(a string) string {
	a = strings.ToLower(a)
	if len(a) <= 12 {
		return a
	}
	return a[:6] + "…" + a[len(a)-4:]
}
