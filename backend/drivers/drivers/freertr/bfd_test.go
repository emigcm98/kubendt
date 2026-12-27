package freertr

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/capabilities"
	"kubendt/types"
)

// ethernet1 is dual stack, in OSPF, OSPFv3 and IS-IS, with BFD timers for IPv4
// and OSPF asking for a session. ethernet2 has an IPv4 address and is in OSPF,
// ethernet3 an IPv6 one alone, ethernet4 is in IS-IS and dual stack with no timers.
const freertrBFDSample = "hostname r1\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n ipv4 bfd 100 100 4\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n" +
	" router ospf4 1 enable\r\n router ospf4 1 area 0\r\n router ospf4 1 bfd\r\n router ospf6 1 enable\r\n router ospf6 1 area 0\r\n router isis4 1 enable\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.0\r\n router ospf4 1 enable\r\n router ospf4 1 area 0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n ipv6 bfd 300 300 3\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet4\r\n vrf forwarding v1\r\n ipv4 address 10.0.4.1 255.255.255.0\r\n ipv6 address fd00:4::1 ffff:ffff:ffff:ffff::\r\n router isis4 1 enable\r\n router isis4 1 other-enable\r\n no shutdown\r\n exit\r\n!\r\n" +
	"router isis4 1\r\n vrf v1\r\n is-type level2\r\n exit\r\n!\r\nend\r\n"

func TestFreeRtrBFDPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"an interface's timers":        {d.BFDSetInterface("ethernet1", capabilities.BFDTimers{Transmit: 100, Receive: 100, Multiplier: 4}), "interface ethernet1 / ipv4 bfd 100 100 4"},
		"the catalogue's where none":   {d.BFDSetInterface("ethernet1", capabilities.BFDTimers{Multiplier: 5}), "interface ethernet1 / ipv4 bfd 300 300 5"},
		"no timers":                    {d.BFDRemoveInterface("ethernet1"), "interface ethernet1 / no ipv4 bfd"},
		"ospf, the timers it needs":    {d.OSPFSetBFD("ethernet1"), "interface ethernet1 / ipv4 bfd 300 300 3 / router ospf4 1 bfd"},
		"ospfv3 on the IPv6 ones":      {d.OSPF6SetBFD("ethernet1"), "interface ethernet1 / ipv6 bfd 300 300 3 / router ospf6 1 bfd"},
		"isis":                         {d.ISISSetBFD("ethernet1"), "interface ethernet1 / ipv4 bfd 300 300 3 / router isis4 1 bfd"},
		"no ospf session":              {d.OSPFRemoveBFD("ethernet1"), "interface ethernet1 / no router ospf4 1 bfd"},
		"no ospfv3 session":            {d.OSPF6RemoveBFD("ethernet1"), "interface ethernet1 / no router ospf6 1 bfd"},
		"no isis session":              {d.ISISRemoveBFD("ethernet1"), "interface ethernet1 / no router isis4 1 bfd"},
		"a profile is not freeRtr's":   {d.BFDSetProfile(capabilities.BFDProfile{Name: "fast", Transmit: 100}), ""},
		"nor its removal":              {d.BFDRemoveProfile("fast"), ""},
		"a subinterface's by its name": {d.BFDSetInterface("ethernet1.10", capabilities.BFDTimers{Transmit: 50, Receive: 50, Multiplier: 3}), "interface ethernet1.10 / ipv4 bfd 50 50 3"},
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

