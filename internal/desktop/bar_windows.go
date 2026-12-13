//go:build windows

package desktop

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

//go:embed bar.html
var barHTML string

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassEx   = user32.NewProc("RegisterClassExW")
	procCreateWindowEx    = user32.NewProc("CreateWindowExW")
	procDefWindowProc     = user32.NewProc("DefWindowProcW")
	procShowWindow        = user32.NewProc("ShowWindow")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procGetMessage        = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessage   = user32.NewProc("DispatchMessageW")
	procPostMessage       = user32.NewProc("PostMessageW")
	procRegisterHotKey    = user32.NewProc("RegisterHotKey")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
	procGetForeground     = user32.NewProc("GetForegroundWindow")
	procBringWindowToTop  = user32.NewProc("BringWindowToTop")
	procGetWindowThreadPI = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput = user32.NewProc("AttachThreadInput")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procMonitorFromPoint  = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	procSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetTimer          = user32.NewProc("SetTimer")
	procKillTimer         = user32.NewProc("KillTimer")
	procLoadCursor        = user32.NewProc("LoadCursorW")
	procGetCurrentThread  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	procCoInitializeEx    = windows.NewLazySystemDLL("ole32.dll").NewProc("CoInitializeEx")
	procDwmSetAttribute   = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmActivate   = 0x0006
	wmClose      = 0x0010
	wmTimer      = 0x0113
	wmHotkey     = 0x0312
	wmRun        = 0x8000 + 1 // WM_APP+1: run queued funcs
	wsPopup      = 0x80000000
	wsClipChild  = 0x02000000
	wsExTopmost  = 0x00000008
	wsExToolWin  = 0x00000080
	swHide       = 0
	swShow       = 5
	swShowNA     = 8
	swpNoMove    = 0x0002
	swpNoSize    = 0x0001
	swpNoZOrder  = 0x0004
	swpNoActive  = 0x0010
	modAlt       = 0x1
	modCtrl      = 0x2
	modShift     = 0x4
	modWin       = 0x8
	modNoRepeat  = 0x4000
	timerAutoHid = 2
	timerBlur    = 3
	barWidth     = 720 // CSS px
	barMinHeight = 60
)

var barBG = edge.COREWEBVIEW2_COLOR{A: 255, R: 0x1b, G: 0x1a, B: 0x19}

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type msgT struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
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
type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

// bar is the floating input window. All window and WebView2 calls run on its own
// locked OS thread; other goroutines hand work over with do.
type bar struct {
	log     *slog.Logger
	events  func(barEvent)
	hotkey  bool // the hotkey is registered with the window (else the caller polls)
	hwnd    uintptr
	web     *edge.Chromium
	ready   bool
	pending []string

	mu    sync.Mutex
	queue []func()

	// UI-thread state
	busy, asking, listening bool
	heightCSS               int
	last                    time.Time
}

type barEvent struct {
	T    string `json:"t"`
	Text string `json:"text"`
	URL  string `json:"url"`
	H    int    `json:"h"`
}

var theBar *bar

// startBar creates the bar on its own thread. It returns once the window exists.
func startBar(dataDir string, keys []int, log *slog.Logger, events func(barEvent)) (*bar, error) {
	if theBar != nil {
		return nil, errors.New("the bar is already running")
	}
	b := &bar{log: log, events: events, heightCSS: barMinHeight}
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := b.create(dataDir, keys); err != nil {
			errc <- err
			return
		}
		errc <- nil
		b.loop()
	}()
	if err := <-errc; err != nil {
		return nil, err
	}
	return b, nil
}

