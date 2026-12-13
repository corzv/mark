//go:build !windows

package desktop

import (
	"errors"
	"log/slog"
)

type barEvent struct {
	T    string `json:"t"`
	Text string `json:"text"`
	URL  string `json:"url"`
	H    int    `json:"h"`
}

type bar struct{}

func startBar(string, []int, *slog.Logger, func(barEvent)) (*bar, error) {
	return nil, errors.New("the bar is only supported on Windows")
}

func (*bar) Post(string, string, []string) {}
func (*bar) Busy(bool)                     {}
func (*bar) Listening(bool)                {}
func (*bar) Transcribing()                 {}
func (*bar) Heard(string)                  {}
func (*bar) Show()                         {}
func (*bar) Toggle()                       {}
func (*bar) HasHotkey() bool               { return false }
