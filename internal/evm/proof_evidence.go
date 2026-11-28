package evm

import (
	"regexp"
	"strings"
)

// ExecutableSolidity masks comments and string literals without changing offsets.
// This is a conservative lexical check, not a proof of exploit semantics.
func ExecutableSolidity(src string) string {
	b := []byte(src)
	for i := 0; i < len(b); {
		start := i
		if i+1 < len(b) && b[i] == '/' && b[i+1] == '/' {
			i += 2
			for i < len(b) && b[i] != '\n' {
				i++
			}
		} else if i+1 < len(b) && b[i] == '/' && b[i+1] == '*' {
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i = min(len(b), i+2)
		} else if b[i] == '"' || b[i] == '\'' {
			quote := b[i]
			i++
			for i < len(b) {
				if b[i] == '\\' {
					i = min(len(b), i+2)
					continue
				}
				if b[i] == quote {
					i++
					break
				}
				i++
			}
		} else {
			i++
			continue
		}
		for j := start; j < i; j++ {
			if b[j] != '\n' {
				b[j] = ' '
			}
		}
	}
	return string(b)
}

// HasTargetInvocation rejects mentions in comments, imports and test names.
func HasTargetInvocation(code, contract, function string) bool {
	code = ExecutableSolidity(code)
	for _, name := range []string{contract, function} {
		if name == "" || name == "<nil>" {
			continue
		}
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\s*\(`).MatchString(code) {
			return true
		}
	}
	return false
}

var assertionCall = regexp.MustCompile(`\b(?:assert\w*|require|expectRevert)\s*\(`)
var meaningfulIdentifier = regexp.MustCompile(`\b[A-Za-z_]\w*\b`)

// HasMeaningfulAssertion rejects literal-only checks. Independent review is still
// required: a nonconstant assertion is necessary, never sufficient, evidence.
func HasMeaningfulAssertion(src string) bool {
	code := ExecutableSolidity(src)
	for _, loc := range assertionCall.FindAllStringIndex(code, -1) {
		if strings.HasPrefix(code[loc[0]:], "expectRevert") {
			return true
		}
		depth, end := 1, loc[1]
		for end < len(code) && depth > 0 {
			if code[end] == '(' {
				depth++
			}
			if code[end] == ')' {
				depth--
			}
			end++
		}
		if depth != 0 {
			continue
		}
		args := code[loc[1] : end-1]
		for _, id := range meaningfulIdentifier.FindAllString(args, -1) {
			if id != "true" && id != "false" {
				return true
			}
		}
	}
	return false
}
