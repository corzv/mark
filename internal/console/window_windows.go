//go:build windows

package console

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"mark/internal/config"
	"mark/internal/ui"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procGetMessage       = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessage  = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procSetTimer         = user32.NewProc("SetTimer")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procFindWindow       = user32.NewProc("FindWindowW")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procIsIconic         = user32.NewProc("IsIconic")
	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
	procSetDpiAwareness  = user32.NewProc("SetProcessDpiAwarenessContext")
	procSystemParamsInfo = user32.NewProc("SystemParametersInfoW")
	procCoInitializeEx   = windows.NewLazySystemDLL("ole32.dll").NewProc("CoInitializeEx")
	procDwmSetAttribute  = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	procCreateMutex      = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateMutexW")
)

const (
	wmDestroy = 0x0002
	wmSize    = 0x0005
	wmMove    = 0x0003
	wmTimer   = 0x0113
	className = "MarkConsole"
)

type rect struct{ Left, Top, Right, Bottom int32 }
type msgT struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}
type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type window struct {
	cfg     *config.Config
	hwnd    uintptr
	web     *edge.Chromium
	current string // the URL being shown, "" while waiting for Mark
	started bool
}

var theWindow *window

const waitingHTML = `<!doctype html><html><body style="margin:0;height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:14px;background:#0b0b0c;color:#8b8b94;font:13px 'Cascadia Mono',Consolas,monospace">
<pre style="color:#ededef;font-size:14px;line-height:1">╔╦╗╔═╗╦═╗╦╔═
║║║╠═╣╠╦╝╠╩╗
╩ ╩╩ ╩╩╚═╩ ╩</pre><div>Esperando a que Mark arranque…</div><div style="color:#6b6b74">Esta ventana se conecta sola en cuanto esté listo.</div></body></html>`

// RunWindow opens Mark's window and blocks until it is closed. A second call
// brings the open window to the front instead.
func RunWindow(cfg *config.Config) error {
	name, _ := windows.UTF16PtrFromString(`Local\MarkConsole`)
	if _, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(name))); errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		cls, _ := windows.UTF16PtrFromString(className)
		if h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(cls)), 0); h != 0 {
			if r, _, _ := procIsIconic.Call(h); r != 0 {
				procShowWindow.Call(h, 9) // SW_RESTORE
			}
			procSetForeground.Call(h)
		}
		return nil
	}
	runtime.LockOSThread()
	procCoInitializeEx.Call(0, 2)
	procSetDpiAwareness.Call(^uintptr(3)) // per-monitor v2

	w := &window{cfg: cfg}
	theWindow = w
	if err := w.create(); err != nil {
		return err
	}
	var m msgT
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (w *window) create() error {
	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	cls, _ := windows.UTF16PtrFromString(className)
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	bg, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(0x000c0b0b)
	wc := wndClassEx{WndProc: windows.NewCallback(wndProc), Instance: inst, ClassName: cls, Cursor: windows.Handle(cursor), Background: windows.Handle(bg)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("register window class: %w", err)
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}
	var wa rect
	procSystemParamsInfo.Call(0x0030, 0, uintptr(unsafe.Pointer(&wa)), 0) // SPI_GETWORKAREA
	width := min(int32(1440*int(dpi)/96), (wa.Right-wa.Left)*94/100)
	height := min(int32(920*int(dpi)/96), (wa.Bottom-wa.Top)*92/100)
	x := wa.Left + (wa.Right-wa.Left-width)/2
	y := wa.Top + (wa.Bottom-wa.Top-height)/2
	title, _ := windows.UTF16PtrFromString("Mark")
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0x00CF0000, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, uintptr(inst), 0) // WS_OVERLAPPEDWINDOW
	if hwnd == 0 {
		return fmt.Errorf("create window: %w", err)
	}
	w.hwnd = hwnd
	dark := uint32(1)
	caption := uint32(0x00100e0e) // #0e0e10, the page's title bar
	procDwmSetAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	procDwmSetAttribute.Call(hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
	procDwmSetAttribute.Call(hwnd, 34, uintptr(unsafe.Pointer(&caption)), 4)
	// Mark's supervisor starts this hidden; the first ShowWindow obeys that flag.
	procShowWindow.Call(hwnd, 0)
	procShowWindow.Call(hwnd, 5)
	procSetForeground.Call(hwnd)

	home, _ := os.UserHomeDir()
	web := edge.NewChromium()
	web.DataPath = filepath.Join(home, ".mark", "webview-console")
	if !web.Embed(hwnd) {
		return errors.New("WebView2 is not available")
	}
	w.web = web
	if c := web.GetController(); c != nil {
		if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
			_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 0x0b, G: 0x0b, B: 0x0c})
		}
	}
	if s, err := web.GetSettings(); err == nil {
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutAreDefaultContextMenusEnabled(false)
	}
	web.Resize()
	w.connect()
	procSetTimer.Call(hwnd, 1, 3000, 0)
	return nil
}

// connect shows Mark's page if Mark is up, or the waiting page. When Mark restarts
// (new port and token) it follows it.
func (w *window) connect() {
	info, err := ui.ReadInfo(w.cfg.DataDir)
	url := ""
	if err == nil && processAlive(info.PID) && reachable(info.URL) {
		url = info.URL + "/?t=" + info.Token
	}
	if w.started && url == w.current {
		return
	}
	w.started, w.current = true, url
	if url == "" {
		w.web.NavigateToString(waitingHTML)
		return
	}
	w.web.Navigate(url)
}

func reachable(url string) bool {
	c := http.Client{Timeout: 800 * time.Millisecond}
	resp, err := c.Get(url + "/api/state")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true // 401 is fine: the server is up
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := theWindow
	if w != nil && w.hwnd == hwnd {
		switch msg {
		case wmSize:
			if w.web != nil {
				w.web.Resize()
			}
		case wmMove:
			if w.web != nil {
				_ = w.web.NotifyParentWindowPositionChanged()
			}
		case wmTimer:
			if w.web != nil {
				w.connect()
			}
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}
