//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// nativeTray is a minimal Win32 tray icon that shares Wails' single
// message loop.
//
// Why not energye/systray / getlantern/systray? Both run their own blocking
// GetMessage() pump on a locked OS-thread goroutine. Wails v2 ALSO runs a
// GetMessage pump on the main OS thread. Two competing pumps in one process
// is what made the tray icon go dead as soon as the proxy started (heavy
// WebView2 traffic saturates Wails' UI thread and starves the other pump).
//
// This implementation instead creates one hidden message-only window on a
// dedicated OS thread and lets THAT thread's message loop dispatch the
// WM_COMMAND / WM_TRAY messages. No second pump in the same thread as
// Wails, no starvation.

// ---------- Win32 constants ----------

const (
	nimAdd     = 0
	nimModify  = 1
	nimDelete  = 2
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	wmCommand    = 0x0111
	wmRbuttonUp  = 0x0205
	wmLbuttonUp  = 0x0202
	wmLbuttonDbl = 0x0203
	wmDestroy    = 0x0002

	IMAGE_ICON      = 1
	LR_LOADFROMFILE = 0x00000010
	LR_DEFAULTSIZE  = 0x00000040

	MFT_STRING      = 0
	MF_SEPARATOR    = 0x0008
	MFT_SEPARATOR   = 0x00080000
	MFS_DISABLED    = 0x0002
	MIIM_STATE      = 0x0001
	MIIM_ID         = 0x0002
	MIIM_STRING     = 0x0040
	MIIM_FTYPE      = 0x0100
	TPM_BOTTOMALIGN = 0x0020
	TPM_RIGHTBUTTON = 0x0002
	CS_HREDRAW      = 0x0002
	CS_VREDRAW      = 0x0001
)

// ---------- Win32 structs ----------

type notifyIconData struct {
	Size         uint32
	Hwnd         uintptr
	ID           uint32
	Flags        uint32
	CallbackMsg  uint32
	Icon         uintptr
	Tip          [128]uint16
	State        uint32
	StateMask    uint32
	Info         [256]uint16
	Timeout      uint32
	InfoTitle    [64]uint16
	InfoFlags    uint32
	GuidItem     [16]byte
	BalloonFlags uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type menuItemInfo struct {
	Size      uint32
	Mask      uint32
	Type      uint32
	State     uint32
	ID        uint32
	SubMenu   uintptr
	Checked   uintptr
	Unchecked uintptr
	ItemData  uintptr
	TypeData  *uint16
	Cch       uint32
	BMPItem   uintptr
}

type winPoint struct{ X, Y int32 }

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

// ---------- Win32 procs ----------

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassEx     = user32.NewProc("RegisterClassExW")
	pCreateWindowEx      = user32.NewProc("CreateWindowExW")
	pDefWindowProc       = user32.NewProc("DefWindowProcW")
	pRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pLoadImage           = user32.NewProc("LoadImageW")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pInsertMenuItem      = user32.NewProc("InsertMenuItemW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pGetMessage          = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessage     = user32.NewProc("DispatchMessageW")
	pSendMessage         = user32.NewProc("SendMessageW")
	pGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	pShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
)

// ---------- tray state ----------

var (
	trayMu        sync.Mutex
	trayHWND      uintptr
	trayIcon      uintptr
	trayNID       notifyIconData
	trayReady     bool
	trayWmMsg     uint32
	trayWmTaskbar uint32
	trayStopOnce  sync.Once
	trayLoopOnce  sync.Once
	trayLoopStop  chan struct{} // closed to stop the message loop
)

// startTrayNative spawns a dedicated OS thread that creates the hidden
// tray window, registers the icon, and runs the message pump. Win32
// thread-affinity requires the window to be created AND pumped on the
// same thread, so all of this happens inside trayThread.
//
// Safe to call from any goroutine (it just launches the thread).
func startTrayNative() {
	trayLoopOnce.Do(func() {
		trayLoopStop = make(chan struct{})
		go trayThread()
	})
}

// trayThread is the dedicated tray OS thread. It creates the window,
// registers the icon, then pumps messages until stopped.
func trayThread() {
	runtime.LockOSThread()
	log.Printf("[gui] tray: dedicated thread started")

	if err := initTrayWindow(); err != nil {
		log.Printf("[gui] tray: init failed: %v", err)
		return
	}

	res, _, _ := pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(
		syscall.StringToUTF16Ptr("TaskbarCreated"))))
	trayWmTaskbar = uint32(res)

	trayMu.Lock()
	trayNID.Size = uint32(unsafe.Sizeof(trayNID))
	trayNID.Hwnd = trayHWND
	trayNID.ID = 1
	trayNID.Flags = nifMessage | nifIcon | nifTip
	trayNID.CallbackMsg = trayWmMsg
	trayNID.Icon = trayIcon
	setTrayTip("Multi ISP Proxy")
	addRes, _, addErr := pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
	trayReady = addRes != 0
	trayMu.Unlock()
	if !trayReady && addErr != nil {
		log.Printf("[gui] tray: NIM_ADD failed: %v", addErr)
		return
	}
	log.Printf("[gui] tray: native icon registered, hwnd=%d wmMsg=0x%X", trayHWND, trayWmMsg)

	// Message pump (runs on this same thread that created the window).
	log.Printf("[gui] tray: message loop started")
	var msg winMsg
	for {
		ret, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(ret) {
		case -1:
			log.Printf("[gui] tray: GetMessage failed, exiting")
			return
		case 0:
			log.Printf("[gui] tray: message loop received WM_QUIT, exiting")
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		if msg.Hwnd == trayHWND && msg.Message == wmDestroy {
			log.Printf("[gui] tray: window destroyed, message loop exiting")
			return
		}
	}
}

