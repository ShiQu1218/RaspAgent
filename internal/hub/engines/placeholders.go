package engines

import (
	"fmt"
	"regexp"
	"strings"
)

var placeholder = regexp.MustCompile(`\{([^{}]+)\}`)

func ValidatePlaceholders(value string, allowed ...string) error {
	for _, match := range placeholder.FindAllStringSubmatch(value, -1) {
		found := false
		for _, name := range allowed {
			if match[1] == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown placeholder {%s}", match[1])
		}
	}
	return nil
}

func ValidateLoadCommand(command string) error {
	if err := ValidatePlaceholders(command, "model", "context"); err != nil {
		return err
	}
	// Model values are quoted arguments, so templates cannot wrap them in shell syntax.
	if strings.ContainsAny(strings.TrimPrefix(strings.TrimSpace(command), "& "), ";|&<>$`\r\n") {
		return fmt.Errorf("loadCommand must be a single command without shell operators")
	}
	var quote rune
	for _, field := range strings.Fields(command) {
		if (strings.Contains(field, "{model}") || strings.Contains(field, "{context}")) && quote != 0 {
			return fmt.Errorf("load placeholders must be outside quotes")
		}
		for _, r := range field {
			if r == '\'' || r == '"' {
				if quote == 0 {
					quote = r
				} else if quote == r {
					quote = 0
				}
			}
		}
	}
	if quote != 0 {
		return fmt.Errorf("unclosed quote in loadCommand")
	}
	for _, field := range strings.Fields(command) {
		if strings.Contains(field, "{model}") || strings.Contains(field, "{context}") {
			if field != "{model}" && field != "{context}" {
				return fmt.Errorf("load placeholders must be complete unquoted arguments: %s", field)
			}
		}
	}
	return nil
}
