package evm

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// CompilerModel is an artifact interpretation layer, independent of process/RPC orchestration.
// It describes compiler semantics, never vulnerability or runtime verification.
type CompilerModel struct {
	Contracts []CompilerContract `json:"contracts"`
}
type CompilerContract struct {
	Identity        string             `json:"identity"`
	ASTID           int                `json:"ast_id"`
	LinearizedBases []int              `json:"linearized_bases"`
	Functions       []CompilerFunction `json:"functions"`
	Storage         json.RawMessage    `json:"storage_layout"`
	Selectors       map[string]string  `json:"selectors"`
}
type CompilerFunction struct {
	ID              int    `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Visibility      string `json:"visibility"`
	StateMutability string `json:"state_mutability"`
	SourceRange     string `json:"source_range"`
	References      []int  `json:"referenced_declarations"`
}
type compilerAST struct {
	ID              int               `json:"id"`
	NodeType        string            `json:"nodeType"`
	Name            string            `json:"name"`
	Kind            string            `json:"kind"`
	Visibility      string            `json:"visibility"`
	StateMutability string            `json:"stateMutability"`
	Src             string            `json:"src"`
	LinearizedBases []int             `json:"linearizedBaseContracts"`
	Nodes           []json.RawMessage `json:"nodes"`
}

func ParseCompilerModel(raw []byte) (CompilerModel, error) {
	var output struct {
		Errors []struct {
			Severity string
			Message  string
		} `json:"errors"`
		Sources map[string]struct {
			AST compilerAST `json:"ast"`
		} `json:"sources"`
		Contracts map[string]map[string]struct {
			Storage json.RawMessage `json:"storageLayout"`
			EVM     struct {
				Selectors map[string]string `json:"methodIdentifiers"`
			} `json:"evm"`
		} `json:"contracts"`
	}
	var model CompilerModel
	if err := json.Unmarshal(raw, &output); err != nil {
		return model, err
	}
	for _, e := range output.Errors {
		if e.Severity == "error" {
			return model, fmt.Errorf("compiler error: %s", e.Message)
		}
	}
	for file, source := range output.Sources {
		if source.AST.NodeType != "SourceUnit" {
			return model, fmt.Errorf("missing SourceUnit AST: %s", file)
		}
		for _, rawNode := range source.AST.Nodes {
			var node compilerAST
			if err := json.Unmarshal(rawNode, &node); err != nil {
				return model, err
			}
			if node.NodeType != "ContractDefinition" {
				continue
			}
			artifact, ok := output.Contracts[file][node.Name]
			if !ok {
				return model, fmt.Errorf("missing artifact: %s:%s", file, node.Name)
			}
			contract := CompilerContract{Identity: file + ":" + node.Name, ASTID: node.ID, LinearizedBases: node.LinearizedBases, Storage: artifact.Storage, Selectors: artifact.EVM.Selectors}
			for _, rawMember := range node.Nodes {
				var member compilerAST
				if err := json.Unmarshal(rawMember, &member); err != nil {
					return model, err
				}
				if member.NodeType != "FunctionDefinition" {
					continue
				}
				refs := map[int]bool{}
				var tree any
				if err := json.Unmarshal(rawMember, &tree); err != nil {
					return model, err
				}
				collectDeclarationReferences(tree, refs)
				fn := CompilerFunction{ID: member.ID, Name: member.Name, Kind: member.Kind, Visibility: member.Visibility, StateMutability: member.StateMutability, SourceRange: member.Src}
				for id := range refs {
					fn.References = append(fn.References, id)
				}
				sort.Ints(fn.References)
				contract.Functions = append(contract.Functions, fn)
			}
			model.Contracts = append(model.Contracts, contract)
		}
	}
	if len(model.Contracts) == 0 {
		return model, fmt.Errorf("no compiler contracts")
	}
	sort.Slice(model.Contracts, func(i, j int) bool { return model.Contracts[i].Identity < model.Contracts[j].Identity })
	return model, nil
}
func collectDeclarationReferences(value any, refs map[int]bool) {
	switch v := value.(type) {
	case map[string]any:
		if id, ok := v["referencedDeclaration"].(float64); ok && id >= 0 {
			refs[int(id)] = true
		}
		for _, child := range v {
			collectDeclarationReferences(child, refs)
		}
	case []any:
		for _, child := range v {
			collectDeclarationReferences(child, refs)
		}
	}
}

// LocalLineCoverage counts only executed instrumented source lines. It does not
// infer verified properties, storage coupling, or unseen paths from line hits.
type LocalLineCoverage struct {
	File  string `json:"file"`
	Lines int    `json:"lines"`
	Hit   int    `json:"hit"`
}

func ParseLocalLCOV(raw string, sources map[string]string) ([]LocalLineCoverage, error) {
	counts := map[string]map[int]bool{}
	file := ""
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "SF:") {
			file = strings.TrimPrefix(line, "SF:")
			if _, ok := sources[file]; !ok {
				file = ""
				continue
			}
			if counts[file] == nil {
				counts[file] = map[int]bool{}
			}
		} else if strings.HasPrefix(line, "DA:") && file != "" {
			parts := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(parts) < 2 {
				return nil, fmt.Errorf("invalid DA record")
			}
			lineNo, e1 := strconv.Atoi(parts[0])
			hits, e2 := strconv.Atoi(parts[1])
			if e1 != nil || e2 != nil || lineNo <= 0 || hits < 0 || lineNo > strings.Count(sources[file], "\n")+1 {
				return nil, fmt.Errorf("invalid line evidence for %s", file)
			}
			counts[file][lineNo] = counts[file][lineNo] || hits > 0
		} else if line == "end_of_record" {
			file = ""
		}
	}
	var result []LocalLineCoverage
	for file, lines := range counts {
		c := LocalLineCoverage{File: file, Lines: len(lines)}
		for _, hit := range lines {
			if hit {
				c.Hit++
			}
		}
		result = append(result, c)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no local instrumentation records")
	}
	sort.Slice(result, func(i, j int) bool { return result[i].File < result[j].File })
	return result, nil
}
