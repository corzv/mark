//go:build !windows

package main

func singleInstance() error       { return nil }
func launchedByDoubleClick() bool { return false }
func showConsole(bool)            {}
func openWindowApp(string) bool   { return false }
