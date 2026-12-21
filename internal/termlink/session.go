package termlink

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
)

// SessionInfo is what the window's status bar shows about the Claude Code
// session in a terminal, read from its transcript: the model and effort of the
// last answer, how full the context is, and the MCP servers it has used.
type SessionInfo struct {
	Model   string   `json:"model"`             // claude-opus-5-5
	Effort  string   `json:"effort,omitempty"`  // low | medium | high…
	Context int      `json:"context"`           // tokens in the context at the last answer
	Window  int      `json:"window"`            // the model's context window
	MCP     []string `json:"mcp,omitempty"`     // servers whose tools the session used
	Session string   `json:"session,omitempty"` // Claude's session id
}

// sessionScan is how far a transcript has been read, and what it said so far:
// transcripts grow to tens of MB, so each look reads only what is new.
type sessionScan struct {
	off   int64
	found bool
	info  SessionInfo
	mcp   map[string]bool
}

var (
	scansMu sync.Mutex
	scans   = map[string]*sessionScan{}
)

// Session describes the Claude Code session running in terminal id, if any.
func (l *Link) Session(id string) (SessionInfo, bool) {
	s := l.Terms.Get(id)
	if s == nil {
		return SessionInfo{}, false
	}
	in := s.Info()
	if in.Kind != "claude" && in.Claude == "" {
		return SessionInfo{}, false
	}
	p := l.transcriptPath(in)
	if p == "" {
		return SessionInfo{}, false
	}
	info, ok := readSession(p)
	info.Session = in.Claude
	return info, ok
}

// readSession reads what was added to a transcript since the last look.
func readSession(path string) (SessionInfo, bool) {
	scansMu.Lock()
	defer scansMu.Unlock()
	sc := scans[path]
	st, err := os.Stat(path)
	if err != nil {
		return SessionInfo{}, false
	}
	if sc == nil || st.Size() < sc.off { // new, or rewritten
		sc = &sessionScan{mcp: map[string]bool{}}
		scans[path] = sc
	}
	if st.Size() > sc.off {
		f, err := os.Open(path)
		if err != nil {
			return sc.info, sc.found
		}
		defer f.Close()
		if _, err := f.Seek(sc.off, io.SeekStart); err != nil {
			return sc.info, sc.found
		}
		// Line by line, not the whole file at once (the first look may read MBs).
		r := bufio.NewReaderSize(io.LimitReader(f, st.Size()-sc.off), 256<<10)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				break // the end, or a line still being written: it waits for the next look
			}
			sc.off += int64(len(line))
			sc.line(line)
		}
	}
	info := sc.info
	info.MCP = nil
	for s := range sc.mcp {
		info.MCP = append(info.MCP, s)
	}
	sort.Strings(info.MCP)
	info.Window = contextWindow(info.Model, info.Context)
	return info, sc.found
}

func (sc *sessionScan) line(line []byte) {
	if !bytes.Contains(line, []byte(`"type":"assistant"`)) {
		return
	}
	var e struct {
		IsSidechain bool   `json:"isSidechain"`
		Effort      string `json:"effort"`
		Message     struct {
			Model string `json:"model"`
			Usage struct {
				Input       int `json:"input_tokens"`
				CacheCreate int `json:"cache_creation_input_tokens"`
				CacheRead   int `json:"cache_read_input_tokens"`
				Output      int `json:"output_tokens"`
			} `json:"usage"`
			Content []struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &e) != nil || e.IsSidechain {
		return
	}
	for _, c := range e.Message.Content {
		if c.Type == "tool_use" && strings.HasPrefix(c.Name, "mcp__") {
			if srv, _, ok := strings.Cut(strings.TrimPrefix(c.Name, "mcp__"), "__"); ok && srv != "" {
				sc.mcp[srv] = true
			}
		}
	}
	u := e.Message.Usage
	if e.Message.Model != "" && e.Message.Model != "<synthetic>" && u.Input+u.CacheCreate+u.CacheRead > 0 {
		sc.info.Model, sc.info.Effort = e.Message.Model, e.Effort
		sc.info.Context = u.Input + u.CacheCreate + u.CacheRead + u.Output
		sc.found = true
	}
}

// contextWindow is a model's context window: a million tokens for the Claude 5
// family (and any session already past 200k), 200k otherwise.
func contextWindow(model string, used int) int {
	m := strings.ToLower(model)
	if used > 200_000 || strings.Contains(m, "[1m]") || strings.Contains(m, "-5-") || strings.HasSuffix(m, "-5") {
		return 1_000_000
	}
	return 200_000
}