func (b *bar) create(dataDir string, keys []int) error {
	procCoInitializeEx.Call(0, 2)         // STA on this thread: WebView2 needs it where it lives
	procSetDpiAwareness.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4); fails harmlessly if already set
	theBar = b

	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	cls, _ := windows.UTF16PtrFromString("MarkBar")
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	wc := wndClassEx{WndProc: windows.NewCallback(barWndProc), Instance: inst, ClassName: cls, Cursor: windows.Handle(cursor)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("register window class: %w", err)
	}
	title, _ := windows.UTF16PtrFromString("Mark")
	hwnd, _, err := procCreateWindowEx.Call(wsExTopmost|wsExToolWin, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		wsPopup|wsClipChild, 0, 0, barWidth, barMinHeight, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return fmt.Errorf("create window: %w", err)
	}
	b.hwnd = hwnd
	// The first ShowWindow of a process obeys the show flag it was started with, and
	// Mark is started hidden: spend that call here so the bar can be shown later.
	procShowWindow.Call(hwnd, swHide)
	round := uint32(2) // DWMWCP_ROUND
	border := uint32(0x002f3234)
	procDwmSetAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)
	procDwmSetAttribute.Call(hwnd, 34, uintptr(unsafe.Pointer(&border)), 4)

	web := edge.NewChromium()
	web.DataPath = dataDir
	web.MessageCallback = b.onMessage
	if !web.Embed(hwnd) {
		return errors.New("WebView2 is not available (install the Evergreen runtime)")
	}
	b.web = web
	if c := web.GetController(); c != nil {
		if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
			_ = c2.PutDefaultBackgroundColor(barBG)
		}
	}
	if s, err := web.GetSettings(); err == nil {
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutIsZoomControlEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
	}
	web.Resize()
	web.NavigateToString(barHTML)

	if mods, vk, ok := hotkeyMods(keys); ok {
		if r, _, err := procRegisterHotKey.Call(hwnd, 1, mods|modNoRepeat, vk); r != 0 {
			b.hotkey = true
		} else {
			b.log.Warn("hotkey taken by another app; falling back to polling", "err", err)
		}
	}
	return nil
}

func (b *bar) loop() {
	var m msgT
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func barWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	b := theBar
	if b == nil || b.hwnd != hwnd {
		r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case wmRun:
		b.mu.Lock()
		q := b.queue
		b.queue = nil
		b.mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	case wmHotkey:
		go b.events(barEvent{T: "hotkey"})
		return 0
	case wmSize:
		if b.web != nil {
			b.web.Resize()
		}
	case wmMove:
		if b.web != nil {
			_ = b.web.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		if wp&0xffff == 0 { // WA_INACTIVE
			// Taking the focus from another app can bounce activation for a moment;
			// hide only if the bar is still in the background a little later.
			procSetTimer.Call(hwnd, timerBlur, 250, 0)
		} else if b.web != nil {
			b.web.Focus()
		}
	case wmTimer:
		if wp == timerBlur {
			procKillTimer.Call(hwnd, timerBlur)
			if b.idle() && !b.focused() {
				b.hide()
			}
		}
		if wp == timerAutoHid {
			procKillTimer.Call(hwnd, timerAutoHid)
			if b.idle() && !b.focused() {
				b.hide()
			} else if !b.focused() {
				b.armAutoHide()
			}
		}
		return 0
	case wmClose:
		b.hide() // never destroyed: it lives as long as Mark
		return 0
	case wmDestroy:
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

// do runs f on the window's thread.
func (b *bar) do(f func()) {
	b.mu.Lock()
	b.queue = append(b.queue, f)
	b.mu.Unlock()
	procPostMessage.Call(b.hwnd, wmRun, 0, 0)
}

// js evaluates script in the page once it has loaded. UI thread only.
func (b *bar) js(script string) {
	if !b.ready {
		b.pending = append(b.pending, script)
		return
	}
	b.web.Eval(script)
}

func (b *bar) onMessage(raw string) {
	var ev barEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return
	}
	b.log.Debug("bar event", "t", ev.T, "h", ev.H)
	switch ev.T {
	case "ready":
		b.ready = true
		for _, s := range b.pending {
			b.web.Eval(s)
		}
		b.pending = nil
	case "size":
		b.heightCSS = max(ev.H, barMinHeight)
		b.resize()
	case "hide":
		b.hide()
	case "send":
		b.asking = false
		b.last = time.Now()
		go b.events(ev)
	default:
		go b.events(ev)
	}
}

func (b *bar) idle() bool    { return !b.busy && !b.asking && !b.listening }
func (b *bar) visible() bool { r, _, _ := procIsWindowVisible.Call(b.hwnd); return r != 0 }
func (b *bar) focused() bool { r, _, _ := procGetForeground.Call(); return r == b.hwnd }

func (b *bar) scale() float64 {
	if dpi, _, _ := procGetDpiForWindow.Call(b.hwnd); dpi != 0 {
		return float64(dpi) / 96
	}
	return 1
}

func (b *bar) workArea() rect {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&p))), 2) // nearest
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	return mi.Work
}

