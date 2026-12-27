package freertr

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

// A router with IS-IS at level 2. ethernet1 is dual stack and in it, with a
// metric, a key and the point to point type it was given after it joined;
// ethernet2 has an IPv4 address and ethernet3 an IPv6 one, neither in it; ethernet4 and
// ethernet5 are in it with an IPv4 address, ethernet5 for IPv4 alone.
const freertrISISSample = "hostname r1\r\n!\r\n" +
	"interface loopback0\r\n vrf forwarding v1\r\n ipv4 address 1.1.1.1 255.255.255.255\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.0\r\n ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::\r\n" +
	" router isis4 1 enable\r\n router isis4 1 other-enable\r\n router isis4 1 circuit level2\r\n router isis4 1 metric 25\r\n" +
	" router isis4 1 password $v10$c2VjcmV0MQ==\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet3\r\n vrf forwarding v1\r\n ipv6 address fd00:3::1 ffff:ffff:ffff:ffff::\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet4\r\n vrf forwarding v1\r\n ipv4 address 10.0.4.1 255.255.255.0\r\n router isis4 1 enable\r\n router isis4 1 circuit level2\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet5\r\n vrf forwarding v1\r\n ipv4 address 10.0.5.1 255.255.255.0\r\n router isis4 1 enable\r\n router isis4 1 circuit level2\r\n" +
	" router isis4 1 other-suppress-prefix\r\n no shutdown\r\n exit\r\n!\r\n" +
	"router isis4 1\r\n vrf v1\r\n net-id 49.0001.0000.0000.0001.00\r\n traffeng-id ::\r\n is-type level2\r\n" +
	" level2 lsp-mtu 1277\r\n level1 lsp-mtu 1277\r\n afi-other enable\r\n exit\r\n!\r\nend\r\n"

func freertrISISRows(t *testing.T, sample string, a types.ActionEntry) string {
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

// What an IS-IS action sends when nothing of the router is read.
func TestFreeRtrISISPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	p := "router isis4 1 "
	on := "interface ethernet1 / " + p
	in := "router isis4 1 / vrf v1 / "
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"the process, at freeRtr's own level": {d.ISISSetRouter("49.0001.0000.0000.0001.00", ""), in + "net-id 49.0001.0000.0000.0001.00 / is-type level2 / afi-other enable / both lsp-mtu 1277"},
		"the process at both levels":          {d.ISISSetRouter("49.0001.0000.0000.0001.00", "level-1-2"), in + "net-id 49.0001.0000.0000.0001.00 / is-type both / afi-other enable / both lsp-mtu 1277"},
		"no process":                          {d.ISISRemoveRouter(), "no router isis4 1"},
		"an interface for both families":      {d.ISISAddInterface("ethernet1", "", true, true), on + "enable / " + p + "other-enable / no " + p + "other-suppress-prefix / no " + p + "suppress-prefix / " + p + "circuit both / " + p + "network broadcast"},
		"a loopback for IPv4 alone":           {d.ISISAddInterface("lo", "level-1", true, false), "interface loopback0 / router isis4 1 enable / no router isis4 1 other-enable / router isis4 1 other-suppress-prefix / no router isis4 1 suppress-prefix / router isis4 1 circuit level1"},
		"leaving":                             {d.ISISRemoveInterface("ethernet1"), "interface ethernet1 / no router isis4 1 enable"},
		"passive":                             {d.ISISPassiveInterface("ethernet1"), on + "passive"},
		"active":                              {d.ISISRemovePassiveInterface("ethernet1"), "interface ethernet1 / no router isis4 1 passive"},
		"metric":                              {d.ISISSetMetric("ethernet1", 25), on + "metric 25"},
		"no metric":                           {d.ISISRemoveMetric("ethernet1"), "interface ethernet1 / no router isis4 1 metric"},
		"point to point":                      {d.ISISSetNetworkType("ethernet1", "point-to-point"), on + "network point2point"},
		"the type it joined with":             {d.ISISRemoveNetworkType("ethernet1"), on + "network broadcast"},
		"a loopback's own type":               {d.ISISRemoveNetworkType("dum0"), "interface loopback1 / router isis4 1 network point2point"},
		"timers in milliseconds":              {d.ISISSetTimers("ethernet1", 3, 4), on + "hello-time 3000 / " + p + "dead-time 12000"},
		"freeRtr's timers by value":           {d.ISISRemoveTimers("ethernet1"), on + "hello-time 10000 / " + p + "dead-time 30000"},
		"a plain key":                         {d.ISISSetAuthentication("ethernet1", "plain", "secret1"), on + "authen-type clear / " + p + "password secret1"},
		"an md5 key":                          {d.ISISSetAuthentication("ethernet1", "md5", "secret1"), on + "authen-type md5 / " + p + "password secret1"},
		"no key":                              {d.ISISRemoveAuthentication("ethernet1"), "interface ethernet1 / no router isis4 1 password / no router isis4 1 authen-type"},
		"the area's key":                      {d.ISISSetAreaAuthentication("level-1", "md5", "areakey"), in + "level1 lsp-password areakey / level1 authen-type md5"},
		"no domain key":                       {d.ISISRemoveAreaAuthentication("level-2"), in + "no level2 lsp-password / no level2 authen-type"},
		"static routes with a metric":         {d.ISISRedistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(30)}, "level-2", false), freertrLabMapText + in + "redistribute static route-map kubendt-lab metric 30"},
		"OSPFv3's routes on the IPv6 side":    {d.ISISRedistribute(capabilities.Redistribution{Source: "ospf"}, "level-2", true), in + "afi-other redistribute ospf6 1"},
		"no redistribution":                   {d.ISISRemoveRedistribute("bgp", "level-2", false), in + "no redistribute bgp4 1"},
		"a default route":                     {d.ISISOriginateDefault("level-2", false), in + "level2 default-originate"},
		"no IPv6 default route":               {d.ISISRemoveOriginateDefault("level-1", true), in + "no level1 other-default-originate"},
		"overload":                            {d.ISISSetOverloadBit(), in + "both set-overload"},
		"no overload":                         {d.ISISRemoveOverloadBit(), in + "no both set-overload"},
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

