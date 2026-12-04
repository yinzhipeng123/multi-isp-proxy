package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/YudaKusumaID/multi-isp-proxy/internal/app"
	"github.com/YudaKusumaID/multi-isp-proxy/internal/balancer"
	"github.com/YudaKusumaID/multi-isp-proxy/internal/instance"
	"github.com/YudaKusumaID/multi-isp-proxy/internal/netif"
	"github.com/YudaKusumaID/multi-isp-proxy/internal/proxy"
	"github.com/YudaKusumaID/multi-isp-proxy/internal/sysproxy"
	"github.com/energye/systray"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// InterfaceInfo is a JSON-safe representation of a network interface.
type InterfaceInfo struct {
	Name         string `json:"name"`
	FriendlyName string `json:"friendlyName"`
	IP           string `json:"ip"`
	Gateway      string `json:"gateway"`
	Alive        bool   `json:"alive"`
}

// StartConfig holds the frontend's start request.
type StartConfig struct {
	Addr             string   `json:"addr"`
	Mode             string   `json:"mode"`
	InterfaceIndices []int    `json:"interfaceIndices"`
	AutoSystemProxy  bool     `json:"autoSystemProxy"`
}

// SavedConfig is the persisted user settings.
type SavedConfig struct {
	Addr            string `json:"addr"`
	Mode            string `json:"mode"`
	AutoSystemProxy bool   `json:"autoSystemProxy"`
	// Selected interface names (stable across reboots, unlike indices)
	SelectedIfaces []string `json:"selectedIfaces"`
}

// RunningStatus holds the running proxy state for the frontend.
type RunningStatus struct {
	HTTPAddr          string            `json:"httpAddr"`
	Socks5Addr        string            `json:"socks5Addr"`
	ModeLabel         string            `json:"modeLabel"`
	SystemProxy       bool              `json:"systemProxy"`
	ActiveConnections int64             `json:"activeConnections"`
	TotalConnections  int64             `json:"totalConnections"`
	Interfaces        []ifaceStat       `json:"interfaces"`
}

type ifaceStat struct {
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Alive     bool   `json:"alive"`
	BytesSent uint64 `json:"bytesSent"`
	BytesRecv uint64 `json:"bytesRecv"`
}

// App is the Wails application binding.
type App struct {
	mu             sync.Mutex
	ctx            context.Context
	allIfaces      []*netif.NetInterface
	selectedIfaces []*netif.NetInterface
	session        *app.Session
	instanceLock   *instance.Lock
	systemProxy    *sysproxy.Manager
	autoProxyOn    bool
	mode           balancer.Mode

	// System tray
	trayRunning    bool
	quitRequested  bool // true when user chooses "Quit" from tray
}

// NewApp creates a new App.
func NewApp() *App {
	return &App{}
}

// configPath returns the path to the persisted settings file.
func configPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "multi-isp-proxy", "config.json"), nil
}

// startup is called when the app starts.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// Acquire single-instance lock
	lockPath, err := instance.DefaultPath()
	if err != nil {
		a.fatal("获取实例锁路径失败: " + err.Error())
		return
	}
	lock, err := instance.Acquire(lockPath)
	if err != nil {
		a.fatal("无法启动: " + err.Error())
		return
	}
	a.instanceLock = lock

	// Create system proxy manager and recover if needed
	journalPath, err := sysproxy.DefaultJournalPath()
	if err != nil {
		a.fatal("获取恢复日志路径失败: " + err.Error())
		return
	}
	a.systemProxy = sysproxy.NewManager(journalPath)
	if _, err := a.systemProxy.Recover(); err != nil {
		a.fatal("恢复系统代理设置失败: " + err.Error())
		return
	}

	// Start system tray
	a.startTray()

	// Discover interfaces asynchronously to avoid blocking UI
	go func() {
		log.Printf("[gui] Discovering interfaces...")
		a.discoverInterfaces()
		log.Printf("[gui] Discovered %d interfaces", len(a.allIfaces))
		log.Printf("[gui] Emitting app:ifaces-ready event")
		wruntime.EventsEmit(a.ctx, "app:ifaces-ready")
		log.Printf("[gui] app:ifaces-ready event emitted")
	}()

	log.Printf("[gui] Emitting app:started event")
	wruntime.EventsEmit(a.ctx, "app:started")
	log.Printf("[gui] app:started event emitted")
}

// shutdown is called when the app is closing.
func (a *App) shutdown(ctx context.Context) {
	log.Printf("[gui] Shutdown, quitRequested=%v", a.quitRequested)
	if a.session != nil {
		_ = a.session.Stop()
	}
	if a.instanceLock != nil {
		_ = a.instanceLock.Release()
	}
	// Stop the tray so the goroutine doesn't linger
	if a.trayRunning {
		systray.Quit()
	}
}

// quitFromTray performs the actual application quit.