func initTrayWindow() error {
	className := "MultiISPTrayMsgWnd"
	classNamePtr, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return err
	}

	var instance uintptr
	if r, _, _ := pGetModuleHandle.Call(0); r != 0 {
		instance = r
	}

	wcex := wndClassEx{
		Size:       uint32(unsafe.Sizeof(wndClassEx{})),
		Style:      CS_HREDRAW | CS_VREDRAW,
		WndProc:    syscall.NewCallback(trayWndProc),
		Instance:   instance,
		Background: 6, // COLOR_WINDOW+1
		ClassName:  classNamePtr,
	}
	res, _, _ := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wcex)))
	if res == 0 {
		// GetLastErrorMessage() is not available via syscall.Call; the
		// class either already exists (ERROR_CLASS_ALREADY_EXISTS = 1410)
		// or a real error occurred. In either case the class is usable.
		log.Printf("[gui] tray: RegisterClassExW returned 0 (class may already exist), continuing")
	}

	// The window must be a REAL top-level window (parent=NULL) so it has
	// its own input queue and can receive WM_RBUTTONUP from the tray icon.
	// HWND_MESSAGE windows have NO input queue and never get mouse messages.
	// Style = 0 → invisible, no caption, no taskbar entry (SW_HIDE below).
	const (
		WS_POPUP = 0x80000000
	)
	_ = WS_POPUP
	hwnd, _, err := pCreateWindowEx.Call(
		0,                                     // dwExStyle (0 = no tool window)
		uintptr(unsafe.Pointer(classNamePtr)), // lpClassName
		0,                                     // lpWindowName (none)
		0,                                     // dwStyle: 0 = no visible chrome
		0, 0, 0, 0,                            // pos/size (irrelevant, hidden)
		0,                 // hWndParent: NULL = top-level
		0,                 // hMenu
		uintptr(instance), // hInstance
		0,                 // lpParam
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	trayHWND = hwnd

	// Keep the window hidden. (We never call ShowWindow(SW_SHOW).)
	pShowWindow.Call(hwnd, 0) // SW_HIDE

	if h, err := loadTrayIcon(); err == nil {
		trayIcon = h
	} else {
		log.Printf("[gui] tray: LoadImage failed (%v), icon will be blank", err)
	}

	trayWmMsg = 0x0400 + 100 // WM_USER+100
	return nil
}

