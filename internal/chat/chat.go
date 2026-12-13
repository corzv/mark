// Package chat turns Claude's markdown into short WhatsApp messages.
package chat

import (
	"regexp"
	"strings"
)

var (
	headingRe = regexp.MustCompile(`^#{1,6}\s+(.+)$`)
	boldRe    = regexp.MustCompile(`\*\*(.+?)\*\*|__(.+?)__`)
	linkRe    = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	ruleRe    = regexp.MustCompile(`^\s*(-{3,}|\*{3,}|_{3,})\s*$`)
)

// Format converts common markdown to WhatsApp formatting, leaving code fences untouched.
func Format(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		if ruleRe.MatchString(line) {
			continue
		}
		if m := headingRe.FindStringSubmatch(line); m != nil {
			line = "*" + strings.Trim(m[1], "*_ ") + "*"
		}
		line = boldRe.ReplaceAllStringFunc(line, func(s string) string {
			return "*" + s[2:len(s)-2] + "*"
		})
		line = linkRe.ReplaceAllString(line, "$1 ($2)")
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// Split breaks text into chat-sized messages: one per paragraph (code fences kept
// whole when they fit), each at most maxChars runes, and no more than maxMessages
// messages (short paragraphs get merged when there are too many).
func Split(text string, maxChars, maxMessages int) []string {
	var msgs []string
	for _, block := range blocks(text) {
		if runeLen(block) <= maxChars {
			msgs = append(msgs, block)
			continue
		}
		msgs = append(msgs, hardSplit(block, maxChars)...)
	}
	if maxMessages > 0 && len(msgs) > maxMessages {
		msgs = pack(msgs, maxChars)
	}
	return msgs
}

// blocks splits on blank lines, except inside code fences.
func blocks(text string) []string {
	var (
		out     []string
		cur     []string
		inFence bool
	)
	flush := func() {
		if b := strings.TrimSpace(strings.Join(cur, "\n")); b != "" {
			out = append(out, b)
		}
		cur = cur[:0]
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
		}
		if !inFence && strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return out
}

// hardSplit cuts an oversized block at line boundaries, then at rune boundaries.
func hardSplit(block string, maxChars int) []string {
	var (
		out []string
		cur strings.Builder
	)
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for _, line := range strings.Split(block, "\n") {
		for runeLen(line) > maxChars {
			flush()
			r := []rune(line)
			out = append(out, string(r[:maxChars]))
			line = string(r[maxChars:])
		}
		if cur.Len() > 0 && runeLen(cur.String())+1+runeLen(line) > maxChars {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(line)
	}
	flush()
	return out
}

// pack greedily merges consecutive messages while they fit in maxChars.
func pack(msgs []string, maxChars int) []string {
	var out []string
	for _, m := range msgs {
		if n := len(out); n > 0 && runeLen(out[n-1])+2+runeLen(m) <= maxChars {
			out[n-1] += "\n\n" + m
			continue
		}
		out = append(out, m)
	}
	return out
}

func runeLen(s string) int { return len([]rune(s)) }
