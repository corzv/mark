// Package prompts embeds Mark's default prompts.
package prompts

import _ "embed"

// Style is appended to Claude Code's system prompt so replies read like chat messages.
//
//go:embed style.md
var Style string
