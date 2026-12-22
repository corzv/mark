//go:build windows

package console

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	procLoadImage        = user32.NewProc("LoadImageW")
	procGetSysMetricsDpi = user32.NewProc("GetSystemMetricsForDpi")
	procGetDpiForWindow  = user32.NewProc("GetDpiForWindow")
	procSendMessage      = user32.NewProc("SendMessageW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procExtractIconEx    = windows.NewLazySystemDLL("shell32.dll").NewProc("ExtractIconExW")
)

const (
	wmDestroy = 0x0002
	wmSize    = 0x0005
	wmMove    = 0x0003
	wmTimer   = 0x0113
	wmMinMax  = 0x0024
	wmDPI     = 0x02E0
	wmSetIcon = 0x0080

	// Smallest window the layout is built for, in 96-dpi pixels.
	minWidth, minHeight = 1024, 660
	className           = "MarkConsole"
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
	downAt  time.Time // since when Mark does not answer
}

var theWindow *window

// icon is the app icon (brand/mark-icon.png), shown while Mark starts.
//
//go:embed icon.png
var icon []byte

var waitingHTML = `<!doctype html><html><body style="margin:0;height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;background:#19181a;color:#fcfcfa;font:13px 'Cascadia Mono',Consolas,monospace">
<style>@keyframes glow{50%{opacity:.55}}</style>
<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(icon) + `" width="96" height="96" alt="Mark" style="image-rendering:pixelated;animation:glow 1.6s ease-in-out infinite">
<div style="margin-top:22px;letter-spacing:.04em">Starting Mark…</div>
<div style="margin-top:8px;font-size:11.5px;color:#8a857c">Closing this window turns it off</div></body></html>`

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
	if !cfg.Desktop.KeepRunning {
		go startMark(cfg)
	}
	if err := w.create(); err != nil {
		return err
	}
	var m msgT
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			if !cfg.Desktop.KeepRunning {
				stopMark(cfg) // the window is gone already; this frees the memory
			}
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
	bg, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(0x001a1819)
	wc := wndClassEx{WndProc: windows.NewCallback(wndProc), Instance: inst, ClassName: cls, Cursor: windows.Handle(cursor), Background: windows.Handle(bg),
		Icon: appIcon(inst, 11, 96), IconSm: appIcon(inst, 49, 96)}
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
	w.setIcons()
	dark := uint32(1)
	caption := uint32(0x00221f22) // #221f22, the page's title bar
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
			_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 0x19, G: 0x18, B: 0x1a})
		}
	}
	// "Paste" in the terminal's menu reads the clipboard: the page is Mark's own,
	// so WebView2 needs no question about it.
	web.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	if s, err := web.GetSettings(); err == nil {
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutIsZoomControlEnabled(false) // Ctrl+wheel sizes the terminal's type, not the page
	}
	// The page asks the window to open files in their app: the window is in
	// front, so the app it starts comes to the front (Mark's background process
	// can't bring it there).
	web.MessageCallback = func(msg string) {
		var m struct {
			Open   *ui.Target `json:"open"`
			Reveal string     `json:"reveal"`
		}
		if json.Unmarshal([]byte(msg), &m) != nil {
			return
		}
		if m.Reveal != "" {
			if p, err := ui.RevealablePath(m.Reveal); err == nil {
				_ = ui.Reveal(p)
			}
			return
		}
		if m.Open != nil {
			_ = ui.OpenTarget(w.cfg.DataDir, *m.Open)
		}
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
	if url != "" {
		w.downAt = time.Time{}
	} else if w.current != "" {
		// Mark is restarting: it comes back at the same address, and the page,
		// with what is open and half typed in it, waits.
		if w.downAt.IsZero() {
			w.downAt = time.Now()
		}
		if time.Since(w.downAt) < time.Minute {
			return
		}
	}
	if w.started && url == w.current {
		return
	}
	w.started, w.current = true, url
	if url == "" {
		page := waitingHTML
		if w.cfg.Desktop.KeepRunning {
			page = strings.Replace(page, "Closing this window turns it off", "", 1)
		}
		w.web.NavigateToString(page)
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
		case wmMinMax:
			dpi := windowDPI(hwnd)
			// MINMAXINFO: ptReserved, ptMaxSize, ptMaxPosition, ptMinTrackSize, ptMaxTrackSize.
			mm := (*[10]int32)(ptr(lp))
			mm[6], mm[7] = int32(minWidth*dpi/96), int32(minHeight*dpi/96)
			return 0
		case wmDPI:
			// Moving to a monitor with another scale: take the size Windows suggests.
			r := (*rect)(ptr(lp))
			procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x0014) // NOZORDER|NOACTIVATE
			w.setIcons()
			return 0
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

func windowDPI(hwnd uintptr) int {
	if d, _, _ := procGetDpiForWindow.Call(hwnd); d != 0 {
		return int(d)
	}
	return 96
}

// appIcon loads the icon embedded in the executable (cmd/mark*/rsrc_windows_amd64.syso)
// at the system size for metric (SM_CXICON 11, SM_CXSMICON 49) and dpi. It falls
// back to the first icon in the executable, and to none.
func appIcon(inst windows.Handle, metric, dpi int) windows.Handle {
	size, _, _ := procGetSysMetricsDpi.Call(uintptr(metric), uintptr(dpi))
	name, _ := windows.UTF16PtrFromString("APP")
	if h, _, _ := procLoadImage.Call(uintptr(inst), uintptr(unsafe.Pointer(name)), 1, size, size, 0); h != 0 {
		return windows.Handle(h)
	}
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	p, _ := windows.UTF16PtrFromString(exe)
	var large, small windows.Handle
	procExtractIconEx.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if metric == 49 {
		return small
	}
	return large
}

// setIcons gives the window icons sized for its monitor, for the title bar,
// the taskbar and Alt+Tab.
func (w *window) setIcons() {
	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	dpi := windowDPI(w.hwnd)
	if h := appIcon(inst, 11, dpi); h != 0 {
		procSendMessage.Call(w.hwnd, wmSetIcon, 1, uintptr(h))
	}
	if h := appIcon(inst, 49, dpi); h != 0 {
		procSendMessage.Call(w.hwnd, wmSetIcon, 0, uintptr(h))
	}
}

// ptr turns a message's LPARAM back into the pointer Windows passed in it.
func ptr(lp uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&lp)) }
