//go:build windows && !amd64

package term

// No console of Mark's own for this architecture: the one in Windows is used.
var conptyDLL, openConsoleEXE []byte

const conptyVersion = ""
