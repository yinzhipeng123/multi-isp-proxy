//go:build !windows

package netif

import "syscall"

func dialerControl(_ int) func(network, address string, c syscall.RawConn) error {
	return nil
}