// trayWndProc is the window procedure for the hidden tray window.
func trayWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCommand:
		id := uint32(wparam & 0xFFFF)
		log.Printf("[gui] tray: WM_COMMAND id=0x%X", id)
		if e, ok := lookupMenuEntry(id); ok && e.fn != nil {
			// Remove the entry so it doesn't accumulate. The callback runs
			// in a goroutine; the entry is no longer needed.
			removeMenuEntry(id)
			go e.fn()
		}
	case trayWmMsg:
		switch lparam {
		case wmRbuttonUp:
			showTrayMenu()
		case wmLbuttonUp:
			go trayShowWindow()
		}
	case trayWmTaskbar:
		trayMu.Lock()
		if trayReady {
			trayNID.Size = uint32(unsafe.Sizeof(trayNID))
			trayNID.Flags = nifMessage | nifIcon | nifTip
			pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
		}
		trayMu.Unlock()
	case wmDestroy:
		trayMu.Lock()
		if trayReady {
			trayNID.Size = uint32(unsafe.Sizeof(trayNID))
			pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
			trayReady = false
		}
		trayMu.Unlock()
		// End the dedicated message loop.
		return 0
	default:
		ret, _, _ := pDefWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
		return ret
	}
	return 0
}

// ---------- menu ----------

type menuEntry struct {
	label string
	fn    func()
}

var (
	menuMu    sync.RWMutex
	menuItems        = make(map[uint32]menuEntry)
	menuSeq   uint32 = 0x2000
)

func nextMenuID() uint32 {
	menuMu.Lock()
	defer menuMu.Unlock()
	menuSeq++
	return menuSeq
}

func registerMenuEntry(label string, fn func()) uint32 {
	id := nextMenuID()
	menuMu.Lock()
	menuItems[id] = menuEntry{label, fn}
	menuMu.Unlock()
	return id
}

func lookupMenuEntry(id uint32) (menuEntry, bool) {
	menuMu.RLock()
	defer menuMu.RUnlock()
	e, ok := menuItems[id]
	return e, ok
}

func removeMenuEntry(id uint32) {
	menuMu.Lock()
	delete(menuItems, id)
	menuMu.Unlock()
}

// showTrayMenu builds the popup at the cursor and tracks it.
// Called from the wndProc (inside the tray message loop).
func showTrayMenu() {
	log.Printf("[gui] tray: showTrayMenu called")

	// Clear any stale entries from a previous menu open (in case the user
	// closed the menu with Esc before WM_COMMAND arrived).
	menuMu.Lock()
	menuItems = make(map[uint32]menuEntry)
	menuMu.Unlock()

	hMenu, _, err := pCreatePopupMenu.Call()
	if hMenu == 0 {
		log.Printf("[gui] tray: CreatePopupMenu failed: %v", err)
		return
	}
	defer pDestroyMenu.Call(hMenu)

	idShow := registerMenuEntry("显示主窗口", trayShowWindow)
	idStop := registerMenuEntry("停止代理", trayStopProxy)
	idQuit := registerMenuEntry("退出", trayQuit)

	insertTrayMenuItem(hMenu, idShow, "显示主窗口", false)
	insertTrayMenuItem(hMenu, idStop, "停止代理", false)

	// Separator
	sep := menuItemInfo{
		Size: uint32(unsafe.Sizeof(menuItemInfo{})),
		Mask: MIIM_ID | MIIM_FTYPE | MIIM_STATE,
		Type: MFT_SEPARATOR,
		ID:   0,
	}
	pInsertMenuItem.Call(hMenu, ^uintptr(0), 1, uintptr(unsafe.Pointer(&sep)))

	insertTrayMenuItem(hMenu, idQuit, "退出", false)

	var pt winPoint
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	log.Printf("[gui] tray: cursor at (%d,%d), calling TrackPopupMenu", pt.X, pt.Y)
	pSetForegroundWindow.Call(trayHWND)
	tpmRes, _, tpmErr := pTrackPopupMenu.Call(
		hMenu,
		TPM_BOTTOMALIGN|TPM_RIGHTBUTTON,
		uintptr(pt.X), uintptr(pt.Y),
		0, // ctrlZ
		trayHWND,
		0,
	)
	log.Printf("[gui] tray: TrackPopupMenu returned res=%d err=%v", tpmRes, tpmErr)

	// After TrackPopupMenu returns, send WM_NULL to the window to finalize
	// menu tracking (required by Win32 for proper focus restoration).
	pDefWindowProc.Call(trayHWND, 0x0000 /* WM_NULL */, 0, 0)

	// NOTE: We do NOT remove the menu entries here. WM_COMMAND is delivered
	// asynchronously (can be delayed by seconds if the message loop is busy),
	// and lookupMenuEntry must still find them when it arrives. Entries are
	// cleaned up in the WM_COMMAND handler after the callback fires.
}

