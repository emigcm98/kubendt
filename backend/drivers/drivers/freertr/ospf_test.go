package freertr

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/capabilities"
	"kubendt/types"
)

// A router with an OSPFv3 process, one interface in it with its own timers
// and one with an IPv6 address that has not joined.
const freertrOSPFSample = "hostname r1\r\n!\r\n" +
	"interface loopback0\r\n vrf forwarding v1\r\n ipv4 address 1.1.1.1 255.255.255.255\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n ipv6 host-static fd00:1::9 0200.0000.0109\r\n" +
	" router ospf6 1 enable\r\n router ospf6 1 area 0\r\n router ospf6 1 passive\r\n router ospf6 1 network broadcast\r\n router ospf6 1 cost 25\r\n router ospf6 1 priority 1\r\n" +
	" router ospf6 1 ttl-security 1\r\n router ospf6 1 hello-time 5000\r\n router ospf6 1 dead-time 20000\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv6 address fd00:2::1 ffff:ffff:ffff:ffff::\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv4 address 10.0.3.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"router ospf6 1\r\n vrf v1\r\n router-id 1.1.1.1\r\n traffeng-id ::\r\n area 0 enable\r\n area 5 enable\r\n area 5 default-originate\r\n exit\r\n!\r\nend\r\n"

// The row that makes the map a redistribution of connected or static routes
// goes through, as the tests print it ahead of the redistribution's own.
const freertrLabMapText = "route-map kubendt-lab / sequence 10 action deny / sequence 10 match interface ethernet0 / sequence 20 action permit ; "