// place centers the bar on the monitor under the mouse, in its upper third.
func (b *bar) place() {
	wa := b.workArea()
	s := b.scale()
	w := int32(barWidth * s)
	x := wa.Left + (wa.Right-wa.Left-w)/2
	y := wa.Top + (wa.Bottom-wa.Top)*26/100
	procSetWindowPos.Call(b.hwnd, ^uintptr(0) /* HWND_TOPMOST */, uintptr(x), uintptr(y), uintptr(w), uintptr(b.height()), swpNoActive)
}

func (b *bar) height() int32 {
	wa := b.workArea()
	h := int32(float64(b.heightCSS) * b.scale())
	if maxH := (wa.Bottom - wa.Top) * 65 / 100; h > maxH {
		h = maxH
	}
	return h
}

func (b *bar) resize() {
	s := b.scale()
	procSetWindowPos.Call(b.hwnd, 0, 0, 0, uintptr(int32(barWidth*s)), uintptr(b.height()), swpNoMove|swpNoZOrder|swpNoActive)
}

// show brings the bar up; with focus it takes the keyboard.
func (b *bar) show(focus bool) {
	if !b.visible() {
		if !b.last.IsZero() && time.Since(b.last) > 15*time.Minute && b.idle() {
			b.js("mark.clear()")
			b.heightCSS = barMinHeight
		}
		b.place()
		_ = b.web.Show()
		b.web.Resize()
		if focus {
			procShowWindow.Call(b.hwnd, swShow)
		} else {
			procShowWindow.Call(b.hwnd, swShowNA)
		}
	}
	if focus {
		b.foreground()
		b.web.Focus()
		b.js("mark.focus()")
	} else {
		b.armAutoHide()
	}
}

func (b *bar) hide() {
	procKillTimer.Call(b.hwnd, timerAutoHid)
	procShowWindow.Call(b.hwnd, swHide)
}

func (b *bar) toggle() {
	if b.visible() && b.focused() {
		b.hide()
		return
	}
	b.show(true)
}

func (b *bar) armAutoHide() { procSetTimer.Call(b.hwnd, timerAutoHid, 30_000, 0) }

// foreground takes the keyboard focus from whatever app has it. Windows only lets
// a process do that in some cases; joining the foreground thread's input covers
// the rest.
func (b *bar) foreground() {
	fg, _, _ := procGetForeground.Call()
	cur, _, _ := procGetCurrentThread.Call()
	fgThread, _, _ := procGetWindowThreadPI.Call(fg, 0)
	if fgThread != 0 && fgThread != cur {
		procAttachThreadInput.Call(cur, fgThread, 1)
		defer procAttachThreadInput.Call(cur, fgThread, 0)
	}
	procBringWindowToTop.Call(b.hwnd)
	procSetForeground.Call(b.hwnd)
}

// Thread-safe API used by Desktop.

func (b *bar) Post(kind, text string, options []string) {
	data, _ := json.Marshal([]any{kind, text, options})
	b.do(func() {
		b.last = time.Now()
		if kind == "ask" {
			b.asking = true
		}
		b.js("mark.post(..." + string(data) + ")")
		b.show(kind == "ask" && !b.visible())
	})
}

func (b *bar) Busy(on bool) {
	b.do(func() {
		b.busy = on
		b.js(fmt.Sprintf("mark.busy(%t)", on))
		if !on && !b.focused() {
			b.armAutoHide()
		}
	})
}

func (b *bar) Listening(on bool) {
	b.do(func() {
		b.listening = on
		b.js(fmt.Sprintf("mark.listening(%t)", on))
	})
}

func (b *bar) Transcribing() { b.do(func() { b.js("mark.transcribing()") }) }

func (b *bar) Heard(text string) {
	data, _ := json.Marshal(text)
	b.do(func() { b.last = time.Now(); b.js("mark.heard(" + string(data) + ")") })
}

func (b *bar) Show()           { b.do(func() { b.show(true) }) }
func (b *bar) Toggle()         { b.do(b.toggle) }
func (b *bar) HasHotkey() bool { return b.hotkey }

// hotkeyMods turns virtual-key codes into RegisterHotKey modifiers and one key.
func hotkeyMods(keys []int) (mods, vk uintptr, ok bool) {
	for _, k := range keys {
		switch k {
		case 0x11:
			mods |= modCtrl
		case 0x12:
			mods |= modAlt
		case 0x10:
			mods |= modShift
		case 0x5B:
			mods |= modWin
		default:
			if vk != 0 {
				return 0, 0, false
			}
			vk = uintptr(k)
		}
	}
	return mods, vk, vk != 0
}
