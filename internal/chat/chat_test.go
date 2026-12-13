package chat

import (
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	in := "## Resumen\n\nEsto es **importante** y [docs](https://x.dev).\n\n---\n\n```go\nx := **y**\n```"
	want := "*Resumen*\n\nEsto es *importante* y docs (https://x.dev).\n\n\n```go\nx := **y**\n```"
	if got := Format(in); got != want {
		t.Fatalf("Format:\n got %q\nwant %q", got, want)
	}
}

func TestSplitParagraphs(t *testing.T) {
	got := Split("uno\n\ndos\n\n\ntres", 100, 10)
	if strings.Join(got, "|") != "uno|dos|tres" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitKeepsFence(t *testing.T) {
	got := Split("mira:\n\n```\na\n\nb\n```", 100, 10)
	if len(got) != 2 || got[1] != "```\na\n\nb\n```" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitHard(t *testing.T) {
	long := strings.Repeat("x", 25)
	got := Split(long, 10, 10)
	if len(got) != 3 || got[0] != strings.Repeat("x", 10) || got[2] != "xxxxx" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitPacksWhenTooMany(t *testing.T) {
	got := Split("a\n\nb\n\nc\n\nd", 100, 2)
	if len(got) != 1 || got[0] != "a\n\nb\n\nc\n\nd" {
		t.Fatalf("got %q", got)
	}
}