func insertTrayMenuItem(hMenu uintptr, id uint32, label string, disabled bool) {
	titlePtr, _ := syscall.UTF16PtrFromString(label)
	mi := menuItemInfo{
		Size:     uint32(unsafe.Sizeof(menuItemInfo{})),
		Mask:     MIIM_STATE | MIIM_ID | MIIM_STRING | MIIM_FTYPE,
		Type:     MFT_STRING,
		ID:       id,
		TypeData: titlePtr,
		Cch:      uint32(len(label)),
	}
	if disabled {
		mi.State |= MFS_DISABLED
	}
	pInsertMenuItem.Call(hMenu, ^uintptr(0), 1, uintptr(unsafe.Pointer(&mi)))
}

// ---------- tooltip ----------

func setTrayTip(text string) {
	b, _ := syscall.UTF16FromString(text)
	copy(trayNID.Tip[:], b)
}

// updateTrayTooltip refreshes the hover tooltip. Thread-safe.
func updateTrayTooltip(text string) {
	trayMu.Lock()
	defer trayMu.Unlock()
	if !trayReady {
		return
	}
	setTrayTip(text)
	trayNID.Size = uint32(unsafe.Sizeof(trayNID))
	trayNID.Flags = nifTip
	pShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&trayNID)))
}

// ---------- menu callbacks ----------
//
// The menu callbacks need to reach the App struct. We use a package-level
// pointer set by the App at startup (see setTrayApp in app.go). This
// avoids a circular dependency between the tray and the app.

var (
	trayAppMu sync.RWMutex
	trayApp   *App
)

func setTrayApp(a *App) {
	trayAppMu.Lock()
	trayApp = a
	trayAppMu.Unlock()
}

func getTrayApp() *App {
	trayAppMu.RLock()
	defer trayAppMu.RUnlock()
	return trayApp
}

func trayShowWindow() {
	app := getTrayApp()
	if app == nil {
		return
	}
	ctx := app.Context()
	if ctx == nil {
		return
	}
	log.Printf("[gui] tray: Show main window clicked")
	wruntime.WindowShow(ctx)
	wruntime.WindowUnminimise(ctx)
}

func trayStopProxy() {
	app := getTrayApp()
	if app == nil {
		return
	}
	log.Printf("[gui] tray: Stop proxy clicked")
	if err := app.StopProxy(); err != nil {
		log.Printf("[gui] tray stop error: %v", err)
		return
	}
	// Notify the frontend so it switches back to the setup view.
	if ctx := app.Context(); ctx != nil {
		wruntime.EventsEmit(ctx, "app:proxy-stopped")
		log.Printf("[gui] tray: emitted app:proxy-stopped event")
	}
}

func trayQuit() {
	app := getTrayApp()
	if app == nil {
		return
	}
	log.Printf("[gui] tray: Quit clicked")
	app.RequestQuit()
	if ctx := app.Context(); ctx != nil {
		wruntime.Quit(ctx)
	}
}

