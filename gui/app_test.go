//go:build windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/YudaKusumaID/multi-isp-proxy/internal/netif"
)

func TestSaveAndLoadConfig(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	app := NewApp()
	app.configPathFn = func() (string, error) { return cfgPath, nil }

	if got := app.LoadConfig(); got != nil {
		t.Fatalf("LoadConfig before save = %+v, want nil", got)
	}

	wantIfaces := []string{"WLAN", "WLAN 2"}
	if err := app.SaveConfig("127.0.0.1:17891", "failover", false, wantIfaces); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	got := app.LoadConfig()
	if got == nil {
		t.Fatal("LoadConfig returned nil after SaveConfig")
	}
	if got.Addr != "127.0.0.1:17891" || got.Mode != "failover" || got.AutoSystemProxy {
		t.Fatalf("unexpected loaded config: %+v", got)
	}
	if len(got.SelectedIfaces) != 2 || got.SelectedIfaces[0] != "WLAN" || got.SelectedIfaces[1] != "WLAN 2" {
		t.Fatalf("unexpected selected interfaces: %+v", got.SelectedIfaces)
	}
}

func TestStartStopAndConcurrentAccess(t *testing.T) {
	app := NewApp()
	iface := &netif.NetInterface{
		Name:         "loopback-test",
		FriendlyName: "Loopback Test",
		IP:           net.ParseIP("127.0.0.1"),
		Alive:        true,
	}
	app.allIfaces = []*netif.NetInterface{iface}

	if err := app.StartProxy(StartConfig{
		Addr:             "127.0.0.1:0",
		Mode:             "failover",
		InterfaceIndices: []int{0},
		AutoSystemProxy:  false,
	}); err != nil {
		t.Fatalf("StartProxy: %v", err)
	}

	// Second StartProxy while running must fail.
	if err := app.StartProxy(StartConfig{
		Addr:             "127.0.0.1:0",
		Mode:             "failover",
		InterfaceIndices: []int{0},
	}); err == nil {
		t.Fatal("second StartProxy while running should fail")
	}

	// Exercise concurrent readers/writers safely.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				_ = app.IsRunning()
				_ = app.GetRunningStatus()
				_ = app.ResetStats()
			}
		}()
	}
	wg.Wait()

	status := app.GetRunningStatus()
	if status == nil {
		t.Fatal("GetRunningStatus returned nil while running")
	}
	if status.HTTPAddr == "" || status.HTTPAddr == "127.0.0.1:0" {
		t.Fatalf("unexpected HTTPAddr: %q", status.HTTPAddr)
	}
	if status.ModeLabel != "Failover" || len(status.Interfaces) != 1 {
		t.Fatalf("unexpected status: %+v", status)
	}

	if err := app.StopProxy(); err != nil {
		t.Fatalf("StopProxy: %v", err)
	}
	if app.IsRunning() {
		t.Fatal("IsRunning should be false after StopProxy")
	}
	if err := app.StopProxy(); err == nil {
		t.Fatal("second StopProxy should report proxy not running")
	}
}

func TestOpenGUILogFileRotatesOversizedLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "gui.log")
	oversized := make([]byte, maxLogSize)
	if err := os.WriteFile(logPath, oversized, 0o600); err != nil {
		t.Fatalf("write oversized log: %v", err)
	}

	f, openedPath, err := openGUILogFile(dir)
	if err != nil {
		t.Fatalf("openGUILogFile: %v", err)
	}
	_ = f.Close()

	if openedPath != logPath {
		t.Fatalf("openedPath = %q, want %q", openedPath, logPath)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat new log: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("new log size = %d, want 0 after rotation", info.Size())
	}
	rotatedInfo, err := os.Stat(logPath + ".1")
	if err != nil {
		t.Fatalf("stat rotated log: %v", err)
	}
	if rotatedInfo.Size() != maxLogSize {
		t.Fatalf("rotated log size = %d, want %d", rotatedInfo.Size(), maxLogSize)
	}
}

func TestQuitRequestFlag(t *testing.T) {
	app := NewApp()
	if app.IsQuitRequested() {
		t.Fatal("IsQuitRequested should default to false")
	}
	app.RequestQuit()
	if !app.IsQuitRequested() {
		t.Fatal("IsQuitRequested should be true after RequestQuit")
	}
}
