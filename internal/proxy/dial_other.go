//go:build !windows

package proxy

import "syscall"

func dialerControl(_ int) func(network, address string, c syscall.RawConn) error {
	return nil
}
