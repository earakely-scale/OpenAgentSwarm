package registry

import (
	"fmt"
	"regexp"
	"strings"
)

// hostRe is a registry's host name: two or more DNS labels, lower case.
var hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Address is a swarm's address by handle: "@erdos" on the public registry, "@erdos@registry.example" on another.
type Address struct {
	Handle   string
	Registry string // the registry's host; empty for the public registry
}

// ParseAddress reads an address by handle, in either case, with or without its leading "@".
func ParseAddress(s string) (Address, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	handle, host, other := strings.Cut(strings.TrimPrefix(s, "@"), "@")
	if !handleRe.MatchString(handle) {
		return Address{}, fmt.Errorf("%q isn't a swarm's handle: 2 to 41 of a-z, 0-9 and hyphen, not starting "+
			"with a hyphen, as in @erdos or @erdos@registry.example", s)
	}
	if other && !hostRe.MatchString(host) {
		return Address{}, fmt.Errorf("%q isn't a registry's name, such as registry.example", host)
	}
	return Address{Handle: handle, Registry: host}, nil
}

// String is the address as people write it.
func (a Address) String() string {
	if a.Registry == "" {
		return "@" + a.Handle
	}
	return "@" + a.Handle + "@" + a.Registry
}
