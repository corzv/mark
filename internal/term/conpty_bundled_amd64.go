//go:build windows && amd64

package term

import _ "embed"

// The console Windows ships re-draws what programs print and drops what it does
// not know: bracketed paste (a pasted message reaches Claude Code as separate
// lines, each with its Enter), the kitty keyboard (Shift+Enter is Enter),
// synchronized output, progress, notifications. Windows Terminal, VS Code and
// Warp ship Microsoft's newer one for that reason, and so does Mark.

//go:embed conpty/conpty.dll
var conptyDLL []byte

//go:embed conpty/OpenConsole.exe
var openConsoleEXE []byte

const conptyVersion = "1.25.261218001"
