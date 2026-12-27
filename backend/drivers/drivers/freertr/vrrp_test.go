package freertr

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

// ethernet1 runs group 10 at priority 200, ethernet2 has an IPv4 address and no group,
// ethernet3 has an IPv6 address alone.
const freertrVRRPSample = "hostname r1\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n ipv4 vrrp address 10.0.1.254\r\n ipv4 vrrp group 10\r\n" +
	" ipv4 vrrp mac-address 0000.5e00.010a\r\n ipv4 vrrp version 2\r\n ipv4 vrrp timer 2000 6000\r\n ipv4 vrrp priority 200\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n no shutdown\r\n exit\r\n!\r\nend\r\n"

func TestFreeRtrVRRPPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	v := " / ipv4 vrrp "
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"a group with its values": {d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "ethernet1", VRID: 10, Addresses: []string{"10.0.1.254"}, Priority: 200, Interval: 2}),
			"interface ethernet1" + v + "address 10.0.1.254" + v + "group 10" + v + "version 2" + v + "timer 2000 6000" + v + "priority 200"},
		"freeRtr's own by value": {d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "ethernet1.20", VRID: 1, Addresses: []string{"10.0.20.254"}}),
			"interface ethernet1.20" + v + "address 10.0.20.254" + v + "group 1" + v + "version 2" + v + "timer 1000 3000" + v + "priority 100"},
		"no group": {d.VRRPRemoveGroup("ethernet1", 10), "interface ethernet1 / no ipv4 vrrp address"},
	} {
		var rows []string
		for _, r := range c.got {
			rows = append(rows, strings.Join(r, " "))
		}
		if got := strings.Join(rows, " ; "); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

// A group that is there keeps its address line, which sent again makes the
// router give the address up, and a removal names the group the interface runs.
func TestFreeRtrVRRPAgainstTheNode(t *testing.T) {
	group := func(iface string, vrid int, address string, priority *int) types.ActionEntry {
		return types.ActionEntry{Type: "vrrp_add_group", Iface: iface, VRID: vrid, Addresses: []string{address}, Priority: priority}
	}
	gone := func(iface string, vrid int) types.ActionEntry {
		return types.ActionEntry{Type: "vrrp_remove_group", Iface: iface, VRID: vrid}
	}
	v := " / ipv4 vrrp "
	settings := v + "version 2" + v + "timer 1000 3000" + v + "priority "
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a new group":                {group("ethernet2", 20, "10.0.2.254", nil), "interface ethernet2" + v + "address 10.0.2.254" + v + "group 20" + settings + "100"},
		"new values for one there":   {group("ethernet1", 10, "10.0.1.254", ptr.To(150)), "interface ethernet1" + settings + "150"},
		"another address for it":     {group("ethernet1", 10, "10.0.1.253", ptr.To(200)), "interface ethernet1" + v + "address 10.0.1.253" + settings + "200"},
		"the group removed":          {gone("ethernet1", 10), "interface ethernet1 / no ipv4 vrrp address"},
		"a group it does not run":    {gone("ethernet1", 20), ""},
		"none on the interface":      {gone("ethernet2", 10), ""},
		"an interface that is gone":  {gone("ethernet9", 10), ""},
		"its address follows a mask": {types.ActionEntry{Type: "set_ip", Iface: "ethernet1", CIDR: "10.0.1.1/16"}, "interface ethernet1 / ipv4 address 10.0.1.1 255.255.0.0" + v + "address 10.0.1.254" + v + "group 10" + v + "mac-address 0000.5e00.010a" + v + "version 2" + v + "timer 2000 6000" + v + "priority 200"},
	} {
		if got := freertrISISRows(t, freertrVRRPSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

func TestFreeRtrVRRPRefuses(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	group := types.ActionEntry{Type: "vrrp_add_group", Iface: "ethernet1", VRID: 20, Addresses: []string{"10.0.1.254"}}
	on := func(iface string) types.ActionEntry {
		g := group
		g.Iface = iface
		return g
	}
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a second group on an interface":    {group, "ethernet1 has group 10"},
		"an interface with no IPv4 address": {on("ethernet3"), "ethernet3 has no IPv4 address"},
		"an interface the router has not":   {on("ethernet9"), "no interface ethernet9"},
	} {
		if _, err := freertrFromConfig(parseFreertrConfig(freertrVRRPSample), c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	two, held := group, group
	two.Addresses = []string{"10.0.1.254", "10.0.1.253"}
	held.NoPreempt = true
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"two addresses":        {two, "one address in freeRtr and 2 were given"},
		"an address held back": {held, "has no no_preempt"},
	} {
		if err := freertrRefusal(c.action); err == nil || !strings.Contains(err.Error(), c.want) || !d.ReadsNode(c.action) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFreeRtrVRRPRow(t *testing.T) {
	block, _ := parseFreertrConfig(freertrVRRPSample).iface("ethernet1")
	shown := func(ready, more string) string {
		return "category;value;;\r\nname;ethernet1;;\r\nready;" + ready + ";;\r\naddr;10.0.1.1;;\r\n" + more + "cntr;tx=1(1) rx=1(1) drp=0(0);;\r\n"
	}
	holds := "additional;10.0.1.254;0000.5e00.010a;false\r\n"
	for state, text := range map[string]string{
		"Master": shown("true", holds),
		"Backup": shown("true", ""),
		"Down":   shown("false", holds),
	} {
		row := freertrVRRPRow("ethernet1", block, text)
		want := capabilities.VRRPGroupRow("ethernet1", "10", state, "200", []string{"10.0.1.254"}, "2", true)
		for k, v := range want {
			if row[k] != v {
				t.Errorf("%s: %s is %q, want %q", state, k, row[k], v)
			}
		}
	}
}
