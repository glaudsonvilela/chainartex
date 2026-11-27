package llm

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"strings"
)

// Exact English preamble used by the active ARTEX agents in the Sherlock VM.
// Keep role-specific instructions (including JSON output contracts) after it.
//
//go:embed prompts/sherlock_system.txt
var sherlockSystemPrompt string

func SystemPromptSHA256() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(sherlockSystemPrompt)))
}

func withSherlockSystemPrompt(messages []Message) []Message {
	base := strings.TrimSpace(sherlockSystemPrompt)
	parts := []string{base}
	conversation := make([]Message, 0, len(messages)+1)
	for _, message := range messages {
		if message.Role == "system" {
			// Callers may reuse an already prepared history; never duplicate the preamble.
			content := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(message.Content), base))
			if content != "" {
				parts = append(parts, content)
			}
		} else {
			conversation = append(conversation, message)
		}
	}
	return append([]Message{{Role: "system", Content: strings.Join(parts, "\n\n")}}, conversation...)
}