// domReady is called after the frontend DOM is ready.
func (a *App) domReady(ctx context.Context) {
	log.Printf("[gui] DOM is ready!")
	wruntime.EventsEmit(a.ctx, "app:domready")
}

// ---------- System Tray ----------

// startTray starts the system tray icon.
// It runs on its own goroutine (systray.Run blocks).
func (a *App) startTray() {
	go func() {
		a.trayRunning = true
		systray.Run(a.trayLoop, func() {
			a.trayRunning = false
			log.Printf("[gui] System tray stopped")
		})
	}()
}

// trayLoop is the systray lifecycle: onReady → menu setup with click callbacks.
func (a *App) trayLoop() {
	systray.SetIcon(trayIconBytes())
	systray.SetTitle("Multi ISP Proxy")
	systray.SetTooltip("Multi ISP Proxy - 双击恢复窗口")

	mShow := systray.AddMenuItem("显示主窗口", "Show main window")
	mShow.Click(func() {
		a.showFromTray()
	})

	mStop := systray.AddMenuItem("停止代理", "Stop proxy")
	mStop.Click(func() {
		a.stopFromTray()
	})

	systray.AddSeparator()

	mQuit := systray.AddMenuItem("退出", "Quit application")
	mQuit.Click(func() {
		a.quitFromTray()
	})
}

// trayIconBytes returns the 32x32 PNG icon for the system tray.
// Purple circle with white center (matching the app's --primary color #7c3aed).
// The file is also embedded in the frontend assets for reuse.
var trayIconBase64 = "AAABAAEAICAAAAEAIAAQAQAAFgAAAIlQTkcNChoKAAAADUlIRFIAAAAgAAAAIAgGAAAAc3p69AAAANdJREFUeJzsVsERwjAMC4wA28Bq8ILVYBtYof2mbWxLtdOkd/XbSLIsk55T4zoEuAU8br/B8/tTLbL39wphww6wk6L9pkqvxclwQ3UggtzCEQVEkVt4fZ4hM/3rc4HJSriLcCDkGunz/jeF5KGkV2BNzDhCC0DBGRF9hrCZAC2A7G61/pxnIkD7y0TSjfa7riC69iUAXQOzLtoBC5zNSjF07FvAkM6DLqY++jkukaeuQ4h+VKIl4akORInQcGCCNZlABoAzwLoRvUKxalzLptX8DMcAAAD//5MdXBlKvrh9AAAAAElFTkSuQmCC"

func trayIconBytes() []byte {
	b, _ := base64.StdEncoding.DecodeString(trayIconBase64)
	return b
}

// showFromTray restores the main window.
func (a *App) showFromTray() {
	if a.ctx == nil {
		return
	}
	wruntime.WindowShow(a.ctx)
	wruntime.WindowUnminimise(a.ctx)
}

// stopFromTray stops the proxy if running.
func (a *App) stopFromTray() {
	if a.session == nil {
		return
	}
	if err := a.StopProxy(); err != nil {
		log.Printf("[gui] tray stop error: %v", err)
	}
}

// quitFromTray performs the actual application quit.
func (a *App) quitFromTray() {
	a.quitRequested = true
	if a.ctx != nil {
		wruntime.Quit(a.ctx)
	}
}



// fatal emits an error event to the frontend.
func (a *App) fatal(msg string) {
	wruntime.EventsEmit(a.ctx, "app:fatal", msg)
}

// discoverInterfaces refreshes the list of available interfaces.
func (a *App) discoverInterfaces() {
	ifaces, err := netif.Discover()
	if err != nil {
		log.Printf("[gui] netif.Discover error: %v", err)
	}
	a.mu.Lock()
	a.allIfaces = ifaces
	if a.allIfaces == nil {
		a.allIfaces = []*netif.NetInterface{}
	}
	count := len(a.allIfaces)
	a.mu.Unlock()
	log.Printf("[gui] discoverInterfaces done, count=%d", count)
}

// ListInterfaces returns the discovered interfaces for the setup screen.
func (a *App) ListInterfaces() []InterfaceInfo {
	a.mu.Lock()
	count := len(a.allIfaces)
	a.mu.Unlock()
	log.Printf("[gui] ListInterfaces called, cached count=%d", count)

	a.discoverInterfaces()

	a.mu.Lock()
	result := make([]InterfaceInfo, 0, len(a.allIfaces))
	for _, iface := range a.allIfaces {
		result = append(result, InterfaceInfo{
			Name:         iface.Name,
			FriendlyName: iface.FriendlyName,
			IP:           iface.IP.String(),
			Gateway:      iface.Gateway,
			Alive:        iface.IsAlive(),
		})
	}
	a.mu.Unlock()

	log.Printf("[gui] ListInterfaces returning %d interfaces", len(result))
	return result
}

