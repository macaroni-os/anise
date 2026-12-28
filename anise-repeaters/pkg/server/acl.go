/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"fmt"
	"net/netip"
	"strings"
)

const (
	AclAllow = "allow"
	AclDeny  = "deny"

	// OpDownload is the operation of the clients that retrieve a file.
	OpDownload = "download"
	// OpPrefetch is the operation of anise-repeaters-loader.
	OpPrefetch = "prefetch"
	// OpAdmin is the operation used to clean the cache.
	OpAdmin = "admin"
)

// AclRule permits or denies the requests of the networks.
type AclRule struct {
	Action string `yaml:"action"`
	// IPs or networks (CIDR), IPv4 or IPv6. The value all matches always.
	Networks []string `yaml:"networks"`
	// Operations of the rule: download, prefetch, admin. If empty all.
	Operations []string `yaml:"operations,omitempty"`

	prefixes []netip.Prefix
}

// Acl is an ordered list of rules: the first that matches is used. If no
// rule matches the request is denied. Without rules all is permitted.
type Acl []*AclRule

func parseNetwork(v string) ([]netip.Prefix, error) {
	if v == "all" {
		return []netip.Prefix{
			netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}, nil
	}
	if !strings.Contains(v, "/") {
		addr, err := netip.ParseAddr(v)
		if err != nil {
			return nil, err
		}
		addr = addr.Unmap()
		return []netip.Prefix{netip.PrefixFrom(addr, addr.BitLen())}, nil
	}
	p, err := netip.ParsePrefix(v)
	if err != nil {
		return nil, err
	}
	if p != p.Masked() {
		// Probably a typo: 10.0.0.5/8 instead of 10.0.0.5/32.
		return nil, fmt.Errorf("%s isn't a network, use %s", v, p.Masked())
	}
	return []netip.Prefix{p}, nil
}

// Init parses the networks and checks the rules.
func (a Acl) Init() error {
	for i, r := range a {
		if r == nil || (r.Action != AclAllow && r.Action != AclDeny) {
			return fmt.Errorf("acl rule %d: the action must be allow or deny", i+1)
		}
		if len(r.Networks) == 0 {
			return fmt.Errorf("acl rule %d: no networks defined", i+1)
		}
		r.prefixes = nil
		for _, n := range r.Networks {
			prefixes, err := parseNetwork(n)
			if err != nil {
				return fmt.Errorf("acl rule %d: %s", i+1, err.Error())
			}
			r.prefixes = append(r.prefixes, prefixes...)
		}
		for _, op := range r.Operations {
			if op != OpDownload && op != OpPrefetch && op != OpAdmin {
				return fmt.Errorf("acl rule %d: invalid operation %s", i+1, op)
			}
		}
	}
	return nil
}

func (r *AclRule) match(addr netip.Addr, op string) bool {
	if len(r.Operations) > 0 {
		found := false
		for _, o := range r.Operations {
			found = found || o == op
		}
		if !found {
			return false
		}
	}
	for _, p := range r.prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Permit checks if the address could execute the operation.
func (a Acl) Permit(addr netip.Addr, op string) bool {
	if len(a) == 0 {
		return true
	}
	for _, r := range a {
		if r.match(addr, op) {
			return r.Action == AclAllow
		}
	}
	return false
}

// remoteAddr returns the IP of the connection. The headers like
// X-Forwarded-For are ignored because they are defined by the client.
func remoteAddr(v string) (netip.Addr, error) {
	ap, err := netip.ParseAddrPort(v)
	if err != nil {
		return netip.Addr{}, err
	}
	return ap.Addr().Unmap().WithZone(""), nil
}
