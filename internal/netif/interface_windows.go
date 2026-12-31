//go:build windows

package netif

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// populateDetails fills in friendly names and gateway info on Windows using
// the native IP Helper API (GetAdaptersAddresses). This completes in a few
// milliseconds without spawning PowerShell subprocesses.
func populateDetails(interfaces []*NetInterface) {
	if len(interfaces) == 0 {
		return
	}

	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS
	size := uint32(15000)
	var buf []byte
	ok := false
	for range 3 {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(
			windows.AF_INET,
			flags,
			0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])),
			&size,
		)
		if err == nil {
			ok = true
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return
		}
	}
	if !ok || len(buf) == 0 {
		return
	}

	type adapterDetail struct {
		alias   string
		gateway string
	}
	lookup := make(map[string]adapterDetail)

	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		alias := strings.TrimSpace(windows.UTF16PtrToString(aa.FriendlyName))

		var gateway string
		for ga := aa.FirstGatewayAddress; ga != nil; ga = ga.Next {
			if gwIP := ga.Address.IP(); gwIP != nil && gwIP.To4() != nil {
				gateway = gwIP.To4().String()
				break
			}
		}

		for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
			if ip := ua.Address.IP(); ip != nil && ip.To4() != nil {
				lookup[ip.To4().String()] = adapterDetail{
					alias:   alias,
					gateway: gateway,
				}
			}
		}
	}

	for _, ni := range interfaces {
		if info, ok := lookup[ni.IP.String()]; ok {
			if info.alias != "" {
				ni.FriendlyName = info.alias
			}
			ni.Gateway = info.gateway
		}
	}
}
