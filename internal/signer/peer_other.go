//go:build !linux && !darwin

package signer

import (
	"errors"
	"net"
)

// peerUID can't tell here who asks, so the program answers nobody.
func peerUID(net.Conn) (int, error) {
	return 0, errors.New("this system doesn't say which user a local connection is from")
}