// The timers go to every family the interface has, a family with none takes
// the other's, and a protocol that already asks is not told again.
func TestFreeRtrBFDAgainstTheNode(t *testing.T) {
	set := func(iface string, tx, rx, mult int) types.ActionEntry {
		return types.ActionEntry{Type: "bfd_set_interface", Iface: iface, TransmitInterval: tx, ReceiveInterval: rx, DetectMultiplier: mult}
	}
	on := func(kind, iface string) types.ActionEntry { return types.ActionEntry{Type: kind, Iface: iface} }
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"timers on both families":             {set("ethernet1", 200, 200, 3), "interface ethernet1 / ipv4 bfd 200 200 3 / ipv6 bfd 200 200 3"},
		"on the one family there is":          {set("ethernet3", 0, 0, 5), "interface ethernet3 / ipv6 bfd 300 300 5"},
		"ospf that asks already":              {on("ospf_set_bfd", "ethernet1"), ""},
		"ospf where nothing is":               {on("ospf_set_bfd", "ethernet2"), "interface ethernet2 / ipv4 bfd 300 300 3 / router ospf4 1 bfd"},
		"ospfv3 takes the IPv4 timers":        {on("ospf6_set_bfd", "ethernet1"), "interface ethernet1 / ipv6 bfd 100 100 4 / router ospf6 1 bfd"},
		"isis, a session a family":            {on("isis_set_bfd", "ethernet4"), "interface ethernet4 / ipv4 bfd 300 300 3 / ipv6 bfd 300 300 3 / router isis4 1 bfd"},
		"isis beside timers that are there":   {on("isis_set_bfd", "ethernet1"), "interface ethernet1 / ipv6 bfd 100 100 4 / router isis4 1 bfd"},
		"a session taken off":                 {on("ospf_remove_bfd", "ethernet1"), "interface ethernet1 / no router ospf4 1 bfd"},
		"one that is not there":               {on("ospf6_remove_bfd", "ethernet1"), ""},
		"timers off under a protocol's ask":   {on("bfd_remove_interface", "ethernet1"), "interface ethernet1 / ipv4 bfd 300 300 3"},
		"timers off where nobody asks":        {on("bfd_remove_interface", "ethernet3"), "interface ethernet3 / no ipv6 bfd"},
		"timers off where there are none":     {on("bfd_remove_interface", "ethernet2"), ""},
		"an address's new mask keeps them":    {types.ActionEntry{Type: "set_ip", Iface: "ethernet1", CIDR: "10.0.1.1/16"}, "interface ethernet1 / ipv4 address 10.0.1.1 255.255.0.0 / ipv4 bfd 100 100 4 / router ospf4 1 enable / router ospf4 1 area 0 / router ospf4 1 bfd / router isis4 1 enable"},
		"an interface that is gone, removing": {on("isis_remove_bfd", "ethernet9"), ""},
	} {
		if got := freertrISISRows(t, freertrBFDSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

func TestFreeRtrBFDRefusesAndDeclines(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a session on an interface outside the protocol": {types.ActionEntry{Type: "ospf6_set_bfd", Iface: "ethernet2"}, "ethernet2 is not in OSPFv3"},
		"one outside is-is":                  {types.ActionEntry{Type: "isis_set_bfd", Iface: "ethernet2"}, "ethernet2 is not in IS-IS"},
		"an interface the router has not":    {types.ActionEntry{Type: "ospf_set_bfd", Iface: "ethernet9"}, "no interface ethernet9"},
		"timers for an interface it has not": {types.ActionEntry{Type: "bfd_set_interface", Iface: "ethernet9", TransmitInterval: 100}, "no interface ethernet9"},
	} {
		if _, err := freertrFromConfig(parseFreertrConfig(freertrBFDSample), c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	noAddress := strings.Replace(freertrBFDSample, " ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n ipv6 bfd 300 300 3\r\n", "", 1)
	if _, err := freertrFromConfig(parseFreertrConfig(noAddress), types.ActionEntry{Type: "bfd_set_interface", Iface: "ethernet3", TransmitInterval: 100}); err == nil || !strings.Contains(err.Error(), "ethernet3 has no address") {
		t.Errorf("timers on an interface with no address: %v", err)
	}
	offered := map[string]bool{}
	for _, c := range actions.ForDriver(d) {
		for _, a := range c.Actions {
			offered[a.Type] = true
		}
	}
	for _, kind := range []string{"bfd_set_profile", "bfd_remove_profile"} {
		if offered[kind] || !strings.Contains(d.DeclinesAction(kind), "bfd_set_interface") {
			t.Errorf("%s: offered %v, why %q", kind, offered[kind], d.DeclinesAction(kind))
		}
	}
	for _, kind := range []string{"bfd_set_interface", "bfd_remove_interface", "ospf_set_bfd", "ospf6_remove_bfd", "isis_set_bfd"} {
		if !offered[kind] || !d.ReadsNode(types.ActionEntry{Type: kind, Iface: "ethernet1"}) {
			t.Errorf("%s is offered %v and read from the router %v", kind, offered[kind], d.ReadsNode(types.ActionEntry{Type: kind}))
		}
	}
}

// A protocol's neighbours on the interface are restarted, each by the words
// its own clear takes.
func TestFreeRtrBFDClears(t *testing.T) {
	ospf := []map[string]string{
		{"interface": "ethernet1", "area": "0", "address": "10.0.1.2", "state": "full"},
		{"interface": "ethernet1", "area": "0", "address": "10.0.1.3", "state": "full"},
		{"interface": "ethernet2", "area": "5", "address": "10.0.2.2", "state": "full"},
	}
	isis := []map[string]string{{"interface": "ethernet1", "level": "2", "ip address": "10.0.1.2", "other address": "fe80::2", "state": "up"}}
	for name, c := range map[string]struct {
		action    types.ActionEntry
		neighbors []map[string]string
		want      string
	}{
		"ospf, the two on the interface": {types.ActionEntry{Type: "ospf_set_bfd", Iface: "ethernet1"}, ospf, "do clear ipv4 ospf 1 0 10.0.1.2 ; do clear ipv4 ospf 1 0 10.0.1.3"},
		"ospf in another area":           {types.ActionEntry{Type: "ospf_remove_bfd", Iface: "ethernet2"}, ospf, "do clear ipv4 ospf 1 5 10.0.2.2"},
		"ospfv3":                         {types.ActionEntry{Type: "ospf6_set_bfd", Iface: "ethernet1"}, []map[string]string{{"interface": "ethernet1", "area": "0", "address": "fe80::2"}}, "do clear ipv6 ospf 1 0 fe80::2"},
		"isis, by address and level":     {types.ActionEntry{Type: "isis_set_bfd", Iface: "ethernet1"}, isis, "do clear ipv4 isis 1 10.0.1.2 2"},
		"an interface with no neighbour": {types.ActionEntry{Type: "ospf_set_bfd", Iface: "ethernet3"}, ospf, ""},
	} {
		var rows []string
		for _, r := range freertrBFDClears(c.action, c.neighbors) {
			rows = append(rows, strings.Join(r, " "))
		}
		if got := strings.Join(rows, " ; "); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

func TestFreeRtrBFDRows(t *testing.T) {
	cfg := parseFreertrConfig(freertrBFDSample)
	sessions := freertrTable("interface;address;state;timeout;uptime;clients\r\nethernet1;10.0.1.2;up;400;00:01:03;ospf\r\nethernet1;10.0.1.3;down;10000;00:00:09;ospf\r\n")
	rows := freertrBFDRows(cfg, sessions, false)
	want := []map[string]string{
		{"peer": "10.0.1.2", "interface": "ethernet1", "state": "up", "uptime": "63s", "transmit": "100", "receive": "100", "multiplier": "4"},
		{"peer": "10.0.1.3", "interface": "ethernet1", "state": "down", "uptime": "", "transmit": "100", "receive": "100", "multiplier": "4"},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows: %v", rows)
	}
	for i, w := range want {
		for k, v := range w {
			if rows[i][k] != v {
				t.Errorf("row %d: %s is %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
}
