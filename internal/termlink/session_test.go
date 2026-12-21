package termlink

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionFromTranscript(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	write := func(s string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		_ = f.Close()
	}
	write(`{"type":"user","message":{"content":"hola"}}` + "\n")
	write(`{"type":"assistant","effort":"medium","message":{"model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":40000,"output_tokens":300},"content":[{"type":"tool_use","name":"mcp__linear__create_diagram"}]}}` + "\n")
	write(`{"type":"assistant","isSidechain":true,"message":{"model":"claude-haiku-5-5","usage":{"input_tokens":9,"output_tokens":9},"content":[{"type":"tool_use","name":"mcp__other__x"}]}}` + "\n")
	info, ok := readSession(p)
	if !ok || info.Model != "claude-opus-5-5" || info.Effort != "medium" || info.Context != 40402 || info.Window != 1_000_000 {
		t.Fatalf("got %+v %v", info, ok)
	}
	if len(info.MCP) != 1 || info.MCP[0] != "linear" {
		t.Fatalf("mcp %v", info.MCP)
	}
	// Only what is new is read; a line still being written waits.
	write(`{"type":"assistant","effort":"high","message":{"model":"claude-opus-5-5","usage":{"input_tokens":1,"cache_read_input_tokens":50000,"output_tokens":10},"content":[{"type":"tool_use","name":"mcp__supabase__execute_sql"}]}}` + "\n" + `{"type":"assistant","message":{"mod`)
	info, _ = readSession(p)
	if info.Effort != "high" || info.Context != 50011 || len(info.MCP) != 2 {
		t.Fatalf("after more: %+v", info)
	}
}
