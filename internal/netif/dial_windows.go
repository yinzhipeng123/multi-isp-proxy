//go:build windows

package netif

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

const ipUnicastIf = 31

func dialerControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	if ifIndex <= 0 {
		return nil
	}
	return func(network, _ string, c syscall.RawConn) error {
		if network != "tcp4" && network != "udp4" {
			return nil
		}
		var sockErr error
		if err := c.Control(func(fd uintptr) {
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