// An interface joins on its IPv4 address for the families it has, one in
// the process is not enabled again, which would take what it was given, and
// a redistribution goes into the level the process runs.
func TestFreeRtrISISAgainstTheNode(t *testing.T) {
	join := func(iface, level, family string) types.ActionEntry {
		return types.ActionEntry{Type: "isis_add_interface", Iface: iface, Level: level, Family: family}
	}
	p := " / router isis4 1 "
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a new one, IPv6 for when it comes": {join("ethernet2", "", ""), "interface ethernet2" + p + "enable" + p + "other-enable / no router isis4 1 other-suppress-prefix / no router isis4 1 suppress-prefix" + p + "circuit both" + p + "network broadcast"},
		"one in it is not enabled again":    {join("ethernet1", "level-2", ""), "interface ethernet1" + p + "other-enable / no router isis4 1 other-suppress-prefix / no router isis4 1 suppress-prefix" + p + "circuit level2"},
		"IPv4 alone holds the IPv6 back":    {join("ethernet1", "", "4"), "interface ethernet1 / no router isis4 1 other-enable" + p + "other-suppress-prefix / no router isis4 1 suppress-prefix" + p + "circuit both"},
		"IPv6 alone holds the IPv4 back":    {join("ethernet1", "", "6"), "interface ethernet1" + p + "other-enable / no router isis4 1 other-suppress-prefix" + p + "suppress-prefix" + p + "circuit both"},
		"a loopback":                        {join("lo", "", ""), "interface loopback0" + p + "enable" + p + "other-enable / no router isis4 1 other-suppress-prefix / no router isis4 1 suppress-prefix" + p + "circuit both"},
		"one in it leaves":                  {types.ActionEntry{Type: "isis_remove_interface", Iface: "ethernet1"}, "interface ethernet1 / no router isis4 1 enable"},
		"one that is not has nothing to":    {types.ActionEntry{Type: "isis_remove_interface", Iface: "ethernet2"}, ""},
		"into the level it runs":            {types.ActionEntry{Type: "isis_redistribute", Redistribute: "connected", Metric: ptr.To(40)}, freertrLabMapText + "router isis4 1 / vrf v1 / redistribute connected route-map kubendt-lab metric 40"},
		"and on the IPv6 side":              {types.ActionEntry{Type: "isis_redistribute", Redistribute: "rip", Family: "6", Level: "level-2"}, "router isis4 1 / vrf v1 / afi-other redistribute rip6 1"},
	} {
		if got := freertrISISRows(t, freertrISISSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

func TestFreeRtrISISRefusesAndDeclines(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	noProcess := strings.Replace(freertrISISSample, "router isis4 1\r\n vrf v1", "router ospf4 1\r\n vrf v1", 1)
	both := strings.Replace(freertrISISSample, "is-type level2", "is-type both", 1)
	for name, c := range map[string]struct {
		sample string
		action types.ActionEntry
		want   string
	}{
		"an interface with no IPv4 address": {freertrISISSample, types.ActionEntry{Type: "isis_add_interface", Iface: "ethernet3"}, "ethernet3 has no IPv4 address"},
		"IPv6 asked where there is none":    {freertrISISSample, types.ActionEntry{Type: "isis_add_interface", Iface: "ethernet2", Family: "6"}, "ethernet2 has no IPv6 address"},
		"an interface the router has not":   {freertrISISSample, types.ActionEntry{Type: "isis_add_interface", Iface: "ethernet9"}, "no interface ethernet9"},
		"an interface before the process":   {noProcess, types.ActionEntry{Type: "isis_add_interface", Iface: "ethernet2"}, "IS-IS is not running"},
		"into a level it does not run":      {freertrISISSample, types.ActionEntry{Type: "isis_redistribute", Redistribute: "static", Level: "level-1"}, "level2 here, and cannot into level1 alone"},
		"into one level of two":             {both, types.ActionEntry{Type: "isis_redistribute", Redistribute: "static"}, "both here, and cannot into level2 alone"},
	} {
		if _, err := freertrFromConfig(parseFreertrConfig(c.sample), c.action); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	kernel := types.ActionEntry{Type: "isis_redistribute", Redistribute: "kernel"}
	if err := freertrRefusal(kernel); err == nil || !d.ReadsNode(kernel) {
		t.Errorf("kernel routes are refused before the router is read: %v", err)
	}
	if !d.ReadsNode(types.ActionEntry{Type: "isis_add_interface"}) || d.ReadsNode(types.ActionEntry{Type: "isis_set_metric"}) {
		t.Error("an interface joining is read from the router, a metric is not")
	}
}

// The process leaves an interface when an address of either family is made
// or removed on it, so its lines follow the address, key and all. Not when
// the IPv4 address goes, which it runs on. An IPv6 address that comes later
// brings IPv6 into the process, unless the interface joined for IPv4 alone.
func TestFreeRtrISISComesBackAfterAnAddress(t *testing.T) {
	back := " / router isis4 1 enable / router isis4 1 other-enable / router isis4 1 circuit level2 / router isis4 1 metric 25 / router isis4 1 password $v10$c2VjcmV0MQ=="
	ip := func(kind, iface, cidr string) types.ActionEntry {
		return types.ActionEntry{Type: kind, Iface: iface, CIDR: cidr}
	}
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"its IPv6 address removed":           {ip("remove_ip", "ethernet1", "fd00:1::1/64"), "interface ethernet1 / no ipv6 address fd00:1::1 ffff:ffff:ffff:ffff::" + back},
		"its IPv4 mask changed":              {ip("set_ip", "ethernet1", "10.0.1.1/16"), "interface ethernet1 / ipv4 address 10.0.1.1 255.255.0.0" + back},
		"one more address changes none":      {ip("set_ip", "ethernet1", "10.0.9.1/24"), "interface ethernet1 / ipv4 secondary-network 10.0.9.1 255.255.255.0"},
		"its IPv4 address removed":           {ip("remove_ip", "ethernet1", "10.0.1.1/24"), "interface ethernet1 / no ipv4 address 10.0.1.1 255.255.255.0"},
		"replaced by an IPv6 one":            {ip("replace_ip", "ethernet1", "fd00:9::1/64"), "interface ethernet1 / ipv6 address fd00:9::1 ffff:ffff:ffff:ffff:: / no ipv4 address 10.0.1.1 255.255.255.0"},
		"an interface outside the process":   {ip("set_ip", "ethernet2", "fd00:2::1/64"), "interface ethernet2 / ipv6 address fd00:2::1 ffff:ffff:ffff:ffff::"},
		"an IPv6 address comes to one in it": {ip("set_ip", "ethernet4", "fd00:4::1/64"), "interface ethernet4 / ipv6 address fd00:4::1 ffff:ffff:ffff:ffff:: / router isis4 1 enable / router isis4 1 other-enable / router isis4 1 circuit level2"},
		"and to one in it for IPv4 alone":    {ip("set_ip", "ethernet5", "fd00:5::1/64"), "interface ethernet5 / ipv6 address fd00:5::1 ffff:ffff:ffff:ffff:: / router isis4 1 enable / router isis4 1 circuit level2 / router isis4 1 other-suppress-prefix"},
	} {
		if got := freertrISISRows(t, freertrISISSample, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}
