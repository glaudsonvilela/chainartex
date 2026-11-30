package agent

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"chainartex/internal/llm"
	"github.com/google/uuid"
)

// Keep long outputs recoverable through read_code without growing every future
// model request. Refuse symlinked archive directories in untrusted repositories.
func observationForHistory(repoDir, output string) string {
	if utf8.RuneCountInString(output)+len("OBSERVATION:\n") <= llm.MaxToolOutputChars {
		return "OBSERVATION:\n" + output
	}
	parent := repoDir
	for _, name := range []string{".chainartex", "tool-output"} {
		parent = filepath.Join(parent, name)
		if err := os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) {
			return observationArchiveFailure(output, err)
		}
		info, err := os.Lstat(parent)
		if err != nil {
			return observationArchiveFailure(output, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			log.Printf("[token-economy] unsafe output archive directory; retaining complete observation")
			return "OBSERVATION:\n" + output
		}
	}
	rel := filepath.Join(".chainartex", "tool-output", uuid.NewString()+".txt")
	f, err := os.OpenFile(filepath.Join(repoDir, rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return observationArchiveFailure(output, err)
	}
	_, writeErr := f.WriteString(output)
	closeErr := f.Close()
	if writeErr != nil {
		return observationArchiveFailure(output, writeErr)
	}
	if closeErr != nil {
		return observationArchiveFailure(output, closeErr)
	}
	return llm.FormatToolObservation(output, filepath.ToSlash(rel))
}

func observationArchiveFailure(output string, err error) string {
	log.Printf("[token-economy] could not archive tool output; retaining complete observation: %v", err)
	return "OBSERVATION:\n" + output
}

func describePlannerTools(args map[string]any) string {
	var names []string
	if items, ok := args["names"].([]any); ok {
		for _, item := range items {
			if name, ok := item.(string); ok {
				names = append(names, name)
			}
		}
	} else if item, ok := args["names"].(string); ok {
		names = strings.Fields(item)
	}
	return llm.DescribeTools(autonomousSystemPrompt, names)
}

// Give the model a concrete repair reason, without repeating the raw arguments.
func plannerToolRepairFeedback(err error) string {
	reason := "nenhuma chamada de ferramenta recebida"
	if err != nil {
		reason = truncateText(err.Error(), 400)
	}
	return "CHAMADA NÃO EXECUTADA: " + reason + ". Corrija os argumentos conforme o catálogo do seu papel; não repita a mesma chamada inválida. Responda com JSON válido {thought, action, args} ou uma chamada nativa quando disponível."
}
