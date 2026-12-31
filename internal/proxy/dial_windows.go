//go:build windows

package proxy

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

// IP_UNICAST_IF (Windows winsock2.h) binds an IPv4 socket to a specific
// outbound interface index regardless of routing metric ties.
const ipUnicastIf = 31

func dialerControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	if ifIndex <= 0 {
		return nil
	}
	return func(network, _ string, c syscall.RawConn) error {
		// IP_UNICAST_IF applies only to IPv4 sockets.
		if network != "tcp4" && network != "udp4" {
			return nil
		}
		var sockErr error
		if err := c.Control(func(fd uintptr) {
			// Windows IP_UNICAST_IF expects the interface index in network byte order.
			var buf [4]byte
			binary.BigEndian.PutUint32(buf[:], uint32(ifIndex))
			val := *(*int)(unsafe.Pointer(&buf[0]))
			sockErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, ipUnicastIf, val)
		}); err != nil {
			return err
		}
		return sockErr
	}
}
