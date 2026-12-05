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

	wmCommand   = 0x0111
	wmRbuttonUp = 0x0205
	wmLbuttonUp = 0x0202
	wmLbuttonDbl = 0x0203
	wmDestroy   = 0x0002

	IMAGE_ICON      = 1
	LR_LOADFROMFILE = 0x00000010
	LR_DEFAULTSIZE  = 0x00000040

	MFT_STRING    = 0
	MF_SEPARATOR  = 0x0008
	MFT_SEPARATOR = 0x00080000
	MFS_DISABLED  = 0x0002
	MIIM_STATE    = 0x0001
	MIIM_ID       = 0x0002
	MIIM_STRING   = 0x0040
	MIIM_FTYPE    = 0x0100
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
	Hwnd   uintptr
	Message uint32
	WParam uintptr
	LParam uintptr
	Time   uint32
	Pt     winPoint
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
)

// startTrayNative creates the hidden tray window, registers the icon, and
// starts a dedicated OS-thread message loop in a goroutine. Safe to call
// from any goroutine.
func startTrayNative() {
	if !trayReady {
		if err := initTrayWindow(); err != nil {
			log.Printf("[gui] tray: init failed: %v", err)
			return
		}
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
		log.Printf("[gui] tray: NIM_ADD failed: %v (stale icon from previous run? try restarting)", addErr)
	}

	if !trayReady {
		return
	}
	log.Printf("[gui] tray: native icon registered, hwnd=%d wmMsg=0x%X", trayHWND, trayWmMsg)

	// Start the dedicated message loop on a locked OS thread.
	go trayMessageLoop()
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
		Size:        uint32(unsafe.Sizeof(wndClassEx{})),
		Style:       CS_HREDRAW | CS_VREDRAW,
		WndProc:     syscall.NewCallback(trayWndProc),
		Instance:    instance,
		Background:  6, // COLOR_WINDOW+1
		ClassName:   classNamePtr,
	}
	res, _, _ := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wcex)))
	if res == 0 {
		// GetLastErrorMessage() is not available via syscall.Call; the
		// class either already exists (ERROR_CLASS_ALREADY_EXISTS = 1410)
		// or a real error occurred. In either case the class is usable.
		log.Printf("[gui] tray: RegisterClassExW returned 0 (class may already exist), continuing")
	}

	// HWND_MESSAGE is (HWND)-3. On 64-bit it must be sign-extended to
	// 0xFFFFFFFFFFFFFFFD.
	const hwndMessage = uintptr(0xFFFFFFFFFFFFFFFD)
	hwnd, _, err := pCreateWindowEx.Call(
		0,
		uintptr(unsafe.Pointer(classNamePtr)),
		0,
		0,
		0, 0, 0, 0,
		hwndMessage,
		0,
		uintptr(instance),
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	trayHWND = hwnd

	if h, err := loadTrayIcon(); err == nil {
		trayIcon = h
	} else {
		log.Printf("[gui] tray: LoadImage failed (%v), icon will be blank", err)
	}

	trayWmMsg = 0x0400 + 100 // WM_USER+100
	return nil
}

// trayMessageLoop runs the dedicated message pump for the tray window.
// It lives on its own locked OS thread, so Wails' UI thread is never
// starved (and this loop never blocks Wails).
func trayMessageLoop() {
	runtime.LockOSThread()
	var msg winMsg
	log.Printf("[gui] tray: message loop started")
	for {
		ret, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(ret) {
		case -1:
			log.Printf("[gui] tray: GetMessage failed, exiting loop")
			return
		case 0:
			// WM_QUIT or window destroyed: end the loop.
			log.Printf("[gui] tray: message loop exiting")
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		if msg.Hwnd == trayHWND && msg.Message == wmDestroy {
			// Our window is gone; stop pumping.
			log.Printf("[gui] tray: window destroyed, message loop exiting")
			return
		}
	}
}

// trayWndProc is the window procedure for the hidden tray window.
func trayWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCommand:
		id := uint32(wparam & 0xFFFF)
		if e, ok := lookupMenuEntry(id); ok && e.fn != nil {
			go e.fn()
		}
	case trayWmMsg:
		switch lparam {
		case wmRbuttonUp:
			showTrayMenu()
		case wmLbuttonUp, wmLbuttonDbl:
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
	menuItems = make(map[uint32]menuEntry)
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
	pSetForegroundWindow.Call(trayHWND)
	pTrackPopupMenu.Call(hMenu, TPM_BOTTOMALIGN|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, trayHWND, 0)

	// TrackPopupMenu is modal: by the time it returns, the WM_COMMAND for
	// the chosen item has already been dispatched (or the menu was
	// dismissed). Remove the one-shot entries to keep the registry small.
	removeMenuEntry(idShow)
	removeMenuEntry(idStop)
	removeMenuEntry(idQuit)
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

var trayApp *App

func setTrayApp(a *App) { trayApp = a }

func trayShowWindow() {
	if trayApp == nil || trayApp.ctx == nil {
		return
	}
	log.Printf("[gui] tray: Show main window clicked")
	wruntime.WindowShow(trayApp.ctx)
	wruntime.WindowUnminimise(trayApp.ctx)
}

func trayStopProxy() {
	if trayApp == nil {
		return
	}
	log.Printf("[gui] tray: Stop proxy clicked")
	if err := trayApp.StopProxy(); err != nil {
		log.Printf("[gui] tray stop error: %v", err)
	}
}

func trayQuit() {
	if trayApp == nil {
		return
	}
	log.Printf("[gui] tray: Quit clicked")
	trayApp.quitRequested = true
	if trayApp.ctx != nil {
		wruntime.Quit(trayApp.ctx)
	}
}

// ---------- icon ----------

//go:embed frontend/tray_icon.ico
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
		// End the dedicated message loop on its OS thread.
		pPostQuitMessage.Call(0)
		log.Printf("[gui] tray: native icon removed")
	})
}
