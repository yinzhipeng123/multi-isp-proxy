//go:build windows

package netif

import (
	"testing"
	"time"
)

func TestDiscoverWindowsFastAndPopulatesFriendlyNames(t *testing.T) {
	start := time.Now()
	ifaces, err := Discover()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(ifaces) == 0 {
		t.Fatal("Discover returned no interfaces")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Discover took %v, expected native Win32 API to finish well under 2s", elapsed)
	}
	for _, ni := range ifaces {
		if ni.FriendlyName == "" {
			t.Errorf("interface %s (%s) has empty FriendlyName", ni.Name, ni.IP)
		}
		t.Logf("iface index=%d name=%q friendly=%q ip=%s gw=%q (elapsed=%v)",
			ni.Index, ni.Name, ni.FriendlyName, ni.IP, ni.Gateway, elapsed)
	}
}
