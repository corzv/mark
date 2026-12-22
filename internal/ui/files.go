package ui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// mediaTypes are what the window previews. Nothing here runs on Mark's page: an
// HTML file served from its origin could type into the terminals.
var mediaTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif",
	".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml", ".pdf": "application/pdf",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/mp4", ".mkv": "video/x-matroska",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".aac": "audio/aac",
}

// fsRaw serves a file for the preview.
func (s *Server) fsRaw(w http.ResponseWriter, r *http.Request) {
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ct := mediaTypes[strings.ToLower(filepath.Ext(p))]
	if ct == "" {
		http.Error(w, "no preview for this kind of file", http.StatusUnsupportedMediaType)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.Error(w, "is a folder", http.StatusBadRequest)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	if ct == "image/svg+xml" { // a drawing can carry scripts
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	}
	http.ServeContent(w, r, "", st.ModTime(), f)
}

const maxDrop = 64 << 20

var badName = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

// fsDrop keeps a file dropped on a terminal (the page only gets its contents,
// not where it is) and answers where, to write the path there.
func (s *Server) fsDrop(w http.ResponseWriter, r *http.Request) {
	name := strings.Trim(badName.ReplaceAllString(filepath.Base(r.URL.Query().Get("name")), "_"), " .")
	if name == "" {
		name = "file"
	}
	all := filepath.Join(s.dataDir, "run", "dropped")
	if old, err := os.ReadDir(all); err == nil { // copies older than a week go
		for _, d := range old {
			if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
				_ = os.RemoveAll(filepath.Join(all, d.Name()))
			}
		}
	}
	dir := filepath.Join(all, strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	p := filepath.Join(dir, name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxDrop))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		http.Error(w, "could not keep the file: "+err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"path": p}, nil)
}

// GrepHit is a line that holds the text searched for.
type GrepHit struct {
	Path string `json:"path"`
	Rel  string `json:"rel"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Text string `json:"text"`
}

const maxHits = 400

// fsGrep searches the text of the files under root: with ripgrep when the PC
// has it, else by itself. Upper case in the query makes case count.
func (s *Server) fsGrep(w http.ResponseWriter, r *http.Request) {
	root, err := cleanPath(r.URL.Query().Get("root"))
	q := r.URL.Query().Get("q")
	if err != nil || q == "" || len(q) > 1000 {
		http.Error(w, "nothing to search", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var hits []GrepHit
	if rg, err := exec.LookPath("rg"); err == nil {
		hits = grepRg(ctx, rg, root, q)
	} else {
		hits = grepWalk(ctx, root, q)
	}
	for i := range hits {
		if rel, err := filepath.Rel(root, hits[i].Path); err == nil {
			hits[i].Rel = filepath.ToSlash(rel)
		}
	}
	writeJSON(w, map[string]any{"root": root, "hits": append([]GrepHit{}, hits...), "truncated": len(hits) >= maxHits || ctx.Err() != nil}, nil)
}

func grepRg(ctx context.Context, rg, root, q string) (hits []GrepHit) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(ctx, rg, "--json", "--fixed-strings", "--smart-case", "--max-count=50", "--max-filesize=4M", "--max-columns=4000", "--", q, root)
	hideWindow(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() && len(hits) < maxHits {
		var ev struct {
			Type string
			Data struct {
				Path       struct{ Text string }
				Lines      struct{ Text string }
				LineNumber int `json:"line_number"`
				Submatches []struct{ Start int }
			}
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "match" || len(ev.Data.Submatches) == 0 {
			continue
		}
		hits = append(hits, hitAt(ev.Data.Path.Text, ev.Data.Lines.Text, ev.Data.LineNumber, ev.Data.Submatches[0].Start))
	}
	stop()
	_ = cmd.Wait()
	return hits
}

// hitAt is a match at byte at of line, cut to what fits in the list.
func hitAt(path, line string, n, at int) GrepHit {
	at = min(at, len(line))
	col := utf8.RuneCountInString(line[:at]) + 1
	from := 0
	if at > 60 {
		from = at - 40
		for from < at && !utf8.RuneStart(line[from]) {
			from++
		}
	}
	return GrepHit{Path: path, Line: n, Col: col, Text: truncate(strings.TrimSpace(strings.ToValidUTF8(line[from:], "")), 240)}
}

func grepWalk(ctx context.Context, root, q string) (hits []GrepHit) {
	fold := q == strings.ToLower(q)
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if ctx.Err() != nil || len(hits) >= maxHits {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > 4<<20 || !info.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
			return nil
		}
		for i, line := range strings.Split(string(b), "\n") {
			hay := line
			if fold {
				hay = strings.ToLower(line)
			}
			if at := strings.Index(hay, q); at >= 0 {
				if hits = append(hits, hitAt(p, line, i+1, at)); len(hits) >= maxHits {
					break
				}
			}
		}
		return nil
	})
	return hits
}