// StartProxy starts the proxy with the given configuration.
func (a *App) StartProxy(cfg StartConfig) error {
	if a.session != nil {
		return fmt.Errorf("代理已在运行中")
	}

	// Validate indices
	if len(cfg.InterfaceIndices) == 0 {
		return fmt.Errorf("请至少选择一个网络接口")
	}

	a.selectedIfaces = nil
	for _, idx := range cfg.InterfaceIndices {
		if idx < 0 || idx >= len(a.allIfaces) {
			return fmt.Errorf("无效的接口索引 %d", idx)
		}
		a.selectedIfaces = append(a.selectedIfaces, a.allIfaces[idx])
	}
	selected := a.selectedIfaces

	// Determine mode
	mode := balancer.ModeRoundRobin
	if cfg.Mode == "failover" {
		mode = balancer.ModeFailover
	}
	a.mode = mode

	// Determine system proxy
	autoProxy := cfg.AutoSystemProxy && sysproxy.Supported()
	a.autoProxyOn = autoProxy

	var sysProxy app.SystemProxy
	if a.systemProxy != nil {
		sysProxy = a.systemProxy
	}

	a.session = app.NewSession(app.Config{
		Proxy:           proxy.Config{HTTPAddr: cfg.Addr},
		Mode:            mode,
		Interfaces:      selected,
		AutoSystemProxy: autoProxy,
		SystemProxy:     sysProxy,
		HealthInterval:  5 * time.Second,
	})

	if err := a.session.Start(a.ctx); err != nil {
		a.session = nil
		return fmt.Errorf("启动代理失败: %w", err)
	}

	return nil
}

// StopProxy stops the running proxy and restores system settings.
func (a *App) StopProxy() error {
	if a.session == nil {
		return fmt.Errorf("代理未在运行")
	}
	err := a.session.Stop()
	a.session = nil
	a.selectedIfaces = nil
	a.autoProxyOn = false
	return err
}

// GetRunningStatus returns the current running proxy state.
func (a *App) GetRunningStatus() *RunningStatus {
	if a.session == nil {
		return nil
	}

	stats := a.session.Stats()
	status := &RunningStatus{
		HTTPAddr:          a.session.HTTPAddr(),
		Socks5Addr:        a.session.Socks5Addr(),
		ModeLabel:         a.mode.String(),
		SystemProxy:       a.autoProxyOn,
		ActiveConnections: stats.ActiveConnections,
		TotalConnections:  stats.TotalConnections,
	}

	for _, iface := range a.selectedIfaces {
		sent, recv := iface.Stats()
		status.Interfaces = append(status.Interfaces, ifaceStat{
			Name:      iface.FriendlyName,
			IP:        iface.IP.String(),
			Alive:     iface.IsAlive(),
			BytesSent: sent,
			BytesRecv: recv,
		})
	}

	return status
}

// ResetStats resets the traffic counters.
func (a *App) ResetStats() error {
	if a.session == nil {
		return fmt.Errorf("代理未在运行")
	}
	for _, iface := range a.selectedIfaces {
		iface.ResetStats()
	}
	return nil
}

// IsRunning reports whether the proxy is currently active.
func (a *App) IsRunning() bool {
	return a.session != nil
}

// Platform returns the current GOOS.
func (a *App) Platform() string {
	return runtime.GOOS
}

// LogFrontend forwards a frontend console message to the backend log file.
func (a *App) LogFrontend(msg string) {
	log.Printf("[gui-js] %s", msg)
}

// SaveConfig persists the current settings to disk.
// The frontend sends the selected interface names (not indices) so they survive reboots.
func (a *App) SaveConfig(addr, mode string, autoSystemProxy bool, selectedIfaceNames []string) error {
	cfg := SavedConfig{
		Addr:            addr,
		Mode:            mode,
		AutoSystemProxy: autoSystemProxy,
		SelectedIfaces:  selectedIfaceNames,
	}

	path, err := configPath()
	if err != nil {
		return fmt.Errorf("获取配置路径失败: %w", err)
	}

	// Ensure directory exists
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}

	// Atomic write: temp file + rename
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入配置失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("保存配置失败: %w", err)
	}

	log.Printf("[gui] Config saved to %s", path)
	return nil
}

// LoadConfig reads persisted settings from disk.
func (a *App) LoadConfig() *SavedConfig {
	path, err := configPath()
	if err != nil {
		log.Printf("[gui] LoadConfig: cannot get path: %v", err)
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("[gui] LoadConfig: no saved config at %s", path)
		} else {
			log.Printf("[gui] LoadConfig: read error: %v", err)
		}
		return nil
	}

	var cfg SavedConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("[gui] LoadConfig: parse error: %v", err)
		return nil
	}

	log.Printf("[gui] Config loaded: addr=%s mode=%s autoProxy=%v ifaces=%v",
		cfg.Addr, cfg.Mode, cfg.AutoSystemProxy, cfg.SelectedIfaces)
	return &cfg
}
