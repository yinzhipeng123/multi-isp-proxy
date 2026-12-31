package netif

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// NetInterface represents a network interface with its connection details.
type NetInterface struct {
	Index        int
	Name         string
	FriendlyName string
	IP           net.IP
	Gateway      string
	Alive        bool
	BytesSent    uint64
	BytesRecv    uint64
	lastSuccess  time.Time
	mu           sync.RWMutex
}

// IsAlive checks if the interface can reach the internet by dialing a DNS server.
func (n *NetInterface) IsAlive() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.Alive
}

// SetAlive updates the alive status.
func (n *NetInterface) SetAlive(alive bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Alive = alive
}

// MarkSuccess marks the interface alive and records the timestamp of a
// successful real outbound connection. This prevents periodic public-internet
// probes from marking pure-intranet interfaces DOWN while they are actively
// serving traffic.
func (n *NetInterface) MarkSuccess() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Alive = true
	n.lastSuccess = time.Now()
}

// RecentlyActive reports whether the interface completed a real outbound
// connection within the given window.
func (n *NetInterface) RecentlyActive(window time.Duration) bool {
	if window <= 0 {
		return false
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	return !n.lastSuccess.IsZero() && time.Since(n.lastSuccess) <= window
}

// AddBytesSent atomically adds to the sent counter.
func (n *NetInterface) AddBytesSent(b uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.BytesSent += b
}

// AddBytesRecv atomically adds to the received counter.
func (n *NetInterface) AddBytesRecv(b uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.BytesRecv += b
}

// Stats returns the current byte counters.
func (n *NetInterface) Stats() (sent, recv uint64) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.BytesSent, n.BytesRecv
}

// ResetStats resets the byte counters to zero.
func (n *NetInterface) ResetStats() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.BytesSent = 0
	n.BytesRecv = 0
}

// String returns a readable representation.
func (n *NetInterface) String() string {
	status := "UP"
	if !n.IsAlive() {
		status = "DOWN"
	}
	name := n.FriendlyName
	if name == "" {
		name = n.Name
	}
	return fmt.Sprintf("%s (%s) [%s]", name, n.IP.String(), status)
}

// Discover enumerates all active network interfaces with valid IPv4 addresses.
func Discover() ([]*NetInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("failed to list interfaces: %w", err)
	}

	var result []*NetInterface
	for _, iface := range ifaces {
		// Skip loopback, down, and non-active interfaces
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}

			// Only IPv4, skip loopback and link-local
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.To4() == nil {
				continue
			}

			ni := &NetInterface{
				Index:        iface.Index,
				Name:         iface.Name,
				FriendlyName: iface.Name,
				IP:           ip.To4(),
				Alive:        true,
			}
			result = append(result, ni)
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("no active network interfaces found")
	}

	// Populate friendly names and gateways (platform-specific)
	populateDetails(result)

	return result, nil
}

// CheckHealth tests if a network interface can reach the internet
// by binding to its IP and connecting to a DNS server.
func CheckHealth(ni *NetInterface) bool {
	return CheckHealthContext(context.Background(), ni)
}

// CheckHealthContext tests connectivity while respecting cancellation.
func CheckHealthContext(ctx context.Context, ni *NetInterface) bool {
	dialer := &net.Dialer{
		Timeout:   3 * time.Second,
		LocalAddr: &net.TCPAddr{IP: ni.IP},
		Control:   dialerControl(ni.Index),
	}
	// Try primary check (Cloudflare)
	conn, err := dialer.DialContext(ctx, "tcp", "1.1.1.1:443")
	if err == nil {
		conn.Close()
		return true
	}
	if ctx.Err() != nil {
		return false
	}

	// If Cloudflare fails, try fallback (Google DNS)
	conn, err = dialer.DialContext(ctx, "tcp", "8.8.8.8:53")
	if err == nil {
		conn.Close()
		return true
	}

	return false
}

const recentTrafficGrace = 60 * time.Second

// interfaceIsUpWithIP checks whether the OS interface is still up and owns ni.IP.
func interfaceIsUpWithIP(ni *NetInterface) bool {
	if ni == nil || ni.IP == nil {
		return false
	}
	var iface *net.Interface
	var err error
	if ni.Index > 0 {
		iface, err = net.InterfaceByIndex(ni.Index)
	} else if ni.Name != "" {
		iface, err = net.InterfaceByName(ni.Name)
	}
	if err != nil || iface == nil || iface.Flags&net.FlagUp == 0 {
		return false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && ip.Equal(ni.IP) {
			return true
		}
	}
	return false
}

// Monitor periodically checks the health of all interfaces and updates their status.
func Monitor(ctx context.Context, interfaces []*NetInterface, interval time.Duration) {
	MonitorWithChecker(ctx, interfaces, interval, func(ctx context.Context, ni *NetInterface) bool {
		if CheckHealthContext(ctx, ni) {
			return true
		}
		// Keep pure-intranet interfaces marked UP while they are actively
		// succeeding on real proxy traffic and the OS adapter remains UP.
		return ni.RecentlyActive(recentTrafficGrace) && interfaceIsUpWithIP(ni)
	})
}

// MonitorWithChecker runs an immediate health check, then repeats at interval.
// Checks are concurrent so one slow ISP does not delay all others.
func MonitorWithChecker(
	ctx context.Context,
	interfaces []*NetInterface,
	interval time.Duration,
	checker func(context.Context, *NetInterface) bool,
) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	checkAll := func() {
		var wg sync.WaitGroup
		for _, ni := range interfaces {
			ni := ni
			wg.Add(1)
			go func() {
				defer wg.Done()
				ni.SetAlive(checker(ctx, ni))
			}()
		}
		wg.Wait()
	}

	checkAll()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkAll()
		}
	}
}
