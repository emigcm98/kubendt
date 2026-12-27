package freertr

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/capabilities"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

// ethernet1 is dual stack and in RIP, passive, ethernet2 has an IPv4 address and is
// out of it, ethernet3 has an IPv6 address alone.
const freertrRIPSample = "hostname r1\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n" +
	" router rip4 1 enable\r\n no router rip4 1 allow-tx\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n no shutdown\r\n exit\r\n!\r\n" +
	"router rip4 1\r\n vrf v1\r\n exit\r\n!\r\nend\r\n"

func TestFreeRtrRIPPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"an interface, the process made with it": {d.RIPAddInterface("ethernet1", false), "router rip4 1 / vrf v1 ; interface ethernet1 / router rip4 1 enable"},
		"RIPng is a process of its own":          {d.RIPAddInterface("ethernet1", true), "router rip6 1 / vrf v1 ; interface ethernet1 / router rip6 1 enable"},
		"leaving":                                {d.RIPRemoveInterface("ethernet1", false), "interface ethernet1 / no router rip4 1 enable"},
		"passive: it hears and does not send":    {d.RIPPassiveInterface("ethernet1", false), "interface ethernet1 / no router rip4 1 allow-tx"},
		"active":                                 {d.RIPRemovePassiveInterface("ethernet1", true), "interface ethernet1 / router rip6 1 allow-tx"},
		"static routes with a metric":            {d.RIPRedistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(5)}, false), freertrLabMapText + "router rip4 1 / vrf v1 / redistribute static route-map kubendt-lab metric 5"},
		"OSPFv3's routes into RIPng":             {d.RIPRedistribute(capabilities.Redistribution{Source: "ospf"}, true), "router rip6 1 / vrf v1 / redistribute ospf6 1"},
		"no redistribution":                      {d.RIPRemoveRedistribute("bgp", false), "router rip4 1 / vrf v1 / no redistribute bgp4 1"},
		"a network statement is not freeRtr's":   {d.RIPAddNetwork("10.0.0.0/24", false), ""},
		"nor timers of the process":              {d.RIPSetTimers(10, 60, 40, false), ""},
		"nor a default route of the process":     {d.RIPOriginateDefault(false), ""},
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

// An interface joins on the address of its family, one in it is not told
// again, and leaving one that is out sends nothing.
func TestFreeRtrRIPAgainstTheNode(t *testing.T) {
	on := func(kind, iface, family string) types.ActionEntry {
		return types.ActionEntry{Type: kind, Iface: iface, Family: family}
	}
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a new one":                         {on("rip_add_interface", "ethernet2", ""), "router rip4 1 / vrf v1 ; interface ethernet2 / router rip4 1 enable"},
		"one in it":                         {on("rip_add_interface", "ethernet1", "4"), ""},
		"RIPng beside RIP":                  {on("rip_add_interface", "ethernet1", "6"), "router rip6 1 / vrf v1 ; interface ethernet1 / router rip6 1 enable"},
		"leaving":                           {on("rip_remove_interface", "ethernet1", ""), "interface ethernet1 / no router rip4 1 enable"},
		"leaving what it is not in":         {on("rip_remove_interface", "ethernet2", ""), ""},
		"leaving RIPng, which it is not in": {on("rip_remove_interface", "ethernet1", "6"), ""},
		"its address's new mask keeps it":   {types.ActionEntry{Type: "set_ip", Iface: "ethernet1", CIDR: "10.0.1.1/16"}, "interface ethernet1 / ipv4 address 10.0.1.1 255.255.0.0 / router rip4 1 enable / no router rip4 1 allow-tx"},
	} {
		if got := freertrISISRows(t, freertrRIPSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

func TestFreeRtrRIPRefusesAndDeclines(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"RIP on an interface with no IPv4 address":   {types.ActionEntry{Type: "rip_add_interface", Iface: "ethernet3"}, "ethernet3 has no IPv4 address, which RIP runs on"},
		"RIPng on an interface with no IPv6 address": {types.ActionEntry{Type: "rip_add_interface", Iface: "ethernet2", Family: "6"}, "ethernet2 has no IPv6 address, which RIPng runs on"},
		"an interface the router has not":            {types.ActionEntry{Type: "rip_add_interface", Iface: "ethernet9"}, "no interface ethernet9"},
	} {
		if _, err := freertrFromConfig(parseFreertrConfig(freertrRIPSample), c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	kernel := types.ActionEntry{Type: "rip_redistribute", Redistribute: "kernel"}
	if err := freertrRefusal(kernel); err == nil || !d.ReadsNode(kernel) {
		t.Errorf("kernel routes are refused before the router is read: %v", err)
	}
	offered := map[string]bool{}
	for _, c := range actions.ForDriver(d) {
		for _, a := range c.Actions {
			offered[a.Type] = true
		}
	}
	for declined, word := range map[string]string{"rip_add_network": "rip_add_interface", "rip_remove_network": "rip_add_interface", "rip_set_timers": "each interface",
		"rip_remove_timers": "each interface", "rip_originate_default": "from an interface", "rip_remove_originate_default": "from an interface"} {
		if offered[declined] || !strings.Contains(d.DeclinesAction(declined), word) {
			t.Errorf("%s: offered %v, why: %q", declined, offered[declined], d.DeclinesAction(declined))
		}
	}
	for _, in := range []string{"rip_add_interface", "rip_remove_interface", "rip_passive_interface", "rip_redistribute"} {
		if !offered[in] {
			t.Errorf("%s is not offered", in)
		}
	}
	if !d.ReadsNode(types.ActionEntry{Type: "rip_add_interface"}) || d.ReadsNode(types.ActionEntry{Type: "rip_passive_interface"}) {
		t.Error("an interface joining is read from the router, a passive one is not")
	}
}
