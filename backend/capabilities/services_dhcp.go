package capabilities

import (
	"bytes"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// DHCPServerCapable is a node that hands out addresses on its LANs. A pool is
// the subnet it serves: a range, what its hosts are told (gateway, resolvers,
// domain) and the hosts that always get the same address. It is written
// whole, so what a second call leaves out is gone.
type DHCPServerCapable interface {
	DHCPAddPool(p DHCPPool) [][]string
	DHCPRemovePool(subnet string) [][]string
}

// DHCPPool is what dhcp_add_pool describes. The range is empty for a pool of
// static leases alone, Lifetime 0 for the server's own lease time.
type DHCPPool struct {
	Subnet     string
	RangeStart string
	RangeEnd   string
	Gateway    string
	DNSServers []string
	Domain     string
	Lifetime   int
	Static     []types.DHCPStaticLease
}

// Seconds a lease may last: two minutes is the least dnsmasq takes.
const minDHCPLifetime, maxDHCPLifetime = 120, 31536000

var (
	hostLabelRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	hostNameRe  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
)

// dhcpSubnet reads the subnet a pool serves, IPv4 and written as a network,
// with room for a router and a host.
func dhcpSubnet(a types.ActionEntry) (*net.IPNet, error) {
	ip, n, err := net.ParseCIDR(a.CIDR)
	if err != nil || ip.To4() == nil || n.String() != a.CIDR {
		return nil, fmt.Errorf("%s: cidr is the IPv4 subnet the pool serves, like 192.168.1.0/24, got %q", a.Type, a.CIDR)
	}
	if ones, _ := n.Mask.Size(); ones > 30 || n.IP.Equal(net.IPv4zero) {
		return nil, fmt.Errorf("%s: %s has no room for a router and a host", a.Type, a.CIDR)
	}
	return n, nil
}

// dhcpHost is an address a host of the subnet may hold, neither its network
// address nor its broadcast one.
func dhcpHost(n *net.IPNet, s string) net.IP {
	ip := net.ParseIP(s).To4()
	if ip == nil || !n.Contains(ip) || ip.Equal(n.IP) {
		return nil
	}
	for i := range ip {
		if ip[i] != n.IP[i]|^n.Mask[i] {
			return ip
		}
	}
	return nil
}

func dhcpPool(a types.ActionEntry) (DHCPPool, error) {
	n, err := dhcpSubnet(a)
	if err != nil {
		return DHCPPool{}, err
	}
	fail := func(format string, args ...any) (DHCPPool, error) {
		return DHCPPool{}, fmt.Errorf(a.Type+": "+format, args...)
	}
	p := DHCPPool{Subnet: a.CIDR, Gateway: a.Gateway, DNSServers: a.DNSServers, Domain: a.DNSDomain, Lifetime: a.Lifetime}
	if (a.RangeStart == "") != (a.RangeEnd == "") {
		return fail("range_start and range_end go together")
	}
	if a.RangeStart != "" {
		start, end := dhcpHost(n, a.RangeStart), dhcpHost(n, a.RangeEnd)
		if start == nil || end == nil {
			return fail("the range %s to %s is not of hosts in %s", a.RangeStart, a.RangeEnd, a.CIDR)
		}
		if bytes.Compare(start, end) > 0 {
			return fail("range_start %s comes after range_end %s", a.RangeStart, a.RangeEnd)
		}
		p.RangeStart, p.RangeEnd = start.String(), end.String()
	}
	if a.Gateway != "" && dhcpHost(n, a.Gateway) == nil {
		return fail("gateway %s is not an address in %s", a.Gateway, a.CIDR)
	}
	for _, s := range a.DNSServers {
		if net.ParseIP(s).To4() == nil {
			return fail("dns_servers are IPv4 addresses, got %q", s)
		}
	}
	if a.DNSDomain != "" && !hostNameRe.MatchString(a.DNSDomain) {
		return fail("dns_domain must be a DNS name, got %q", a.DNSDomain)
	}
	if a.Lifetime != 0 && (a.Lifetime < minDHCPLifetime || a.Lifetime > maxDHCPLifetime) {
		return fail("lifetime must be between %d and %d seconds, got %d", minDHCPLifetime, maxDHCPLifetime, a.Lifetime)
	}
	seen := map[string]bool{}
	for _, l := range a.StaticLeases {
		if !hostLabelRe.MatchString(l.Hostname) {
			return fail("a static lease is named by a host name of letters, digits and hyphens, got %q", l.Hostname)
		}
		hw, err := net.ParseMAC(l.MAC)
		if err != nil || len(hw) != 6 {
			return fail("static lease %s: mac must be a MAC address, got %q", l.Hostname, l.MAC)
		}
		ip := dhcpHost(n, l.Address)
		if ip == nil {
			return fail("static lease %s: address %s is not of a host in %s", l.Hostname, l.Address, a.CIDR)
		}
		lease := types.DHCPStaticLease{Hostname: strings.ToLower(l.Hostname), MAC: hw.String(), Address: ip.String()}
		for _, v := range []string{lease.Hostname, lease.MAC, lease.Address} {
			if seen[v] {
				return fail("%s is in two static leases", v)
			}
			seen[v] = true
		}
		p.Static = append(p.Static, lease)
	}
	if p.RangeStart == "" && len(p.Static) == 0 {
		return fail("a pool hands out a range, static_leases or both")
	}
	return p, nil
}

func keyDHCPPool(a types.ActionEntry) string { return a.CIDR }

func init() {
	actions.Register[DHCPServerCapable](
		actions.Capability{ID: "DHCPServerCapable", Family: actions.FamilyServices, Label: "DHCP server", Description: "A node that hands out addresses on its LANs, with the gateway and the resolvers their hosts use, and keeps an address for the hosts it knows by MAC."},
		actions.Action[DHCPServerCapable]{Type: "dhcp_add_pool", Label: "Add pool", Params: actions.P(actions.CIDR, actions.RangeStart, actions.RangeEnd, actions.Gateway.Optional(), actions.DNSServers.Optional(), actions.DNSDomain.Optional(), actions.Lifetime, actions.StaticLeases), State: "dhcp_pool", Key: keyDHCPPool,
			Run: func(c DHCPServerCapable, a types.ActionEntry) ([][]string, error) {
				p, err := dhcpPool(a)
				if err != nil {
					return nil, err
				}
				return c.DHCPAddPool(p), nil
			}},
		actions.Action[DHCPServerCapable]{Type: "dhcp_remove_pool", Label: "Remove pool", Params: actions.P(actions.CIDR), State: "dhcp_pool", Key: keyDHCPPool, Clears: true,
			Run: func(c DHCPServerCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := dhcpSubnet(a); err != nil {
					return nil, err
				}
				return c.DHCPRemovePool(a.CIDR), nil
			}},
	)
}

// DHCPLeaseRow is a row of the dhcp_leases read: an address a host holds, in
// the pool of the subnet, for the seconds that remain.
func DHCPLeaseRow(address, mac, hostname, pool, state, remaining string) map[string]string {
	return map[string]string{"address": address, "mac": strings.ToLower(mac), "hostname": hostname, "pool": pool, "state": state, "remaining": remaining}
}

// SortDHCPLeases orders the leases by address, as numbers.
func SortDHCPLeases(rows Rows) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := net.ParseIP(rows[i]["address"]).To16(), net.ParseIP(rows[j]["address"]).To16()
		return bytes.Compare(a, b) < 0
	})
}
