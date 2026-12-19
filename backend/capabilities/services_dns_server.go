package capabilities

import (
	"fmt"
	"net"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// DNSServerCapable is a node that answers names for its LANs: the ones it is
// given, the hosts its DHCP server named, and the rest by asking the servers
// upstream. The server is written whole, a name with all its addresses.
type DNSServerCapable interface {
	DNSSetServer(s DNSServer) [][]string
	DNSRemoveServer() [][]string
	DNSAddHost(name string, addresses []string) [][]string
	DNSRemoveHost(name string) [][]string
}

// DNSServer is what dns_set_server describes: the node's own addresses it
// answers on, the networks it answers (every one with none) and the servers
// it asks for the names it does not know.
type DNSServer struct {
	Addresses []string
	AllowFrom []string
	Upstream  []string
}

// uniqueIPs returns the addresses in their canonical form, or the one that
// is there twice.
func uniqueIPs(addrs []string) ([]string, string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(addrs))
	for _, s := range addrs {
		ip := net.ParseIP(s).String()
		if seen[ip] {
			return nil, s
		}
		seen[ip] = true
		out = append(out, ip)
	}
	return out, ""
}

func dnsServer(a types.ActionEntry) (DNSServer, error) {
	addrs, twice := uniqueIPs(a.Addresses)
	if twice != "" {
		return DNSServer{}, fmt.Errorf("%s: address %s is there twice", a.Type, twice)
	}
	upstream, twice := uniqueIPs(a.DNSServers)
	if twice != "" {
		return DNSServer{}, fmt.Errorf("%s: dns_servers holds %s twice", a.Type, twice)
	}
	for _, u := range upstream {
		for _, own := range addrs {
			if u == own {
				return DNSServer{}, fmt.Errorf("%s: %s is one of its own addresses, it cannot ask itself", a.Type, u)
			}
		}
	}
	return DNSServer{Addresses: addrs, AllowFrom: a.Prefixes, Upstream: upstream}, nil
}

func dnsHostName(a types.ActionEntry) (string, error) {
	if len(a.Hostname) > 253 || !hostNameRe.MatchString(a.Hostname) {
		return "", fmt.Errorf("%s: hostname must be a DNS name, got %q", a.Type, a.Hostname)
	}
	return strings.ToLower(a.Hostname), nil
}

func keyDNSHost(a types.ActionEntry) string { return strings.ToLower(a.Hostname) }

func init() {
	actions.Register[DNSServerCapable](
		actions.Capability{ID: "DNSServerCapable", Family: actions.FamilyServices, Label: "DNS server", Description: "A node that answers names for its LANs: the ones it is given, the hosts its DHCP server named, and the rest by asking the servers upstream."},
		actions.Action[DNSServerCapable]{Type: "dns_set_server", Label: "Set server", Params: actions.P(actions.Addresses, actions.Prefixes, actions.DNSServers.Optional()), State: "dns_server",
			Run: func(c DNSServerCapable, a types.ActionEntry) ([][]string, error) {
				s, err := dnsServer(a)
				if err != nil {
					return nil, err
				}
				return c.DNSSetServer(s), nil
			}},
		actions.Action[DNSServerCapable]{Type: "dns_remove_server", Label: "Remove server", State: "dns_server", Clears: true,
			Run: func(c DNSServerCapable, _ types.ActionEntry) ([][]string, error) { return c.DNSRemoveServer(), nil }},
		actions.Action[DNSServerCapable]{Type: "dns_add_host", Label: "Add name", Params: actions.P(actions.Hostname, actions.Addresses), State: "dns_host", Key: keyDNSHost,
			Run: func(c DNSServerCapable, a types.ActionEntry) ([][]string, error) {
				name, err := dnsHostName(a)
				if err != nil {
					return nil, err
				}
				addrs, twice := uniqueIPs(a.Addresses)
				if twice != "" {
					return nil, fmt.Errorf("%s: address %s is there twice", a.Type, twice)
				}
				return c.DNSAddHost(name, addrs), nil
			}},
		actions.Action[DNSServerCapable]{Type: "dns_remove_host", Label: "Remove name", Params: actions.P(actions.Hostname), State: "dns_host", Key: keyDNSHost, Clears: true,
			Run: func(c DNSServerCapable, a types.ActionEntry) ([][]string, error) {
				name, err := dnsHostName(a)
				if err != nil {
					return nil, err
				}
				return c.DNSRemoveHost(name), nil
			}},
	)
}
