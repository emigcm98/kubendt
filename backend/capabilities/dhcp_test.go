package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeDHCP struct{ got DHCPPool }

func (f *fakeDHCP) DHCPAddPool(p DHCPPool) [][]string {
	f.got = p
	return [][]string{{"add"}}
}

func (*fakeDHCP) DHCPRemovePool(subnet string) [][]string { return [][]string{{"remove", subnet}} }

func TestDHCPPoolAction(t *testing.T) {
	d, ok := actions.Lookup("dhcp_add_pool")
	if !ok {
		t.Fatal("dhcp_add_pool is not registered")
	}
	add := func(a types.ActionEntry) (DHCPPool, error) {
		a.Type = "dhcp_add_pool"
		if a.CIDR == "" {
			a.CIDR = "192.168.1.0/24"
		}
		if err := d.Validate(a); err != nil {
			return DHCPPool{}, err
		}
		f := &fakeDHCP{}
		_, err := d.Run(f, a)
		return f.got, err
	}
	lease := func(name, mac, addr string) types.DHCPStaticLease {
		return types.DHCPStaticLease{Hostname: name, MAC: mac, Address: addr}
	}
	for _, c := range []struct {
		a    types.ActionEntry
		want DHCPPool
	}{
		{types.ActionEntry{RangeStart: "192.168.1.100", RangeEnd: "192.168.1.199"}, DHCPPool{Subnet: "192.168.1.0/24", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.199"}},
		{types.ActionEntry{RangeStart: "192.168.1.1", RangeEnd: "192.168.1.254", Gateway: "192.168.1.1", DNSServers: []string{"192.168.1.1", "9.9.9.9"}, DNSDomain: "lab.example", Lifetime: 120,
			StaticLeases: []types.DHCPStaticLease{lease("Printer", "02:00:00:00:01:0A", "192.168.1.20")}},
			DHCPPool{Subnet: "192.168.1.0/24", RangeStart: "192.168.1.1", RangeEnd: "192.168.1.254", Gateway: "192.168.1.1", DNSServers: []string{"192.168.1.1", "9.9.9.9"}, Domain: "lab.example", Lifetime: 120,
				Static: []types.DHCPStaticLease{lease("printer", "02:00:00:00:01:0a", "192.168.1.20")}}},
		// Static leases alone, and the smallest subnet with a host in it.
		{types.ActionEntry{StaticLeases: []types.DHCPStaticLease{lease("a", "02:00:00:00:00:01", "192.168.1.5")}}, DHCPPool{Subnet: "192.168.1.0/24", Static: []types.DHCPStaticLease{lease("a", "02:00:00:00:00:01", "192.168.1.5")}}},
		{types.ActionEntry{CIDR: "10.0.0.4/30", RangeStart: "10.0.0.6", RangeEnd: "10.0.0.6"}, DHCPPool{Subnet: "10.0.0.4/30", RangeStart: "10.0.0.6", RangeEnd: "10.0.0.6"}},
	} {
		if got, err := add(c.a); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v:\n got  %+v, %v\n want %+v", c.a, got, err, c.want)
		}
	}
	whole := types.ActionEntry{RangeStart: "192.168.1.100", RangeEnd: "192.168.1.199"}
	with := func(f func(*types.ActionEntry)) types.ActionEntry {
		a := whole
		f(&a)
		return a
	}
	for _, c := range []struct {
		a    types.ActionEntry
		word string
	}{
		{types.ActionEntry{CIDR: "fd00::/64", RangeStart: "fd00::10", RangeEnd: "fd00::20"}, "IPv4 subnet"},
		{with(func(a *types.ActionEntry) { a.CIDR = "192.168.1.1/24" }), "IPv4 subnet"},
		{with(func(a *types.ActionEntry) { a.CIDR = "192.168.1.1" }), "IPv4 subnet"},
		{types.ActionEntry{CIDR: "10.0.0.0/31", RangeStart: "10.0.0.1", RangeEnd: "10.0.0.1"}, "no room"},
		{types.ActionEntry{CIDR: "0.0.0.0/8", RangeStart: "0.0.0.1", RangeEnd: "0.0.0.2"}, "no room"},
		{types.ActionEntry{}, "a range, static_leases or both"},
		{with(func(a *types.ActionEntry) { a.RangeEnd = "" }), "go together"},
		{with(func(a *types.ActionEntry) { a.RangeEnd = "192.168.2.5" }), "not of hosts in"},
		{with(func(a *types.ActionEntry) { a.RangeStart = "192.168.1.0" }), "not of hosts in"},
		{with(func(a *types.ActionEntry) { a.RangeEnd = "192.168.1.255" }), "not of hosts in"},
		{with(func(a *types.ActionEntry) { a.RangeStart, a.RangeEnd = "192.168.1.199", "192.168.1.100" }), "comes after"},
		{with(func(a *types.ActionEntry) { a.Gateway = "10.0.0.1" }), "gateway"},
		{with(func(a *types.ActionEntry) { a.DNSServers = []string{"fd00::1"} }), "IPv4 addresses"},
		{with(func(a *types.ActionEntry) { a.DNSDomain = "not a name" }), "DNS name"},
		{with(func(a *types.ActionEntry) { a.Lifetime = 119 }), "lifetime must be between"},
		{with(func(a *types.ActionEntry) {
			a.StaticLeases = []types.DHCPStaticLease{lease("a.b", "02:00:00:00:00:01", "192.168.1.5")}
		}), "host name"},
		{with(func(a *types.ActionEntry) {
			a.StaticLeases = []types.DHCPStaticLease{lease("a", "nope", "192.168.1.5")}
		}), "MAC address"},
		{with(func(a *types.ActionEntry) {
			a.StaticLeases = []types.DHCPStaticLease{lease("a", "02:00:00:00:00:01", "192.168.2.5")}
		}), "not of a host in"},
		{with(func(a *types.ActionEntry) {
			a.StaticLeases = []types.DHCPStaticLease{lease("a", "02:00:00:00:00:01", "192.168.1.5"), lease("b", "02:00:00:00:00:01", "192.168.1.6")}
		}), "two static leases"},
		{with(func(a *types.ActionEntry) {
			a.StaticLeases = []types.DHCPStaticLease{lease("a", "02:00:00:00:00:01", "192.168.1.5"), lease("A", "02:00:00:00:00:02", "192.168.1.6")}
		}), "two static leases"},
	} {
		if _, err := add(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%+v: got %v, want an error with %q", c.a, err, c.word)
		}
	}

	rm, _ := actions.Lookup("dhcp_remove_pool")
	if cmds, err := rm.Run(&fakeDHCP{}, types.ActionEntry{Type: "dhcp_remove_pool", CIDR: "192.168.1.0/24"}); err != nil || !reflect.DeepEqual(cmds, [][]string{{"remove", "192.168.1.0/24"}}) {
		t.Errorf("remove: got %q, %v", cmds, err)
	}
	if _, err := rm.Run(&fakeDHCP{}, types.ActionEntry{Type: "dhcp_remove_pool", CIDR: "192.168.1.7/24"}); err == nil {
		t.Error("remove took an address for a subnet")
	}
	// A pool is one piece of state by its subnet, which the removal clears.
	key := types.ActionEntry{CIDR: "10.0.0.0/24"}
	if d.State != "dhcp_pool" || rm.State != "dhcp_pool" || !rm.Clears || d.StateKey(key) != "10.0.0.0/24" || rm.StateKey(key) != d.StateKey(key) {
		t.Errorf("state: add %q key %q, remove %q key %q clears %v", d.State, d.StateKey(key), rm.State, rm.StateKey(key), rm.Clears)
	}
}

func TestSortDHCPLeases(t *testing.T) {
	rows := Rows{DHCPLeaseRow("192.168.1.100", "AA:BB:CC:00:00:01", "a", "192.168.1.0/24", "active", "60"), DHCPLeaseRow("192.168.1.20", "aa:bb:cc:00:00:02", "b", "192.168.1.0/24", "active", "60"), DHCPLeaseRow("10.0.0.5", "aa:bb:cc:00:00:03", "", "10.0.0.0/24", "active", "")}
	SortDHCPLeases(rows)
	if got := []string{rows[0]["address"], rows[1]["address"], rows[2]["address"]}; !reflect.DeepEqual(got, []string{"10.0.0.5", "192.168.1.20", "192.168.1.100"}) {
		t.Errorf("order: %v", got)
	}
	if rows[2]["mac"] != "aa:bb:cc:00:00:01" {
		t.Errorf("mac not lowered: %q", rows[2]["mac"])
	}
}