// ---------- icon ----------

//go:embed frontend/app_icon.ico
var embeddedTrayIcon []byte

var (
	trayIconPathOnce sync.Once
	trayIconPath     string
)

func trayIconTempPath() string {
	trayIconPathOnce.Do(func() {
		exe, err := os.Executable()
		dir := os.TempDir()
		if err == nil {
			dir = filepath.Dir(exe)
		}
		trayIconPath = filepath.Join(dir, "tray_icon_embedded.ico")
	})
	return trayIconPath
}

func writeTrayIconFile(path string) error {
	if len(embeddedTrayIcon) == 0 {
		return fmt.Errorf("embedded tray icon is empty")
	}
	return os.WriteFile(path, append([]byte(nil), embeddedTrayIcon...), 0o600)
}

func loadTrayIcon() (uintptr, error) {
	tmp := trayIconTempPath()
	if err := writeTrayIconFile(tmp); err != nil {
		return 0, err
	}
	pathPtr, _ := syscall.UTF16PtrFromString(tmp)
	h, _, err := pLoadImage.Call(
		0,
		uintptr(unsafe.Pointer(pathPtr)),
		IMAGE_ICON,
		0, 0,
		LR_LOADFROMFILE|LR_DEFAULTSIZE,
	)
	if h == 0 {
		return 0, fmt.Errorf("LoadImageW: %w", err)
	}
	return h, nil
}

// ---------- main window icon ----------

var pFindWindow = user32.NewProc("FindWindowW")

// setMainWindowIcon sets the Wails main window's title-bar icon (both
// large and small) to the embedded app_icon.ico. It finds the main window
// by class+title (Wails uses class "Wails" and the app title) and sends
// WM_SETICON. Call from OnDomReady or startup.
func setMainWindowIcon() {
	titlePtr, _ := syscall.UTF16PtrFromString("Multi ISP Proxy")
	hwnd, _, _ := pFindWindow.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		log.Printf("[gui] window icon: FindWindow failed, skipping")
		return
	}
	tmp := trayIconTempPath()
	if err := writeTrayIconFile(tmp); err != nil {
		log.Printf("[gui] window icon: write failed: %v", err)
		return
	}
	pathPtr, _ := syscall.UTF16PtrFromString(tmp)
	// Load large icon (32x32)
	hLarge, _, _ := pLoadImage.Call(
		0, uintptr(unsafe.Pointer(pathPtr)), IMAGE_ICON,
		32, 32, LR_LOADFROMFILE,
	)
	// Load small icon (16x16)
	hSmall, _, _ := pLoadImage.Call(
		0, uintptr(unsafe.Pointer(pathPtr)), IMAGE_ICON,
		16, 16, LR_LOADFROMFILE,
	)
	const (
		WM_SETICON = 0x0080
		ICON_BIG   = 0
		ICON_SMALL = 1
	)
	pSendMessage.Call(hwnd, WM_SETICON, ICON_BIG, hLarge)
	pSendMessage.Call(hwnd, WM_SETICON, ICON_SMALL, hSmall)
	log.Printf("[gui] window icon: set on hwnd=%d (large=%d small=%d)", hwnd, hLarge, hSmall)
}

// ---------- shutdown ----------

// stopTrayNative removes the icon and ends the dedicated message loop.
// Safe from any thread.
func stopTrayNative() {
	trayStopOnce.Do(func() {
		trayMu.Lock()
		if trayReady {
			trayNID.Size = uint32(unsafe.Sizeof(trayNID))
			pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
			trayReady = false
		}
		hwnd := trayHWND
		trayMu.Unlock()
		if hwnd != 0 {
			pDestroyWindow.Call(hwnd)
		}
		// Signal the message loop (running on the main UI thread) to stop.
		if trayLoopStop != nil {
			close(trayLoopStop)
		}
		log.Printf("[gui] tray: native icon removed")
	})
}