// The pod's own network and default route are connected and static routes
// to freeRtr, so those two sources go through the map and a protocol's
// routes, which never leave by the pod's interface, do not.
func TestFreeRtrRedistributionLeavesThePodOut(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"connected into OSPF":       {d.OSPFRedistribute(capabilities.Redistribution{Source: "connected"}), freertrLabMapText + "router ospf4 1 / vrf v1 / redistribute connected route-map kubendt-lab"},
		"static into RIPng":         {d.RIPRedistribute(capabilities.Redistribution{Source: "static"}, true), freertrLabMapText + "router rip6 1 / vrf v1 / redistribute static route-map kubendt-lab"},
		"connected on IS-IS's IPv6": {d.ISISRedistribute(capabilities.Redistribution{Source: "connected"}, "level-2", true), freertrLabMapText + "router isis4 1 / vrf v1 / afi-other redistribute connected route-map kubendt-lab"},
		"RIP's routes into OSPF":    {d.OSPFRedistribute(capabilities.Redistribution{Source: "rip"}), "router ospf4 1 / vrf v1 / redistribute rip4 1"},
		"taken back by its source":  {d.OSPFRemoveRedistribute("static"), "router ospf4 1 / vrf v1 / no redistribute static"},
		"and so from RIP":           {d.RIPRemoveRedistribute("connected", false), "router rip4 1 / vrf v1 / no redistribute connected"},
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

func freertrOSPFRows(t *testing.T, sample string, a types.ActionEntry) string {
	t.Helper()
	rows, err := freertrFromConfig(parseFreertrConfig(sample), a)
	if err != nil {
		t.Fatalf("%s: %v", a.Type, err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, strings.Join(r, " "))
	}
	return strings.Join(out, " ; ")
}

// What an OSPFv3 action sends to a router that holds nothing of it.
func TestFreeRtrOSPF6PlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	metric := 50
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"router id":         {d.OSPF6SetRouterID("1.1.1.1"), "router ospf6 1 / vrf v1 / router-id 1.1.1.1"},
		"no router id":      {d.OSPF6RemoveRouterID(), "router ospf6 1 / vrf v1 / router-id 0.0.0.0"},
		"an interface":      {d.OSPF6AddInterface("ethernet1", "0.0.0.5"), "router ospf6 1 / vrf v1 / area 5 enable ; interface ethernet1 / router ospf6 1 enable / router ospf6 1 area 5 / router ospf6 1 network broadcast / router ospf6 1 priority 1 / router ospf6 1 ttl-security 1"},
		"it leaves":         {d.OSPF6RemoveInterface("ethernet1", "0"), "interface ethernet1 / no router ospf6 1 enable"},
		"passive":           {d.OSPF6PassiveInterface("ethernet1"), "interface ethernet1 / router ospf6 1 passive"},
		"active":            {d.OSPF6RemovePassiveInterface("ethernet1"), "interface ethernet1 / no router ospf6 1 passive"},
		"redistribute":      {d.OSPF6Redistribute(capabilities.Redistribution{Source: "static", Metric: &metric}), freertrLabMapText + "router ospf6 1 / vrf v1 / redistribute static route-map kubendt-lab metric 50"},
		"redistribute rip":  {d.OSPF6Redistribute(capabilities.Redistribution{Source: "ripng"}), "router ospf6 1 / vrf v1 / redistribute rip6 1"},
		"no redistribution": {d.OSPF6RemoveRedistribute("bgp"), "router ospf6 1 / vrf v1 / no redistribute bgp6 1"},
		"cost":              {d.OSPF6SetCost("ethernet1", 25), "interface ethernet1 / router ospf6 1 cost 25"},
		"no cost":           {d.OSPF6RemoveCost("ethernet1"), "interface ethernet1 / no router ospf6 1 cost"},
		"priority back":     {d.OSPF6RemovePriority("ethernet1"), "interface ethernet1 / router ospf6 1 priority 1"},
		"timers":            {d.OSPF6SetTimers("ethernet1", 5, 20), "interface ethernet1 / router ospf6 1 hello-time 5000 / router ospf6 1 dead-time 20000"},
		"timers back":       {d.OSPF6RemoveTimers("ethernet1"), "interface ethernet1 / router ospf6 1 hello-time 10000 / router ospf6 1 dead-time 40000"},
		"point to point":    {d.OSPF6SetNetworkType("ethernet1", "point-to-point"), "interface ethernet1 / router ospf6 1 network point2point"},
		"network type back": {d.OSPF6RemoveNetworkType("ethernet1"), "interface ethernet1 / router ospf6 1 network broadcast"},
		"a stub area":       {d.OSPF6SetAreaType("1", "totally-stub"), "router ospf6 1 / vrf v1 / area 1 enable / area 1 stub"},
		"a normal area":     {d.OSPF6RemoveAreaType("0.0.0.1", "totally-nssa"), "router ospf6 1 / vrf v1 / no area 1 nssa"},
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

func TestFreeRtrOSPF6AgainstTheNode(t *testing.T) {
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"an interface joins an area that is there": {types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet2", OSPFArea: "0"},
			"interface ethernet2 / router ospf6 1 enable / router ospf6 1 area 0 / router ospf6 1 network broadcast / router ospf6 1 priority 1 / router ospf6 1 ttl-security 1"},
		"and one that is not": {types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet2", OSPFArea: "0.0.0.7"},
			"router ospf6 1 / vrf v1 / area 7 enable ; interface ethernet2 / router ospf6 1 enable / router ospf6 1 area 7 / router ospf6 1 network broadcast / router ospf6 1 priority 1 / router ospf6 1 ttl-security 1"},
		"one that is in moves with its settings": {types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet1", OSPFArea: "5"}, "interface ethernet1 / router ospf6 1 area 5"},
		"one that is in its area":                {types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet1", OSPFArea: "0"}, ""},
		"a default route in the areas without":   {types.ActionEntry{Type: "ospf6_originate_default"}, "router ospf6 1 / vrf v1 / area 0 default-originate"},
		"and out of the ones with":               {types.ActionEntry{Type: "ospf6_remove_originate_default"}, "router ospf6 1 / vrf v1 / no area 5 default-originate"},
		"a type change takes the timers along": {types.ActionEntry{Type: "ospf6_set_network_type", Iface: "ethernet1", NetworkType: "point-to-point"},
			"interface ethernet1 / router ospf6 1 network point2point / router ospf6 1 hello-time 5000 / router ospf6 1 dead-time 20000"},
		"an interface in it leaves":             {types.ActionEntry{Type: "ospf6_remove_interface", Iface: "ethernet1", OSPFArea: "0"}, "interface ethernet1 / no router ospf6 1 enable"},
		"one that is not has nothing to leave":  {types.ActionEntry{Type: "ospf6_remove_interface", Iface: "ethernet2", OSPFArea: "0"}, ""},
		"nor has OSPF for IPv4 on the same one": {types.ActionEntry{Type: "ospf_remove_interface", Iface: "ethernet1", OSPFArea: "0"}, ""},
		"the type reset":                        {types.ActionEntry{Type: "ospf6_remove_network_type", Iface: "ethernet2"}, "interface ethernet2 / router ospf6 1 network broadcast"},
		"an area that is there":                 {types.ActionEntry{Type: "ospf6_set_area_type", OSPFArea: "5", AreaType: "totally-stub"}, "router ospf6 1 / vrf v1 / area 5 stub"},
		"an area that is not":                   {types.ActionEntry{Type: "ospf6_set_area_type", OSPFArea: "9", AreaType: "totally-nssa"}, "router ospf6 1 / vrf v1 / area 9 enable / area 9 nssa"},
		"its address with a new mask puts OSPFv3 back": {types.ActionEntry{Type: "set_ip", Iface: "ethernet1", CIDR: "fd00:1::1/48"},
			"interface ethernet1 / ipv6 address fd00:1::1 ffff:ffff:ffff:: / ipv6 host-static fd00:1::9 0200.0000.0109 / router ospf6 1 enable / router ospf6 1 area 0 / router ospf6 1 passive / router ospf6 1 network broadcast / router ospf6 1 cost 25 / router ospf6 1 priority 1 / router ospf6 1 ttl-security 1 / router ospf6 1 hello-time 5000 / router ospf6 1 dead-time 20000"},
	} {
		if got := freertrOSPFRows(t, freertrOSPFSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
	cfg := parseFreertrConfig(freertrOSPFSample)
	for name, c := range map[string]struct {
		cfg    freertrConfig
		action types.ActionEntry
		want   string
	}{
		"an interface with no IPv6 address": {cfg, types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet3", OSPFArea: "0"}, "no IPv6 address"},
		"an interface it has not":           {cfg, types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet9", OSPFArea: "0"}, "no interface ethernet9"},
		"a default route with no area":      {parseFreertrConfig("router ospf6 1\r\n vrf v1\r\n router-id 1.1.1.1\r\n exit\r\n"), types.ActionEntry{Type: "ospf6_originate_default"}, "no OSPFv3 area yet"},
	} {
		if _, err := freertrFromConfig(c.cfg, c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What freeRtr cannot do is refused before the router is read, with why, and
// what it has no way to do at all is not offered.
func TestFreeRtrOSPF6RefusesAndDeclines(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"kernel routes":     {types.ActionEntry{Type: "ospf6_redistribute", Redistribute: "kernel"}, "no kernel routes"},
		"external type 2":   {types.ActionEntry{Type: "ospf6_redistribute", Redistribute: "static", MetricType: 2}, "external type 1"},
		"a plain stub area": {types.ActionEntry{Type: "ospf6_set_area_type", OSPFArea: "1", AreaType: "stub"}, "totally-stub"},
	} {
		if !d.ReadsNode(c.action) {
			t.Errorf("%s is not held back for its turn", name)
		}
		if _, err := d.CommandsFromNode("ns", "pod", c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d.ReadsNode(types.ActionEntry{Type: "ospf6_redistribute", Redistribute: "static", MetricType: 1}) || d.ReadsNode(types.ActionEntry{Type: "ospf6_set_cost", Iface: "ethernet1"}) {
		t.Error("an action that needs no read is held back")
	}
	offered := map[string]bool{}
	for _, c := range actions.ForDriver(d) {
		for _, a := range c.Actions {
			offered[a.Type] = true
		}
	}
	for _, declined := range []string{"ospf6_mtu_ignore", "ospf6_add_area_range"} {
		if offered[declined] || d.DeclinesAction(declined) == "" {
			t.Errorf("%s is offered", declined)
		}
	}
	if !offered["ospf6_add_interface"] || !offered["ospf6_set_area_type"] || offered["ospf_add_network"] {
		t.Errorf("offered: %v", offered)
	}
}

func TestFreeRtrOSPF6Interfaces(t *testing.T) {
	got := freertrOSPF3.ifaces(parseFreertrConfig(freertrOSPFSample))
	want := []map[string]string{{"interface": "ethernet1", "address": "fd00:1::1/64", "area": "0", "state": "", "cost": "25", "priority": "1", "hello": "5", "dead": "20", "passive": "yes", "network_type": "broadcast"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if area := freertrArea("0.0.1.0"); area != "256" || freertrArea(" 7 ") != "7" {
		t.Errorf("areas: %s, %s", area, freertrArea(" 7 "))
	}
}

// freeRtr picks no router id and forms no adjacency without one, so the
// first interface to join brings the process one, as other routers choose
// theirs.
func TestFreeRtrPicksARouterID(t *testing.T) {
	join := types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet1", OSPFArea: "0"}
	joined := " / vrf v1 / router-id %s / area 0 enable ; interface ethernet1 / router ospf6 1 enable / router ospf6 1 area 0 / router ospf6 1 network broadcast / router ospf6 1 priority 1 / router ospf6 1 ttl-security 1"
	ethernet1 := "interface ethernet1\r\n macaddr 0200.0a0b.0c0d\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n ipv4 secondary-network 10.0.9.1 255.255.255.0\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n exit\r\n"
	for name, c := range map[string]struct{ config, id string }{
		"a loopback's address before any other": {ethernet1 + "interface loopback0\r\n vrf forwarding v1\r\n ipv4 address 1.1.1.1 255.255.255.255\r\n exit\r\ninterface loopback1\r\n ipv4 address 1.1.1.9 255.255.255.255\r\n exit\r\n", "1.1.1.9"},
		"the interface's MAC with no loopback":  {ethernet1, "10.11.12.13"},
		"a process whose id is zeros":           {ethernet1 + "router ospf6 1\r\n vrf v1\r\n router-id 0.0.0.0\r\n exit\r\n", "10.11.12.13"},
		"the interface's MAC with no IPv4":      {"interface ethernet0\r\n macaddr 0200.0000.0001\r\n ipv4 address 10.244.1.7 255.255.255.0\r\n exit\r\ninterface ethernet1\r\n macaddr 0200.0a0b.0c0d\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n exit\r\n", "10.11.12.13"},
	} {
		if got, want := freertrOSPFRows(t, c.config, join), "router ospf6 1"+strings.Replace(joined, "%s", c.id, 1); got != want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, want)
		}
	}
	// One that was set stays, and taking it away goes back to the picked one.
	if got := freertrOSPFRows(t, freertrOSPFSample, types.ActionEntry{Type: "ospf6_add_interface", Iface: "ethernet2", OSPFArea: "0"}); strings.Contains(got, "router-id") {
		t.Errorf("a process with a router id got another: %s", got)
	}
	if got := freertrOSPFRows(t, freertrOSPFSample, types.ActionEntry{Type: "ospf6_remove_router_id"}); got != "router ospf6 1 / vrf v1 / router-id 1.1.1.1" {
		t.Errorf("the router id removed: %s", got)
	}
	if id := freertrRouterID(parseFreertrConfig("hostname r1\r\n")); id != "0.0.0.0" {
		t.Errorf("a router with no interface: %s", id)
	}
}

// A router with OSPF for IPv4: an interface in it with a key and its own
// timers on a network with no broadcast, one that has not joined, one with
// no IPv4 address.
const freertrOSPF2Sample = "hostname r1\r\n!\r\n" +
	"interface loopback0\r\n vrf forwarding v1\r\n ipv4 address 1.1.1.1 255.255.255.255\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n" +
	" router ospf4 1 enable\r\n router ospf4 1 area 0\r\n router ospf4 1 network nonbroadcast\r\n router ospf4 1 priority 1\r\n router ospf4 1 ttl-security 1\r\n" +
	" router ospf4 1 hello-time 7000\r\n router ospf4 1 dead-time 120000\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n no shutdown\r\n exit\r\n!\r\n" +
	"router ospf4 1\r\n vrf v1\r\n router-id 1.1.1.1\r\n traffeng-id 0.0.0.0\r\n area 0 enable\r\n no area 0 hostname\r\n exit\r\n!\r\nend\r\n"

// OSPF for IPv4 by interface, what it sends to a router that holds nothing
// of it.
func TestFreeRtrOSPFPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"an interface":     {d.OSPFAddInterface("ethernet1", "0.0.0.5"), "router ospf4 1 / vrf v1 / area 5 enable ; interface ethernet1 / router ospf4 1 enable / router ospf4 1 area 5 / router ospf4 1 network broadcast / router ospf4 1 priority 1 / router ospf4 1 ttl-security 1"},
		"it leaves":        {d.OSPFRemoveInterface("ethernet1", "0"), "interface ethernet1 / no router ospf4 1 enable"},
		"passive":          {d.OSPFPassiveInterface("ethernet1"), "interface ethernet1 / router ospf4 1 passive"},
		"active":           {d.OSPFRemovePassiveInterface("ethernet1"), "interface ethernet1 / no router ospf4 1 passive"},
		"router id":        {d.OSPFSetRouterID("1.1.1.1"), "router ospf4 1 / vrf v1 / router-id 1.1.1.1"},
		"redistribute rip": {d.OSPFRedistribute(capabilities.Redistribution{Source: "rip"}), "router ospf4 1 / vrf v1 / redistribute rip4 1"},
		"no multi access":  {d.OSPFSetNetworkType("ethernet1", "non-broadcast"), "interface ethernet1 / router ospf4 1 network nonbroadcast"},
		"a stub area":      {d.OSPFSetAreaType("1", "totally-stub"), "router ospf4 1 / vrf v1 / area 1 enable / area 1 stub"},
		"a plain key":      {d.OSPFSetAuthentication("ethernet1", "plain", "secret", 1), "interface ethernet1 / router ospf4 1 authen-type clear / no router ospf4 1 authen-id / router ospf4 1 password secret"},
		"an md5 key":       {d.OSPFSetAuthentication("ethernet1", "md5", "secret", 5), "interface ethernet1 / router ospf4 1 authen-type md5 / router ospf4 1 authen-id 5 / router ospf4 1 password secret"},
		"no key":           {d.OSPFRemoveAuthentication("ethernet1", "md5", 5), "interface ethernet1 / no router ospf4 1 authen-type / no router ospf4 1 authen-id / no router ospf4 1 password"},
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

func TestFreeRtrOSPFAgainstTheNode(t *testing.T) {
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"an interface joins an area that is there": {types.ActionEntry{Type: "ospf_add_interface", Iface: "ethernet2", OSPFArea: "0"},
			"interface ethernet2 / router ospf4 1 enable / router ospf4 1 area 0 / router ospf4 1 network broadcast / router ospf4 1 priority 1 / router ospf4 1 ttl-security 1"},
		"and a new one": {types.ActionEntry{Type: "ospf_add_interface", Iface: "ethernet2", OSPFArea: "3"},
			"router ospf4 1 / vrf v1 / area 3 enable ; interface ethernet2 / router ospf4 1 enable / router ospf4 1 area 3 / router ospf4 1 network broadcast / router ospf4 1 priority 1 / router ospf4 1 ttl-security 1"},
		"timers reset on a network with no broadcast": {types.ActionEntry{Type: "ospf_remove_timers", Iface: "ethernet1"}, "interface ethernet1 / router ospf4 1 hello-time 30000 / router ospf4 1 dead-time 120000"},
		"and on a broadcast one":                      {types.ActionEntry{Type: "ospf_remove_timers", Iface: "ethernet2"}, "interface ethernet2 / router ospf4 1 hello-time 10000 / router ospf4 1 dead-time 40000"},
		"a type change takes the timers along": {types.ActionEntry{Type: "ospf_set_network_type", Iface: "ethernet1", NetworkType: "point-to-point"},
			"interface ethernet1 / router ospf4 1 network point2point / router ospf4 1 hello-time 7000 / router ospf4 1 dead-time 120000"},
		"a default route in its one area": {types.ActionEntry{Type: "ospf_originate_default"}, "router ospf4 1 / vrf v1 / area 0 default-originate"},
	} {
		if got := freertrOSPFRows(t, freertrOSPF2Sample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
	if _, err := freertrFromConfig(parseFreertrConfig(freertrOSPF2Sample), types.ActionEntry{Type: "ospf_add_interface", Iface: "ethernet3", OSPFArea: "0"}); err == nil || !strings.Contains(err.Error(), "no IPv4 address, which OSPF runs on") {
		t.Errorf("an interface with no IPv4 address: %v", err)
	}
	// With no process yet the first interface brings the router id and the area.
	fresh := "interface loopback0\r\n ipv4 address 1.1.1.1 255.255.255.255\r\n exit\r\ninterface ethernet1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n exit\r\n"
	want := "router ospf4 1 / vrf v1 / router-id 1.1.1.1 / area 0 enable ; interface ethernet1 / router ospf4 1 enable / router ospf4 1 area 0 / router ospf4 1 network broadcast / router ospf4 1 priority 1 / router ospf4 1 ttl-security 1"
	if got := freertrOSPFRows(t, fresh, types.ActionEntry{Type: "ospf_add_interface", Iface: "ethernet1", OSPFArea: "0.0.0.0"}); got != want {
		t.Errorf("the first interface:\n got  %s\n want %s", got, want)
	}
}

// freeRtr has no network statement and no passive by default: those actions
// are left out with the way that it has, and the by-interface ones are in.
func TestFreeRtrOSPFDeclinesTheProcessRules(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	offered := map[string]bool{}
	for _, c := range actions.ForDriver(d) {
		for _, a := range c.Actions {
			offered[a.Type] = true
		}
	}
	for declined, word := range map[string]string{"ospf_add_network": "ospf_add_interface", "ospf_remove_network": "ospf_add_interface", "ospf_passive_default": "ospf_passive_interface",
		"ospf_no_passive": "ospf_passive_interface", "ospf_remove_no_passive": "ospf_passive_interface", "ospf_mtu_ignore": "MTU", "ospf_add_area_range": "area range"} {
		if offered[declined] || !strings.Contains(d.DeclinesAction(declined), word) {
			t.Errorf("%s: offered %v, why: %q", declined, offered[declined], d.DeclinesAction(declined))
		}
	}
	for _, in := range []string{"ospf_add_interface", "ospf_remove_interface", "ospf_passive_interface", "ospf_remove_passive_interface", "ospf_set_router_id", "ospf_set_authentication", "ospf_set_area_type"} {
		if !offered[in] {
			t.Errorf("%s is not offered", in)
		}
	}
	if !d.ReadsNode(types.ActionEntry{Type: "ospf_remove_timers", Iface: "ethernet1"}) || d.ReadsNode(types.ActionEntry{Type: "ospf6_remove_timers", Iface: "ethernet1"}) {
		t.Error("only OSPF for IPv4 reads the router to reset its timers")
	}
	if _, err := d.CommandsFromNode("ns", "pod", types.ActionEntry{Type: "ospf_redistribute", Redistribute: "kernel"}); err == nil || !strings.Contains(err.Error(), "no kernel routes") {
		t.Errorf("kernel routes: %v", err)
	}
}

func TestFreeRtrOSPFInterfaces(t *testing.T) {
	got := freertrOSPF2.ifaces(parseFreertrConfig(freertrOSPF2Sample))
	want := []map[string]string{{"interface": "ethernet1", "address": "10.0.1.1/24", "area": "0", "state": "", "cost": "10", "priority": "1", "hello": "7", "dead": "120", "passive": "", "network_type": "non-broadcast"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

// A loopback joins without the broadcast type the other interfaces get, in
// both protocols, and goes back to point to point when its type is reset.
func TestFreeRtrLoopbackJoinsPointToPoint(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	if got := strings.Join(d.OSPFAddInterface("dum0", "0")[1], " "); got != "interface loopback1 / router ospf4 1 enable / router ospf4 1 area 0" {
		t.Errorf("a loopback over IPv4: %s", got)
	}
	if got := strings.Join(d.OSPF6AddInterface("lo", "0")[1], " "); got != "interface loopback0 / router ospf6 1 enable / router ospf6 1 area 0" {
		t.Errorf("lo in OSPFv3: %s", got)
	}
	if got := strings.Join(d.OSPFRemoveNetworkType("lo")[0], " "); got != "interface loopback0 / router ospf4 1 network point2point" {
		t.Errorf("lo's type reset: %s", got)
	}
	if got := freertrOSPFRows(t, freertrOSPF2Sample, types.ActionEntry{Type: "ospf_add_interface", Iface: "lo", OSPFArea: "0"}); got != "interface loopback0 / router ospf4 1 enable / router ospf4 1 area 0" {
		t.Errorf("lo joining from the router's config: %s", got)
	}
}
