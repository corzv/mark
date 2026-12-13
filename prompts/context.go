package prompts

import (
	"fmt"
	"strings"
)

// Context returns the per-installation part of the system prompt.
func Context(ownerName string, contacts []string) string {
	var sb strings.Builder
	sb.WriteString("\n")
	if ownerName != "" {
		fmt.Fprintf(&sb, "The user's name is %s. When writing to others, say you are Mark, %s's personal assistant.\n", ownerName, ownerName)
	}
	if len(contacts) > 0 {
		fmt.Fprintf(&sb, "Known contacts for send_message: %s.\n", strings.Join(contacts, ", "))
	}
	return sb.String()
}
