// Command server serves Mark's window with real terminals and nothing else (no
// WhatsApp, no Claude account, throwaway data), for web/test to drive it in a
// browser. It prints the address to open, and stops when its stdin closes.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mark/internal/bridge"
	"mark/internal/store"
	"mark/internal/term"
	"mark/internal/ui"
)

type noBridge struct{}

var errOff = errors.New("not in the test server")

func (noBridge) Snapshot() bridge.Snapshot          { return bridge.Snapshot{} }
func (noBridge) Resolve(string) bool                { return false }
func (noBridge) HandleBar(string)                   {}
func (noBridge) StopTask() bool                     { return false }
func (noBridge) AddNote(string) (store.Note, error) { return store.Note{}, errOff }
func (noBridge) Kill(string)                        {}
func (noBridge) Command(string) []string            { return nil }
func (noBridge) Team() (bridge.TeamView, error) {
	return bridge.TeamView{People: []bridge.PersonView{}}, nil
}
func (noBridge) SavePerson(_, _, _ string) (store.Person, error)     { return store.Person{}, errOff }
func (noBridge) SetGrants(string, []string, string) error            { return errOff }
func (noBridge) SetGitHub(string, string) error                      { return errOff }
func (noBridge) SendOnboarding(string, bool, string) (string, error) { return "", errOff }
func (noBridge) Avatar(string) (string, error)                       { return "", errOff }

func main() {
	if os.Getenv("MARK_TEST_ASKER") != "" {
		term.ServeAsker(os.Stdin, os.Stdout)
		return
	}
	if d := os.Getenv("MARK_TEST_HOST"); d != "" { // the consoles' own process
		_ = term.Serve(context.Background(), d, slog.New(slog.DiscardHandler))
		return
	}
	dir := os.Getenv("MARK_TEST_DATA") // kept from one run to the next
	keep := dir != ""
	if !keep {
		var err error
		if dir, err = os.MkdirTemp("", "mark-ui-test-"); err != nil {
			panic(err)
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	st, err := store.Open(filepath.Join(dir, "mark.db"))
	if err != nil {
		panic(err)
	}
	if c, err := os.UserCacheDir(); err == nil {
		term.ConsoleDir = filepath.Join(c, "mark-test")
	}
	m := term.NewManager(dir, os.Getenv("MARK_TEST_SHELL"), log)
	m.Asker = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "MARK_TEST_ASKER=1")
		return cmd
	}
	if len(os.Args) > 1 {
		m.StartDir = os.Args[1]
	}
	if keep {
		m.Host = func(d string) error {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "MARK_TEST_HOST="+d)
			return term.StartHost(cmd)
		}
		m.Reattach()
	}
	// What the page asks to open is printed, not opened.
	record := func(target string) error { fmt.Println("OPEN " + target); return nil }
	s := &ui.Server{Bridge: noBridge{}, Store: st, Terms: m, Log: log, Build: os.Getenv("MARK_TEST_BUILD"), Open: record, OpenLocal: record,
		OpenApp: func(argv []string) error { return record(strings.Join(argv, " | ")) }}
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx, dir); err != nil {
		panic(err)
	}
	info, err := ui.ReadInfo(dir)
	if err != nil {
		panic(err)
	}
	fmt.Println("URL " + info.URL + "/?t=" + info.Token)
	_, _ = io.Copy(io.Discard, os.Stdin)
	m.CloseAll()
	cancel()
	st.Close()
	if !keep {
		_ = os.RemoveAll(dir)
	}
}
