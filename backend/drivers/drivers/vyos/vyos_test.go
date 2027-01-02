package vyos

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

func TestVyOSRouteFamilies(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"default v4, its next hop written anew", d.SetDefaultRoute("10.0.0.254"), [][]string{{"delete protocols static route 0.0.0.0/0 next-hop 10.0.0.254"}, {"set protocols static route 0.0.0.0/0 next-hop 10.0.0.254"}}},
		{"default v6", d.SetDefaultRoute("fd00:1::2"), [][]string{{"delete protocols static route6 ::/0 next-hop fd00:1::2"}, {"set protocols static route6 ::/0 next-hop fd00:1::2"}}},
		{"default watched by bfd", d.SetMonitoredDefaultRoute("10.0.0.254", ""), [][]string{{"delete protocols static route 0.0.0.0/0 next-hop 10.0.0.254"}, {"set protocols static route 0.0.0.0/0 next-hop 10.0.0.254"},
			{"set protocols static route 0.0.0.0/0 next-hop 10.0.0.254 bfd"}}},
		{"default v6 watched on a profile", d.SetMonitoredDefaultRoute("fd00:1::2", "fast"), [][]string{{"delete protocols static route6 ::/0 next-hop fd00:1::2"}, {"set protocols static route6 ::/0 next-hop fd00:1::2"},
			{"set protocols static route6 ::/0 next-hop fd00:1::2 bfd"}, {"set protocols static route6 ::/0 next-hop fd00:1::2 bfd profile fast"}}},
		{"remove default v4", d.RemoveDefaultRoute(), [][]string{{"delete protocols static route 0.0.0.0/0"}}},
		{"remove default v6", d.RemoveDefaultRoute6(), [][]string{{"delete protocols static route6 ::/0"}}},
		{"static v4, the next hop written anew", d.AddStaticRoute("10.1.0.0/16", "10.0.0.254", "", 0), [][]string{{"delete protocols static route 10.1.0.0/16 next-hop 10.0.0.254"}, {"set protocols static route 10.1.0.0/16 next-hop 10.0.0.254"}}},
		{"static v6 with a distance and its interface", d.AddStaticRoute("fd00:99::/64", "fd00:1::2", "eth2", 200), [][]string{{"delete protocols static route6 fd00:99::/64 next-hop fd00:1::2"}, {"set protocols static route6 fd00:99::/64 next-hop fd00:1::2"},
			{"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 distance 200"}, {"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 interface eth2"}}},
		{"blackhole", d.AddBlackholeRoute("10.9.0.0/16", 0), [][]string{{"delete protocols static route 10.9.0.0/16 blackhole"}, {"set protocols static route 10.9.0.0/16 blackhole"}}},
		{"blackhole v6 with a distance", d.AddBlackholeRoute("fd00:9::/48", 250), [][]string{{"delete protocols static route6 fd00:9::/48 blackhole"}, {"set protocols static route6 fd00:9::/48 blackhole"}, {"set protocols static route6 fd00:9::/48 blackhole distance 250"}}},
		{"remove blackhole", d.RemoveBlackholeRoute("10.9.0.0/16"), [][]string{{"delete protocols static route 10.9.0.0/16 blackhole"}}},
		{"remove static v6", d.RemoveStaticRoute("fd00:99::/64", "fd00:1::2", ""), [][]string{{"delete protocols static route6 fd00:99::/64 next-hop fd00:1::2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSInterfaceEntryAddresses(t *testing.T) {
	dual := vyosInterfaceEntry("eth1", map[string]interface{}{
		"address": []interface{}{"10.0.10.1/30", "fd00:10::1/64", "10.0.10.5/30"},
		"hw-id":   "aa:bb:cc:dd:ee:ff",
		"mtu":     "1450",
	})
	want := map[string]string{
		"interface": "eth1", "guestInterface": "eth1", "state": "up",
		"mac": "aa:bb:cc:dd:ee:ff", "ipv4": "10.0.10.1/30", "ipv6": "fd00:10::1/64", "mtu": "1450",
		"addresses": "10.0.10.1/30,fd00:10::1/64,10.0.10.5/30",
	}
	if got := vyosInterfaceEntry("eth1", map[string]interface{}{"mac": "02:00:00:00:00:01", "hw-id": "aa:bb:cc:dd:ee:ff"})["mac"]; got != "02:00:00:00:00:01" {
		t.Errorf("the interface's own mac goes before hw-id, got %q", got)
	}
	if !reflect.DeepEqual(dual, want) {
		t.Errorf("dual stack entry:\n got  %v\n want %v", dual, want)
	}

	only6 := vyosInterfaceEntry("eth2", map[string]interface{}{"address": "fd00:2::1/64"})
	if _, has := only6["ipv4"]; has || only6["ipv6"] != "fd00:2::1/64" || only6["addresses"] != "fd00:2::1/64" {
		t.Errorf("v6-only entry: %v", only6)
	}

	none := vyosInterfaceEntry("eth3", map[string]interface{}{"disable": map[string]interface{}{}})
	if _, has := none["ipv4"]; has || none["state"] != "down" {
		t.Errorf("unaddressed entry: %v", none)
	}
}

func TestVyOSRIPFamilies(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"interface v4", d.RIPAddInterface("eth1", false), [][]string{{"set protocols rip interface eth1"}}},
		{"interface v6", d.RIPAddInterface("eth1", true), [][]string{{"set protocols ripng interface eth1"}}},
		{"no interface", d.RIPRemoveInterface("eth1", false), [][]string{{"delete protocols rip interface eth1"}}},
		{"network v4", d.RIPAddNetwork("10.0.0.0/24", false), [][]string{{"set protocols rip network 10.0.0.0/24"}}},
		{"network v6", d.RIPAddNetwork("fd00::/64", true), [][]string{{"set protocols ripng network fd00::/64"}}},
		{"passive v6", d.RIPPassiveInterface("eth1", true), [][]string{{"set protocols ripng passive-interface eth1"}}},
		{"redistribute ospf v6", d.RIPRedistribute(capabilities.Redistribution{Source: "ospf"}, true), [][]string{{"delete protocols ripng redistribute ospfv3"}, {"set protocols ripng redistribute ospfv3"}}},
		{"remove redistribute v4", d.RIPRemoveRedistribute("connected", false), [][]string{{"delete protocols rip redistribute connected"}}},
		{"timers", d.RIPSetTimers(10, 60, 40, false), [][]string{{"set protocols rip timers update 10"}, {"set protocols rip timers timeout 60"}, {"set protocols rip timers garbage-collection 40"}}},
		{"no timers v6", d.RIPRemoveTimers(true), [][]string{{"delete protocols ripng timers"}}},
		{"default", d.RIPOriginateDefault(false), [][]string{{"set protocols rip default-information originate"}}},
		{"no default v6", d.RIPRemoveOriginateDefault(true), [][]string{{"delete protocols ripng default-information"}}},
		{"ospf redistribute rip", d.OSPFRedistribute(capabilities.Redistribution{Source: "rip"}), [][]string{{"delete protocols ospf redistribute rip"}, {"set protocols ospf redistribute rip"}}},
		{"ospf redistribute rip with a metric and its type", d.OSPFRedistribute(capabilities.Redistribution{Source: "rip", Metric: ptr.To(50), MetricType: 1}), [][]string{{"delete protocols ospf redistribute rip"}, {"set protocols ospf redistribute rip"},
			{"set protocols ospf redistribute rip metric 50"}, {"set protocols ospf redistribute rip metric-type 1"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// The router's own routes go through the map that leaves the pod's
// interface out, in every protocol but IS-IS, whose daemon cannot match by it.
func TestVyOSRedistributionLeavesThePodOut(t *testing.T) {
	var d VyOSRouterDriver
	through := func(node string, settings ...string) [][]string {
		rows := [][]string{{"delete " + node}, {"set " + node}}
		for _, s := range settings {
			rows = append(rows, []string{"set " + node + " " + s})
		}
		return append(rows, []string{"set policy route-map kubendt-lab rule 10 action deny"}, []string{"set policy route-map kubendt-lab rule 10 match interface eth0"},
			[]string{"set policy route-map kubendt-lab rule 20 action permit"}, []string{"set " + node + " route-map kubendt-lab"})
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"connected into OSPF", d.OSPFRedistribute(capabilities.Redistribution{Source: "connected", Metric: ptr.To(30), MetricType: 1}), through("protocols ospf redistribute connected", "metric 30", "metric-type 1")},
		{"static into OSPFv3", d.OSPF6Redistribute(capabilities.Redistribution{Source: "static"}), through("protocols ospfv3 redistribute static")},
		{"kernel into RIP", d.RIPRedistribute(capabilities.Redistribution{Source: "kernel"}, false), through("protocols rip redistribute kernel")},
		{"connected into RIPng", d.RIPRedistribute(capabilities.Redistribution{Source: "connected"}, true), through("protocols ripng redistribute connected")},
		{"static into BGP", d.BGPRedistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(77)}, false), through("protocols bgp address-family ipv4-unicast redistribute static", "metric 77")},
		{"connected into BGP's IPv6", d.BGPRedistribute(capabilities.Redistribution{Source: "connected"}, true), through("protocols bgp address-family ipv6-unicast redistribute connected")},
		{"IS-IS without it", d.ISISRedistribute(capabilities.Redistribution{Source: "static"}, "level-2", false),
			[][]string{{"delete protocols isis redistribute ipv4 static level-2"}, {"set protocols isis redistribute ipv4 static level-2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// A GRE tunnel is VyOS's own tunnel interface, with the MTU always set, and
// what an address or a protocol action names by tun<N> lands under it.
func TestVyOSGRETunnel(t *testing.T) {
	var d VyOSRouterDriver
	got := d.GREAddTunnel(capabilities.GRETunnel{Iface: "tun0", Local: "10.0.0.1", Remote: "10.0.0.2", CIDR: "10.255.0.1/30", MTU: 1426})
	want := [][]string{{"set interfaces tunnel tun0 encapsulation gre"}, {"set interfaces tunnel tun0 source-address 10.0.0.1"}, {"set interfaces tunnel tun0 remote 10.0.0.2"},
		{"set interfaces tunnel tun0 mtu 1426"}, {"set interfaces tunnel tun0 address 10.255.0.1/30"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a tunnel:\n got  %v\n want %v", got, want)
	}
	if got := d.GRERemoveTunnel("tun0"); !reflect.DeepEqual(got, [][]string{{"delete interfaces tunnel tun0"}}) {
		t.Errorf("no tunnel: %v", got)
	}
	if got := vyosIfacePath("tun3"); got != "tunnel tun3" {
		t.Errorf("the tunnel's place in the configuration: %q", got)
	}
}

func TestVyOSPIM(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"an interface, with IGMP", d.PIMAddInterface("eth2"), [][]string{{"set protocols pim interface eth2 igmp"}}},
		{"a loopback, without", d.PIMAddInterface("lo"), [][]string{{"set protocols pim interface lo"}}},
		{"no interface", d.PIMRemoveInterface("eth2"), [][]string{{"delete protocols pim interface eth2"}}},
		{"a rendezvous point", d.PIMSetRP("10.0.0.2", "224.0.0.0/4"), [][]string{{"set protocols pim rp address 10.0.0.2 group 224.0.0.0/4"}}},
		{"no rendezvous point", d.PIMRemoveRP("10.0.0.2", "224.0.0.0/4"), [][]string{{"delete protocols pim rp address 10.0.0.2 group 224.0.0.0/4"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// A rendezvous point goes whole with its last range of groups, and stays
// while it serves another.
func TestVyOSPIMLeftovers(t *testing.T) {
	var cfg map[string]interface{}
	raw := `{"protocols":{"pim":{"rp":{"address":{"10.0.0.2":{"group":"224.0.0.0/4"},"10.0.0.3":{"group":["239.1.0.0/16","239.2.0.0/16"]}}}}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if got := vyosPIMLeftovers(cfg, "10.0.0.2", "224.0.0.0/4"); !reflect.DeepEqual(got, [][]string{{"delete protocols pim rp address 10.0.0.2"}}) {
		t.Errorf("its only range: %v", got)
	}
	if got := vyosPIMLeftovers(cfg, "10.0.0.3", "239.1.0.0/16"); got != nil {
		t.Errorf("one of two ranges: %v", got)
	}
	var d VyOSRouterDriver
	if !d.LeavesLeftovers(types.ActionEntry{Type: "pim_remove_rp"}) || d.LeavesLeftovers(types.ActionEntry{Type: "pim_set_rp"}) {
		t.Error("only the removal reads the node")
	}
}

func TestVyOSVXLANTunnel(t *testing.T) {
	var d VyOSRouterDriver
	got := d.VXLANAddTunnel(capabilities.VXLANTunnel{Iface: "vxlan10", VNI: 10, Local: "10.255.0.1", Remote: "10.255.0.2", MTU: 1450})
	path := "interfaces vxlan vxlan10"
	want := [][]string{{"set " + path + " vni 10"}, {"set " + path + " source-address 10.255.0.1"}, {"delete " + path + " remote"}, {"set " + path + " remote 10.255.0.2"},
		{"set " + path + " port 4789"}, {"set " + path + " mtu 1450"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a tunnel:\n got  %v\n want %v", got, want)
	}
	if got := d.VXLANRemoveTunnel("vxlan10"); !reflect.DeepEqual(got, [][]string{{"delete " + path}}) {
		t.Errorf("no tunnel: %v", got)
	}
	if got := vyosIfacePath("vxlan10"); got != "vxlan vxlan10" {
		t.Errorf("the tunnel's place in the configuration: %q", got)
	}
}

func TestVyOSBridge(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"a bridge with its ports", d.SetupBridge("br0", []string{"eth2", "eth3"}),
			[][]string{{"set interfaces bridge br0 mtu 1450"}, {"set interfaces bridge br0 member interface eth2"}, {"set interfaces bridge br0 member interface eth3"}}},
		{"an empty bridge", d.SetupBridge("br1", nil), [][]string{{"set interfaces bridge br1 mtu 1450"}}},
		{"no bridge", d.TeardownBridge("br0"), [][]string{{"delete interfaces bridge br0"}}},
		{"a port", d.AddInterfaceToBridge("eth4", "br0"), [][]string{{"set interfaces bridge br0 member interface eth4"}}},
		{"no port", d.RemoveInterfaceFromBridge("eth4", "br0"), [][]string{{"delete interfaces bridge br0 member interface eth4"}}},
		{"an address on it", d.SetIP("br0", "10.0.5.1/24"), [][]string{{"set interfaces bridge br0 address 10.0.5.1/24"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
	if got := vyosIfacePath("bridge0"); got != "ethernet bridge0" {
		t.Errorf("only br<N> is a bridge's name: %q", got)
	}
}

func TestVyOSOSPF6(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router id", d.OSPF6SetRouterID("10.0.0.1"), [][]string{{"set protocols ospfv3 parameters router-id 10.0.0.1"}}},
		{"interface area", d.OSPF6AddInterface("eth2", "0"), [][]string{{"set protocols ospfv3 interface eth2 area 0"}}},
		{"remove interface", d.OSPF6RemoveInterface("eth2", "0"), [][]string{{"delete protocols ospfv3 interface eth2 area"}}},
		{"passive", d.OSPF6PassiveInterface("eth1"), [][]string{{"set protocols ospfv3 interface eth1 passive"}}},
		{"redistribute", d.OSPF6Redistribute(capabilities.Redistribution{Source: "ripng"}), [][]string{{"delete protocols ospfv3 redistribute ripng"}, {"set protocols ospfv3 redistribute ripng"}}},
		{"originate", d.OSPF6OriginateDefault(), [][]string{{"set protocols ospfv3 default-information originate always"}}},
		{"cost", d.OSPF6SetCost("eth2", 50), [][]string{{"set protocols ospfv3 interface eth2 cost 50"}}},
		{"no priority", d.OSPF6RemovePriority("eth2"), [][]string{{"delete protocols ospfv3 interface eth2 priority"}}},
		{"timers", d.OSPF6SetTimers("eth2", 5, 20), [][]string{{"set protocols ospfv3 interface eth2 hello-interval 5"}, {"set protocols ospfv3 interface eth2 dead-interval 20"}}},
		{"no timers", d.OSPF6RemoveTimers("eth2"), [][]string{{"delete protocols ospfv3 interface eth2 hello-interval"}, {"delete protocols ospfv3 interface eth2 dead-interval"}}},
		{"network type", d.OSPF6SetNetworkType("eth2", "point-to-point"), [][]string{{"set protocols ospfv3 interface eth2 network point-to-point"}}},
		{"mtu ignore", d.OSPF6MTUIgnore("eth2"), [][]string{{"set protocols ospfv3 interface eth2 mtu-ignore"}}},
		{"totally stub", d.OSPF6SetAreaType("1", "totally-stub"), [][]string{{"delete protocols ospfv3 area 1 area-type"}, {"set protocols ospfv3 area 1 area-type stub no-summary"}}},
		{"no area type", d.OSPF6RemoveAreaType("1", "nssa"), [][]string{{"delete protocols ospfv3 area 1 area-type"}}},
		{"range", d.OSPF6AddAreaRange("1", "fd00:1::/32"), [][]string{{"set protocols ospfv3 area 1 range fd00:1::/32"}}},
		{"no range", d.OSPF6RemoveAreaRange("1", "fd00:1::/32"), [][]string{{"delete protocols ospfv3 area 1 range fd00:1::/32"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSOSPFInterface(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"an interface joins, OSPF taking opaque LSAs", d.OSPFAddInterface("eth1", "0"), [][]string{{"set protocols ospf capability opaque"}, {"set protocols ospf interface eth1 area 0"}}},
		{"and so with a network statement", d.OSPFAddNetwork("10.0.0.0/24", "0"), [][]string{{"set protocols ospf capability opaque"}, {"set protocols ospf area 0 network 10.0.0.0/24"}}},
		{"cost", d.OSPFSetCost("eth2", 100), [][]string{{"set protocols ospf interface eth2 cost 100"}}},
		{"no cost", d.OSPFRemoveCost("eth2"), [][]string{{"delete protocols ospf interface eth2 cost"}}},
		{"priority", d.OSPFSetPriority("eth1", 0), [][]string{{"set protocols ospf interface eth1 priority 0"}}},
		{"timers", d.OSPFSetTimers("eth2", 5, 20), [][]string{{"set protocols ospf interface eth2 hello-interval 5"}, {"set protocols ospf interface eth2 dead-interval 20"}}},
		{"network type", d.OSPFSetNetworkType("eth2", "point-to-point"), [][]string{{"set protocols ospf interface eth2 network point-to-point"}}},
		{"no network type", d.OSPFRemoveNetworkType("eth2"), [][]string{{"delete protocols ospf interface eth2 network"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSOSPFAreasAndAuth(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"stub", d.OSPFSetAreaType("3", "stub"), [][]string{{"delete protocols ospf area 3 area-type"}, {"set protocols ospf area 3 area-type stub"}}},
		{"totally stub", d.OSPFSetAreaType("2", "totally-stub"), [][]string{{"delete protocols ospf area 2 area-type"}, {"set protocols ospf area 2 area-type stub no-summary"}}},
		{"no area type", d.OSPFRemoveAreaType("2", "totally-stub"), [][]string{{"delete protocols ospf area 2 area-type"}}},
		{"range", d.OSPFAddAreaRange("2", "172.22.16.64/26"), [][]string{{"set protocols ospf area 2 range 172.22.16.64/26"}}},
		{"plain auth", d.OSPFSetAuthentication("eth1", "plain", "pass", 1), [][]string{{"set protocols ospf interface eth1 authentication plaintext-password pass"}}},
		{"md5 auth", d.OSPFSetAuthentication("eth1", "md5", "s3cret", 2), [][]string{{"set protocols ospf interface eth1 authentication md5 key-id 2 md5-key s3cret"}}},
		{"no auth", d.OSPFRemoveAuthentication("eth1", "md5", 2), [][]string{{"delete protocols ospf interface eth1 authentication"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSBGP(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router with id", d.BGPSetRouter(65001, "10.255.0.1"), [][]string{{"set protocols bgp system-as 65001"}, {"set protocols bgp parameters router-id 10.255.0.1"}}},
		{"router without id", d.BGPSetRouter(65001, ""), [][]string{{"set protocols bgp system-as 65001"}, {"delete protocols bgp parameters router-id"}}},
		{"no router", d.BGPRemoveRouter(), [][]string{{"delete protocols bgp"}}},
		{"neighbor v4 plain", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65002}), [][]string{
			{"set protocols bgp neighbor 10.0.0.2 remote-as 65002"}, {"delete protocols bgp neighbor 10.0.0.2 update-source"}, {"delete protocols bgp neighbor 10.0.0.2 ebgp-multihop"},
			{"delete protocols bgp neighbor 10.0.0.2 password"}, {"set protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast"},
			{"delete protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast nexthop-self"}, {"delete protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast route-reflector-client"},
			{"delete protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast default-originate"}, {"delete protocols bgp neighbor 10.0.0.2 bfd"}}},
		{"neighbor v6 with options", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "fd00::2", RemoteAS: 65001, UpdateSource: "eth1", Multihop: 2, Password: "s3cret", NextHopSelf: true, RouteReflectorClient: true, DefaultOriginate: true, V6: true}), [][]string{
			{"set protocols bgp neighbor fd00::2 remote-as 65001"}, {"set protocols bgp neighbor fd00::2 update-source eth1"}, {"set protocols bgp neighbor fd00::2 ebgp-multihop 2"},
			{"set protocols bgp neighbor fd00::2 password s3cret"}, {"set protocols bgp neighbor fd00::2 address-family ipv6-unicast"},
			{"set protocols bgp neighbor fd00::2 address-family ipv6-unicast nexthop-self"}, {"set protocols bgp neighbor fd00::2 address-family ipv6-unicast route-reflector-client"},
			{"set protocols bgp neighbor fd00::2 address-family ipv6-unicast default-originate"}, {"delete protocols bgp neighbor fd00::2 bfd"}}},
		{"no neighbor", d.BGPRemoveNeighbor("10.0.0.2"), [][]string{{"delete protocols bgp neighbor 10.0.0.2"}, {"delete policy route-map kubendt-10-0-0-2-in"}, {"delete policy route-map kubendt-10-0-0-2-out"},
			{"delete policy prefix-list kubendt-10-0-0-2-in"}, {"delete policy prefix-list kubendt-10-0-0-2-out"}}},
		{"timers", d.BGPSetTimers(3, 9), [][]string{{"set protocols bgp timers keepalive 3"}, {"set protocols bgp timers holdtime 9"}}},
		{"no timers", d.BGPRemoveTimers(), [][]string{{"delete protocols bgp timers"}}},
		{"import policy, preference alone", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.2", LocalPreference: ptr.To(200)}), [][]string{
			{"delete policy route-map kubendt-10-0-0-2-in"}, {"delete policy prefix-list kubendt-10-0-0-2-in"}, {"set policy route-map kubendt-10-0-0-2-in rule 10 action permit"}, {"set policy route-map kubendt-10-0-0-2-in rule 10 set local-preference 200"},
			{"set protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast route-map import kubendt-10-0-0-2-in"}}},
		{"export policy v6, prepend and a med of 0", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "fd00::2", Export: true, MED: ptr.To(0), Prepend: []int{65001, 65001}, V6: true}), [][]string{
			{"delete policy route-map kubendt-fd00--2-out"}, {"delete policy prefix-list6 kubendt-fd00--2-out"}, {"set policy route-map kubendt-fd00--2-out rule 10 action permit"}, {`set policy route-map kubendt-fd00--2-out rule 10 set as-path prepend "65001 65001"`},
			{"set policy route-map kubendt-fd00--2-out rule 10 set metric 0"}, {"set protocols bgp neighbor fd00::2 address-family ipv6-unicast route-map export kubendt-fd00--2-out"}}},
		{"no export policy", d.BGPRemovePolicy("10.0.0.2", true, false), [][]string{{"delete protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast route-map export"}, {"delete policy route-map kubendt-10-0-0-2-out"}, {"delete policy prefix-list kubendt-10-0-0-2-out"}}},
		{"import filter: what is denied, the rest let through", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.2", Deny: []string{"10.9.0.0/16", "0.0.0.0/0"}}), [][]string{
			{"delete policy route-map kubendt-10-0-0-2-in"}, {"delete policy prefix-list kubendt-10-0-0-2-in"},
			{"set policy prefix-list kubendt-10-0-0-2-in rule 5 action deny"}, {"set policy prefix-list kubendt-10-0-0-2-in rule 5 prefix 10.9.0.0/16"}, {"set policy prefix-list kubendt-10-0-0-2-in rule 5 le 32"},
			{"set policy prefix-list kubendt-10-0-0-2-in rule 10 action deny"}, {"set policy prefix-list kubendt-10-0-0-2-in rule 10 prefix 0.0.0.0/0"},
			{"set policy prefix-list kubendt-10-0-0-2-in rule 15 action permit"}, {"set policy prefix-list kubendt-10-0-0-2-in rule 15 prefix 0.0.0.0/0"}, {"set policy prefix-list kubendt-10-0-0-2-in rule 15 le 32"},
			{"set policy route-map kubendt-10-0-0-2-in rule 10 action permit"}, {"set policy route-map kubendt-10-0-0-2-in rule 10 match ip address prefix-list kubendt-10-0-0-2-in"},
			{"set protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast route-map import kubendt-10-0-0-2-in"}}},
		{"export filter v6: only what is permitted", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "fd00::2", Export: true, Permit: []string{"fd00:1::/32"}, MED: ptr.To(5), V6: true}), [][]string{
			{"delete policy route-map kubendt-fd00--2-out"}, {"delete policy prefix-list6 kubendt-fd00--2-out"},
			{"set policy prefix-list6 kubendt-fd00--2-out rule 5 action permit"}, {"set policy prefix-list6 kubendt-fd00--2-out rule 5 prefix fd00:1::/32"}, {"set policy prefix-list6 kubendt-fd00--2-out rule 5 le 128"},
			{"set policy route-map kubendt-fd00--2-out rule 10 action permit"}, {"set policy route-map kubendt-fd00--2-out rule 10 match ipv6 address prefix-list kubendt-fd00--2-out"},
			{"set policy route-map kubendt-fd00--2-out rule 10 set metric 5"}, {"set protocols bgp neighbor fd00::2 address-family ipv6-unicast route-map export kubendt-fd00--2-out"}}},
		{"aggregate, written anew", d.BGPAddAggregate("10.1.0.0/16", false, false), [][]string{{"delete protocols bgp address-family ipv4-unicast aggregate-address 10.1.0.0/16"}, {"set protocols bgp address-family ipv4-unicast aggregate-address 10.1.0.0/16"}}},
		{"aggregate alone v6", d.BGPAddAggregate("fd00:1::/32", true, true), [][]string{{"delete protocols bgp address-family ipv6-unicast aggregate-address fd00:1::/32"}, {"set protocols bgp address-family ipv6-unicast aggregate-address fd00:1::/32"},
			{"set protocols bgp address-family ipv6-unicast aggregate-address fd00:1::/32 summary-only"}}},
		{"no aggregate", d.BGPRemoveAggregate("10.1.0.0/16", false), [][]string{{"delete protocols bgp address-family ipv4-unicast aggregate-address 10.1.0.0/16"}}},
		{"redistribute with a metric", d.BGPRedistribute(capabilities.Redistribution{Source: "rip", Metric: ptr.To(77)}, false), [][]string{{"delete protocols bgp address-family ipv4-unicast redistribute rip"},
			{"set protocols bgp address-family ipv4-unicast redistribute rip"}, {"set protocols bgp address-family ipv4-unicast redistribute rip metric 77"}}},
		{"network v4", d.BGPAddNetwork("10.1.0.0/24", false), [][]string{{"set protocols bgp address-family ipv4-unicast network 10.1.0.0/24"}}},
		{"no network v6", d.BGPRemoveNetwork("fd00:1::/64", true), [][]string{{"delete protocols bgp address-family ipv6-unicast network fd00:1::/64"}}},
		{"redistribute ospf v6", d.BGPRedistribute(capabilities.Redistribution{Source: "ospf"}, true), [][]string{{"delete protocols bgp address-family ipv6-unicast redistribute ospfv3"}, {"set protocols bgp address-family ipv6-unicast redistribute ospfv3"}}},
		{"redistribute rip v6", d.BGPRedistribute(capabilities.Redistribution{Source: "rip"}, true), [][]string{{"delete protocols bgp address-family ipv6-unicast redistribute ripng"}, {"set protocols bgp address-family ipv6-unicast redistribute ripng"}}},
		{"no redistribute v4", d.BGPRemoveRedistribute("connected", false), [][]string{{"delete protocols bgp address-family ipv4-unicast redistribute connected"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSISIS(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router level-2", d.ISISSetRouter("49.0001.0000.0000.0001.00", "level-2"), [][]string{{"set protocols isis net 49.0001.0000.0000.0001.00"}, {"set protocols isis lsp-mtu 1277"}, {"set protocols isis level level-2"}}},
		{"router default level", d.ISISSetRouter("49.0001.0000.0000.0001.00", ""), [][]string{{"set protocols isis net 49.0001.0000.0000.0001.00"}, {"set protocols isis lsp-mtu 1277"}, {"delete protocols isis level"}}},
		{"no router", d.ISISRemoveRouter(), [][]string{{"delete protocols isis"}}},
		{"interface", d.ISISAddInterface("eth1", "", true, true), [][]string{{"set protocols isis interface eth1"}, {"delete protocols isis interface eth1 circuit-type"}}},
		{"interface level-1, family ignored", d.ISISAddInterface("eth1", "level-1", false, true), [][]string{{"set protocols isis interface eth1"}, {"set protocols isis interface eth1 circuit-type level-1"}}},
		{"interface level-2 is level-2-only", d.ISISAddInterface("eth1", "level-2", true, true), [][]string{{"set protocols isis interface eth1"}, {"set protocols isis interface eth1 circuit-type level-2-only"}}},
		{"no interface", d.ISISRemoveInterface("eth1"), [][]string{{"delete protocols isis interface eth1"}}},
		{"passive", d.ISISPassiveInterface("eth1"), [][]string{{"set protocols isis interface eth1 passive"}}},
		{"metric", d.ISISSetMetric("eth1", 50), [][]string{{"set protocols isis interface eth1 metric 50"}}},
		{"point-to-point", d.ISISSetNetworkType("eth1", "point-to-point"), [][]string{{"set protocols isis interface eth1 network point-to-point"}}},
		{"no network type", d.ISISRemoveNetworkType("eth1"), [][]string{{"delete protocols isis interface eth1 network"}}},
		{"redistribute v4", d.ISISRedistribute(capabilities.Redistribution{Source: "connected"}, "level-2", false), [][]string{{"delete protocols isis redistribute ipv4 connected level-2"}, {"set protocols isis redistribute ipv4 connected level-2"}}},
		{"redistribute ospf v6, by the name IS-IS gives it", d.ISISRedistribute(capabilities.Redistribution{Source: "ospf"}, "level-2", true), [][]string{{"delete protocols isis redistribute ipv6 ospf6 level-2"}, {"set protocols isis redistribute ipv6 ospf6 level-2"}}},
		{"redistribute rip v6", d.ISISRedistribute(capabilities.Redistribution{Source: "rip"}, "level-1", true), [][]string{{"delete protocols isis redistribute ipv6 ripng level-1"}, {"set protocols isis redistribute ipv6 ripng level-1"}}},
		{"no redistribute ospf v6 drops the source node", d.ISISRemoveRedistribute("ospf", "level-1", true), [][]string{{"delete protocols isis redistribute ipv6 ospf6"}}},
		{"default v6", d.ISISOriginateDefault("level-2", true), [][]string{{"set protocols isis default-information originate ipv6 level-2 always"}}},
		{"no default v4 level-1", d.ISISRemoveOriginateDefault("level-1", false), [][]string{{"delete protocols isis default-information originate ipv4 level-1"}}},
		{"overload", d.ISISSetOverloadBit(), [][]string{{"set protocols isis set-overload-bit"}}},
		{"no overload", d.ISISRemoveOverloadBit(), [][]string{{"delete protocols isis set-overload-bit"}}},
		{"timers", d.ISISSetTimers("eth1", 1, 3), [][]string{{"set protocols isis interface eth1 hello-interval 1"}, {"set protocols isis interface eth1 hello-multiplier 3"}}},
		{"no timers", d.ISISRemoveTimers("eth1"), [][]string{{"delete protocols isis interface eth1 hello-interval"}, {"delete protocols isis interface eth1 hello-multiplier"}}},
		{"interface md5", d.ISISSetAuthentication("eth1", "md5", "s3cret"), [][]string{{"delete protocols isis interface eth1 password"}, {"set protocols isis interface eth1 password md5 s3cret"}}},
		{"interface plain", d.ISISSetAuthentication("eth1", "plain", "s3cret"), [][]string{{"delete protocols isis interface eth1 password"}, {"set protocols isis interface eth1 password plaintext-password s3cret"}}},
		{"no interface key", d.ISISRemoveAuthentication("eth1"), [][]string{{"delete protocols isis interface eth1 password"}}},
		{"level-1 is the area's", d.ISISSetAreaAuthentication("level-1", "md5", "s3cret"), [][]string{{"delete protocols isis area-password"}, {"set protocols isis area-password md5 s3cret"}}},
		{"level-2 is the domain's", d.ISISSetAreaAuthentication("level-2", "plain", "s3cret"), [][]string{{"delete protocols isis domain-password"}, {"set protocols isis domain-password plaintext-password s3cret"}}},
		{"no domain key", d.ISISRemoveAreaAuthentication("level-2"), [][]string{{"delete protocols isis domain-password"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestVyOSNAT66(t *testing.T) {
	var d VyOSRouterDriver
	v4 := d.EnableSNAT("eth2", false)
	v6 := d.EnableSNAT("eth2", true)
	if v4[0][0] != "set nat source rule "+vyosNATRuleNum("eth2", 100)+" outbound-interface name eth2" || v4[1][0] != "set nat source rule "+vyosNATRuleNum("eth2", 100)+" source address 0.0.0.0/0" {
		t.Errorf("SNAT v4: %v", v4)
	}
	if v6[0][0] != "set nat66 source rule "+vyosNATRuleNum("eth2", 100)+" outbound-interface name eth2" || v6[1][0] != "set nat66 source rule "+vyosNATRuleNum("eth2", 100)+" source prefix ::/0" || v6[2][0] != "set nat66 source rule "+vyosNATRuleNum("eth2", 100)+" translation address masquerade" {
		t.Errorf("SNAT v6: %v", v6)
	}
	if got := d.DisableSNAT("eth2", true); got[0][0] != "delete nat66 source rule "+vyosNATRuleNum("eth2", 100) {
		t.Errorf("no SNAT v6: %v", got)
	}
	dnat := d.EnableDNAT("eth2", 8080, "fd00:20::10", 80, "tcp", true)
	rule := vyosNATRuleNum("eth28080tcp", 200)
	if dnat[0][0] != "set nat66 destination rule "+rule+" inbound-interface name eth2" || dnat[3][0] != "set nat66 destination rule "+rule+" translation address fd00:20::10" || dnat[4][0] != "set nat66 destination rule "+rule+" translation port 80" {
		t.Errorf("DNAT v6: %v", dnat)
	}
	if got := d.DisableDNAT("eth2", 8080, "fd00:20::10", 80, "tcp", true); got[0][0] != "delete nat66 destination rule "+rule {
		t.Errorf("no DNAT v6: %v", got)
	}
}

// A forward on the guest's cluster interface brings a source rule that
// masquerades what it sends to the server, and takes it when it goes.
// The image masquerades what a forward on eth0 sends in, so the forward is
// the same rule on the cluster interface as on a link.
func TestVyOSForwardOnTheClusterInterface(t *testing.T) {
	var d VyOSRouterDriver
	on := d.EnableDNAT("eth0", 8080, "10.0.8.10", 80, "tcp", false)
	if len(on) != 5 || on[0][0] != "set nat destination rule "+vyosNATRuleNum("eth08080tcp", 200)+" inbound-interface name eth0" {
		t.Errorf("a forward on eth0: %v", on)
	}
	for _, c := range on {
		if strings.Contains(c[0], "nat source") {
			t.Errorf("a source rule next to the forward: %q", c[0])
		}
	}
	if off := d.DisableDNAT("eth0", 8080, "10.0.8.10", 80, "tcp", false); len(off) != 1 {
		t.Errorf("removed: %v", off)
	}
}

func TestVyOSNAT64(t *testing.T) {
	var d VyOSRouterDriver
	if got := d.NAT64Enable("64:ff9b::/96", "172.22.19.0/24"); len(got) != 3 || got[0][0] != "set nat64 source rule 1 source prefix 64:ff9b::/96" || got[1][0] != "set nat64 source rule 1 translation pool 1 address 172.22.19.0/24" || got[2][0] != "set nat64 source rule 1 translation pool 1 port 1024-32767" {
		t.Errorf("enable: %v", got)
	}
	if got := d.NAT64Disable(); got[0][0] != "delete nat64" {
		t.Errorf("disable: %v", got)
	}
}

func TestVyOSVtyshArgvQuotesTheCommand(t *testing.T) {
	got := vyosVtyshArgv("show bgp summary json")
	if len(got) != 5 || got[0] != "ssh_qemu" || got[1] != "sudo" || got[2] != "vtysh" || got[3] != "-c" || got[4] != "'show bgp summary json'" {
		t.Errorf("argv: %v", got)
	}
}

func TestVyOSMACAndStaticNeighbor(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"mac", d.SetMAC("eth1", "02:00:00:00:01:01"), [][]string{{"set interfaces ethernet eth1 mac 02:00:00:00:01:01"}}},
		{"mac on a vif", d.SetMAC("eth1.10", "02:00:00:00:01:0a"), [][]string{{"set interfaces ethernet eth1 vif 10 mac 02:00:00:00:01:0a"}}},
		{"static arp", d.AddStaticNeighbor("eth1", "10.0.1.2", "08:00:00:00:01:11"), [][]string{{"set protocols static arp interface eth1 address 10.0.1.2 mac 08:00:00:00:01:11"}}},
		{"remove static arp", d.RemoveStaticNeighbor("eth1", "10.0.1.2"), [][]string{{"delete protocols static arp interface eth1 address 10.0.1.2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// lo and the added loopbacks sit under their own nodes, not under ethernet.
func TestVyOSLoopbacks(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"address on lo", d.SetIP("lo", "10.255.0.1/32"), [][]string{{"set interfaces loopback lo address 10.255.0.1/32"}}},
		{"replace on lo", d.ReplaceIP("lo", "10.255.0.2/32"), [][]string{
			{"delete interfaces loopback lo address"},
			{"set interfaces loopback lo address 10.255.0.2/32"},
		}},
		{"remove from lo", d.RemoveIP("lo", "10.255.0.1/32"), [][]string{{"delete interfaces loopback lo address 10.255.0.1/32"}}},
		{"add", d.AddLoopback("dum0", ""), [][]string{{"set interfaces dummy dum0"}}},
		{"add with an address", d.AddLoopback("dum1", "10.0.50.1/24"), [][]string{
			{"set interfaces dummy dum1"},
			{"set interfaces dummy dum1 address 10.0.50.1/24"},
		}},
		{"address on an added one", d.SetIP("dum0", "fd00:50::1/64"), [][]string{{"set interfaces dummy dum0 address fd00:50::1/64"}}},
		{"down", d.LinkDown("dum0"), [][]string{{"set interfaces dummy dum0 disable"}}},
		{"remove", d.RemoveLoopback("dum0"), [][]string{{"delete interfaces dummy dum0"}}},
		{"an interface of a link", d.SetIP("eth1", "10.0.1.2/30"), [][]string{{"set interfaces ethernet eth1 address 10.0.1.2/30"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// What the guest's config holds of a removed interface outside the
// interface's own node, and only that.
func TestVyOSLDP(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name      string
		got, want [][]string
	}{
		{"the id, which the sessions run from too", d.LDPSetRouter("10.0.255.1"), [][]string{{"set protocols mpls ldp router-id 10.0.255.1"}, {"set protocols mpls ldp discovery transport-ipv4-address 10.0.255.1"}}},
		{"an interface, with MPLS on it", d.LDPAddInterface("eth2"), [][]string{{"set protocols mpls interface eth2"}, {"set protocols mpls ldp interface eth2"}}},
		{"an interface out", d.LDPRemoveInterface("eth2"), [][]string{{"delete protocols mpls ldp interface eth2"}}},
		{"all of it", d.LDPRemoveRouter(), [][]string{{"delete protocols mpls ldp"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}

	// An interface that goes takes its LDP and its MPLS, which VyOS holds as a
	// list and would not let the interface go from. The only one LDP has stays
	// in it and is said, VyOS keeps LDP with one or more, and MPLS still goes.
	var cfg map[string]interface{}
	raw := `{"protocols":{"mpls":{"interface":["eth1","eth2"],"ldp":{"router-id":"10.0.255.1","interface":{"eth1":{},"eth2":{}}}}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	lines, kept := vyosForgetInterfaceLines(cfg, []string{"eth2"})
	if !reflect.DeepEqual(lines, [][]string{{"delete protocols mpls ldp interface eth2"}, {"delete protocols mpls interface eth2"}}) || len(kept) != 0 {
		t.Errorf("one of two: %v, kept %v", lines, kept)
	}
	lines, kept = vyosForgetInterfaceLines(cfg, []string{"eth1", "eth2"})
	if !reflect.DeepEqual(lines, [][]string{{"delete protocols mpls interface eth1"}, {"delete protocols mpls interface eth2"}}) || !reflect.DeepEqual(kept, map[string][]string{"ldp": {"eth1", "eth2"}}) {
		t.Errorf("both: %v, kept %v", lines, kept)
	}
	// With one interface VyOS shows the list as a word.
	raw = `{"protocols":{"mpls":{"interface":"eth1","ldp":{"router-id":"10.0.255.1","interface":{"eth1":{}}}}}}`
	cfg = nil
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	lines, kept = vyosForgetInterfaceLines(cfg, []string{"eth1"})
	if !reflect.DeepEqual(lines, [][]string{{"delete protocols mpls interface eth1"}}) || !reflect.DeepEqual(kept, map[string][]string{"ldp": {"eth1"}}) {
		t.Errorf("the only one: %v, kept %v", lines, kept)
	}
}

func TestVyOSSegmentRouting(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name      string
		got, want [][]string
	}{
		{"the block", d.ISISSetSegmentRouting(16000, 23999), [][]string{{"set protocols isis segment-routing global-block low-label-value 16000"}, {"set protocols isis segment-routing global-block high-label-value 23999"}}},
		{"all of it", d.ISISRemoveSegmentRouting(), [][]string{{"delete protocols isis segment-routing"}}},
		{"an index, by its prefix", d.ISISSetNodeIndex("10.0.255.1/32", 1), [][]string{{"set protocols isis segment-routing prefix 10.0.255.1/32 index value 1"}}},
		{"an index out", d.ISISRemoveNodeIndex("10.0.255.1/32"), [][]string{{"delete protocols isis segment-routing prefix 10.0.255.1/32"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
	// A link that comes to a running router: its NIC, then MPLS on it where
	// segment routing runs and nothing where it does not.
	got := d.AttachInterface("eth3")
	if len(got) != 2 || !reflect.DeepEqual(got[0], []string{vyosHotplug, "add", "eth3"}) ||
		!strings.HasPrefix(got[1][2], `vyos_api retrieve '{"op":"showConfig","path":["protocols","isis","segment-routing"]}' >/dev/null 2>&1 || exit 0; `) ||
		!strings.Contains(got[1][2], `vyos_api configure '[{"op":"set","path":["protocols","mpls","interface","eth3"]}]'`) {
		t.Errorf("a link that comes: %q", got)
	}
}

// MPLS on the links is one list for LDP and segment routing: what each
// action leaves of it, from the guest's config before the action.
func TestVyOSMPLSLeftovers(t *testing.T) {
	const links = `"interfaces":{"ethernet":{"eth0":{},"eth1":{},"eth2":{},"eth10":{}},"dummy":{"dum0":{}}}`
	const block = `"global-block":{"low-label-value":"16000","high-label-value":"23999"}`
	const index = `"prefix":{"10.0.255.1/32":{"index":{"value":"1"}}}`
	const ldp = `"ldp":{"router-id":"10.0.255.1","interface":{"eth1":{}}}`
	on := [][]string{{"set protocols mpls interface eth1"}, {"set protocols mpls interface eth2"}, {"set protocols mpls interface eth10"}}
	for _, c := range []struct {
		name string
		cfg  string
		a    types.ActionEntry
		want [][]string
	}{
		{"segment routing starts: every link, eth0 and the loopbacks left out", `{` + links + `,"protocols":{"isis":{}}}`,
			types.ActionEntry{Type: "isis_set_segment_routing"}, on},
		{"an index ahead of the block starts it too", `{` + links + `,"protocols":{"isis":{}}}`,
			types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.0.255.1/32", Index: 1}, on},
		{"beside LDP only the links it lacks", `{` + links + `,"protocols":{"isis":{},"mpls":{"interface":"eth1",` + ldp + `}}}`,
			types.ActionEntry{Type: "isis_set_segment_routing"}, on[1:]},
		{"set again, nothing", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_set_segment_routing"}, nil},
		{"segment routing stops with nothing else: the whole node", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_remove_segment_routing"}, [][]string{{"delete protocols mpls"}}},
		{"it stops beside LDP: LDP's interface stays", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"],` + ldp + `}}}`,
			types.ActionEntry{Type: "isis_remove_segment_routing"}, [][]string{{"delete protocols mpls interface eth2"}, {"delete protocols mpls interface eth10"}}},
		{"IS-IS stops and takes it along", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_remove_router"}, [][]string{{"delete protocols mpls"}}},
		{"IS-IS stops with no segment routing: LDP's MPLS is not its own", `{` + links + `,"protocols":{"isis":{},"mpls":{"interface":"eth1",` + ldp + `}}}`,
			types.ActionEntry{Type: "isis_remove_router"}, nil},
		{"an index out with the block set", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `,` + index + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.0.255.1"}, nil},
		{"the only index of a router with no block: segment routing goes", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + index + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.0.255.1"}, [][]string{{"delete protocols isis segment-routing"}, {"delete protocols mpls"}}},
		{"an index that is not there", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + index + `}},"mpls":{"interface":["eth1","eth2","eth10"]}}}`,
			types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.0.255.9"}, nil},
		{"LDP stops alone: the whole node", `{` + links + `,"protocols":{"mpls":{"interface":"eth1",` + ldp + `}}}`,
			types.ActionEntry{Type: "ldp_remove_router"}, [][]string{{"delete protocols mpls"}}},
		{"LDP stops beside segment routing: MPLS stays on the links", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"],` + ldp + `}}}`,
			types.ActionEntry{Type: "ldp_remove_router"}, nil},
		{"an LDP interface out: MPLS off it", `{` + links + `,"protocols":{"mpls":{"interface":["eth1","eth2"],"ldp":{"router-id":"10.0.255.1","interface":{"eth1":{},"eth2":{}}}}}}`,
			types.ActionEntry{Type: "ldp_remove_interface", Iface: "eth2"}, [][]string{{"delete protocols mpls interface eth2"}}},
		{"LDP's last interface out: MPLS off it alone, the commit is VyOS's to refuse", `{` + links + `,"protocols":{"mpls":{"interface":"eth1",` + ldp + `}}}`,
			types.ActionEntry{Type: "ldp_remove_interface", Iface: "eth1"}, [][]string{{"delete protocols mpls interface eth1"}}},
		{"an LDP interface that is not there, on a router with no LDP", `{` + links + `,"protocols":{"isis":{}}}`,
			types.ActionEntry{Type: "ldp_remove_interface", Iface: "eth1"}, nil},
		{"an LDP interface out beside segment routing: MPLS stays", `{` + links + `,"protocols":{"isis":{"segment-routing":{` + block + `}},"mpls":{"interface":["eth1","eth2","eth10"],` + ldp + `}}}`,
			types.ActionEntry{Type: "ldp_remove_interface", Iface: "eth1"}, nil},
	} {
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(c.cfg), &cfg); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !(VyOSRouterDriver{}).LeavesLeftovers(c.a) {
			t.Errorf("%s: %s reads nothing", c.name, c.a.Type)
		}
		if got := vyosMPLSLeftovers(cfg, c.a); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

func TestVyOSForgetInterfaceLines(t *testing.T) {
	var cfg map[string]interface{}
	raw := `{"interfaces":{"ethernet":{"eth1":{},"eth2":{},"eth3":{}}},
		"protocols":{
			"ospf":{"interface":{"eth1":{"cost":"10"},"eth2":{"cost":"30"},"eth2.10":{"passive":{}},"eth20":{"cost":"5"}},"area":{"0":{"network":"10.0.0.0/24"}}},
			"ospfv3":{"interface":{"eth2":{"area":"0"}}},
			"isis":{"interface":{"eth3":{}}},
			"static":{"arp":{"interface":{"eth2":{"address":{"10.0.0.9":{"mac":"02:00:00:00:00:09"}}}}}},
			"rip":{"passive-interface":["eth1","eth2"]},
			"ripng":{"passive-interface":"eth3"}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	var kept map[string][]string
	lines := func(ifaces ...string) []string {
		var out []string
		var commands [][]string
		commands, kept = vyosForgetInterfaceLines(cfg, ifaces)
		for _, c := range commands {
			out = append(out, strings.Join(c, " "))
		}
		return out
	}
	want := []string{
		"delete protocols ospf interface eth2",
		"delete protocols ospf interface eth2.10",
		"delete protocols ospfv3 interface eth2",
		"delete protocols static arp interface eth2",
		"delete protocols rip passive-interface eth2",
	}
	if got := lines("eth2"); !reflect.DeepEqual(got, want) {
		t.Errorf("eth2: got %v, want %v", got, want)
	}
	// eth3 is the router's only IS-IS interface: VyOS would refuse its delete,
	// so it is left and said, and the rest still goes.
	if got := lines("eth3"); !reflect.DeepEqual(got, []string{"delete protocols ripng passive-interface eth3"}) || !reflect.DeepEqual(kept, map[string][]string{"isis": {"eth3"}}) {
		t.Errorf("eth3: %v, kept %v", got, kept)
	}
	// With another interface in IS-IS it goes like the others.
	cfg["protocols"].(map[string]interface{})["isis"].(map[string]interface{})["interface"].(map[string]interface{})["eth1"] = map[string]interface{}{}
	if got := lines("eth3"); !reflect.DeepEqual(got, []string{"delete protocols isis interface eth3", "delete protocols ripng passive-interface eth3"}) || len(kept) != 0 {
		t.Errorf("eth3 with eth1 in IS-IS: %v, kept %v", got, kept)
	}
	// A subinterface or a loopback an action deletes: its own settings, an
	// undo's empty node included, and not its parent's.
	ospf := cfg["protocols"].(map[string]interface{})["ospf"].(map[string]interface{})["interface"].(map[string]interface{})
	ospf["dum0"] = map[string]interface{}{}
	if got := lines("eth2.10"); !reflect.DeepEqual(got, []string{"delete protocols ospf interface eth2.10"}) {
		t.Errorf("eth2.10: %v", got)
	}
	if got := lines("dum0"); !reflect.DeepEqual(got, []string{"delete protocols ospf interface dum0"}) {
		t.Errorf("dum0: %v", got)
	}
	// A bridge's port leaves it first, VyOS does not delete one otherwise.
	cfg["interfaces"].(map[string]interface{})["bridge"] = map[string]interface{}{
		"br0": map[string]interface{}{"mtu": "1450", "member": map[string]interface{}{"interface": map[string]interface{}{"eth5": map[string]interface{}{}, "eth6": map[string]interface{}{}}}},
		"br1": map[string]interface{}{"mtu": "1450"},
	}
	if got := lines("eth5"); !reflect.DeepEqual(got, []string{"delete interfaces bridge br0 member interface eth5"}) {
		t.Errorf("eth5, a port of br0: %v", got)
	}
	// Nothing held, nothing to delete: no commit is made for it.
	if got := lines("eth4"); len(got) != 0 {
		t.Errorf("eth4: %v", got)
	}
	if got, kept := vyosForgetInterfaceLines(map[string]interface{}{}, []string{"eth2"}); len(got) != 0 || len(kept) != 0 {
		t.Errorf("an empty config: %v %v", got, kept)
	}
}

func TestVyOSFirewall(t *testing.T) {
	var d VyOSRouterDriver
	fwd := "firewall ipv4 forward filter rule 20"
	in := "firewall ipv4 input filter rule 10"
	out := "firewall ipv6 output filter rule 5"
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"forward, every match", d.AddFirewallRule(capabilities.FirewallRule{Chain: "forward", Number: 20, Action: "reject", InIface: "eth1", OutIface: "eth2", Source: "10.1.0.0/24", Destination: "10.2.0.10/32", Protocol: "tcp", DstPort: 80, States: []string{"new"}}),
			[][]string{{"delete " + fwd}, {"set " + fwd + " action reject"}, {"set " + fwd + " inbound-interface name eth1"}, {"set " + fwd + " outbound-interface name eth2"},
				{"set " + fwd + " source address 10.1.0.0/24"}, {"set " + fwd + " destination address 10.2.0.10/32"}, {"set " + fwd + " protocol tcp"}, {"set " + fwd + " destination port 80"}, {"set " + fwd + " state new"}}},
		{"input goes to VyOS's input chain", d.AddFirewallRule(capabilities.FirewallRule{Chain: "input", Number: 10, Action: "accept", States: []string{"established", "related"}}),
			[][]string{{"delete " + in}, {"set " + in + " action accept"}, {"set " + in + " state established"}, {"set " + in + " state related"}}},
		{"ICMP on IPv6 is ipv6-icmp", d.AddFirewallRule(capabilities.FirewallRule{V6: true, Chain: "output", Number: 5, Action: "drop", Protocol: "icmp"}),
			[][]string{{"delete " + out}, {"set " + out + " action drop"}, {"set " + out + " protocol ipv6-icmp"}}},
		{"remove forward", d.RemoveFirewallRule(false, "forward", 20), [][]string{{"delete " + fwd}}},
		{"remove input", d.RemoveFirewallRule(true, "input", 10), [][]string{{"delete firewall ipv6 input filter rule 10"}}},
		{"forward policy", d.SetFirewallPolicy(false, "forward", "drop"), [][]string{{"set firewall ipv4 forward filter default-action drop"}}},
		{"input policy", d.SetFirewallPolicy(false, "input", "drop"), [][]string{{"set firewall ipv4 input filter default-action drop"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// The two vyos_filter tables are a guest's own output (rolling 2026.12.10),
// with a chain, a group and a jump the user made by hand next to the rules
// the actions wrote.
func TestVyOSFirewallRules(t *testing.T) {
	ruleset := `table ip vyos_nat {
	chain POSTROUTING {
		type nat hook postrouting priority srcnat; policy accept;
		oifname "eth0" counter packets 3 bytes 180 masquerade comment "SRC-NAT-100"
	}
}
table ip vyos_filter {
	set N_SERVERS {
		type ipv4_addr
		flags interval
		auto-merge
		elements = { 10.0.4.0/24 }
	}

	chain VYOS_FORWARD_filter {
		type filter hook forward priority filter; policy accept;
		ct state { established, related } counter packets 0 bytes 0 accept comment "ipv4-FWD-filter-10"
		ip daddr 10.2.0.10 tcp dport 80 ip saddr 10.1.0.0/24 iifname "eth1" oifname "eth10" counter packets 0 bytes 0 reject comment "ipv4-FWD-filter-20"
		counter packets 0 bytes 0 drop comment "FWD-filter default-action drop"
	}

	chain VYOS_INPUT_filter {
		type filter hook input priority filter; policy accept;
		ct state { established, related } counter packets 2 bytes 168 accept comment "ipv4-INP-filter-10"
		meta l4proto icmp counter packets 1 bytes 84 accept comment "ipv4-INP-filter-20"
		counter packets 0 bytes 0 jump NAME_OTHER comment "ipv4-INP-filter-30"
		counter packets 0 bytes 0 drop comment "INP-filter default-action drop"
	}

	chain VYOS_OUTPUT_filter {
		type filter hook output priority filter; policy accept;
		udp dport 9999 counter packets 0 bytes 0 drop comment "ipv4-OUT-filter-5"
		counter packets 3 bytes 252 drop comment "OUT-filter default-action drop"
	}

	chain VYOS_OUTPUT_raw {
		type filter hook output priority raw; policy accept;
		counter packets 3 bytes 252 accept comment "OUT-raw default-action accept"
	}

	chain VYOS_PREROUTING_raw {
		type filter hook prerouting priority raw; policy accept;
		counter packets 3 bytes 252 accept comment "PRE-raw default-action accept"
	}

	chain VYOS_FRAG_MARK {
		type filter hook prerouting priority -450; policy accept;
		ip frag-off & 0x3fff != 0x0 meta mark set meta mark | 0x80000000 return
	}

	chain VYOS_FRAG_UNMARK_FWD {
		type filter hook forward priority filter + 10; policy accept;
		meta mark 0x80000000/1 meta mark set meta mark & 0x7fffffff
	}

	chain VYOS_FRAG_UNMARK_INP {
		type filter hook input priority filter + 10; policy accept;
		meta mark 0x80000000/1 meta mark set meta mark & 0x7fffffff
	}

	chain NAME_OTHER {
		ip saddr @N_SERVERS counter packets 0 bytes 0 accept comment "ipv4-NAM-OTHER-5"
		counter packets 0 bytes 0 drop comment "NAM-OTHER default-action drop"
	}
}
table ip6 vyos_filter {
	chain VYOS_IPV6_FORWARD_filter {
		type filter hook forward priority filter; policy accept;
		counter packets 0 bytes 0 accept comment "FWD-filter default-action accept"
	}

	chain VYOS_IPV6_INPUT_filter {
		type filter hook input priority filter; policy accept;
		ct state established iifname "eth1" counter packets 1 bytes 104 accept comment "ipv6-INP-filter-10"
		meta l4proto ipv6-icmp counter packets 2 bytes 176 accept comment "ipv6-INP-filter-20"
		counter packets 0 bytes 0 drop comment "INP-filter default-action drop"
	}

	chain VYOS_IPV6_OUTPUT_raw {
		type filter hook output priority raw; policy accept;
		counter packets 3 bytes 280 accept comment "OUT-raw default-action accept"
	}

	chain VYOS_IPV6_OUTPUT_filter {
		type filter hook output priority filter; policy accept;
		counter packets 3 bytes 280 accept comment "OUT-filter default-action accept"
	}

	chain VYOS_IPV6_PREROUTING_raw {
		type filter hook prerouting priority raw; policy accept;
		counter packets 3 bytes 280 accept comment "PRE-raw default-action accept"
	}

	chain VYOS_FRAG6_MARK {
		type filter hook prerouting priority -450; policy accept;
		exthdr frag exists meta mark set meta mark | 0x80000000 return
	}

	chain VYOS_FRAG6_UNMARK_FWD {
		type filter hook forward priority filter + 10; policy accept;
		meta mark 0x80000000/1 meta mark set meta mark & 0x7fffffff
	}

	chain VYOS_FRAG6_UNMARK_INP {
		type filter hook input priority filter + 10; policy accept;
		meta mark 0x80000000/1 meta mark set meta mark & 0x7fffffff
	}
}
`
	row := func(family, chain, rule, match, action, packets, bytes string) map[string]string {
		return map[string]string{"family": family, "chain": chain, "rule": rule, "match": match, "action": action, "packets": packets, "bytes": bytes}
	}
	want := capabilities.Rows{
		row("4", "forward", "policy", "", "drop", "0", "0"),
		row("4", "forward", "10", "ct state { established, related }", "accept", "0", "0"),
		row("4", "forward", "20", "ip daddr 10.2.0.10 tcp dport 80 ip saddr 10.1.0.0/24 iifname eth1 oifname eth10", "reject", "0", "0"),
		row("4", "input", "policy", "", "drop", "0", "0"),
		row("4", "input", "10", "ct state { established, related }", "accept", "2", "168"),
		row("4", "input", "20", "meta l4proto icmp", "accept", "1", "84"),
		row("4", "input", "30", "", "jump NAME_OTHER", "0", "0"),
		row("4", "output", "policy", "", "drop", "3", "252"),
		row("4", "output", "5", "udp dport 9999", "drop", "0", "0"),
		row("6", "forward", "policy", "", "accept", "0", "0"),
		row("6", "input", "policy", "", "drop", "0", "0"),
		row("6", "input", "10", "ct state established iifname eth1", "accept", "1", "104"),
		row("6", "input", "20", "meta l4proto ipv6-icmp", "accept", "2", "176"),
		row("6", "output", "policy", "", "accept", "3", "280"),
	}
	if got := parseVyOSFirewall(ruleset); !reflect.DeepEqual(got, want) {
		t.Errorf("parseVyOSFirewall:\n got  %v\n want %v", got, want)
	}
}

// The policies a stopped BGP process leaves are deleted by name, and only
// those: a route-map or a list of the user's own stays.
func TestVyOSPolicyLeftovers(t *testing.T) {
	cfg := map[string]interface{}{"policy": map[string]interface{}{
		"route-map":    map[string]interface{}{"kubendt-10-0-0-2-in": map[string]interface{}{}, "kubendt-fd00--2-out": map[string]interface{}{}, "MINE": map[string]interface{}{}, "kubendt-notes": map[string]interface{}{}},
		"prefix-list":  map[string]interface{}{"kubendt-10-0-0-2-in": map[string]interface{}{}, "customers": map[string]interface{}{}},
		"prefix-list6": map[string]interface{}{"kubendt-fd00--2-out": map[string]interface{}{}},
	}}
	want := [][]string{
		{"delete policy route-map kubendt-10-0-0-2-in"}, {"delete policy route-map kubendt-fd00--2-out"},
		{"delete policy prefix-list kubendt-10-0-0-2-in"}, {"delete policy prefix-list6 kubendt-fd00--2-out"},
	}
	if got := vyosPolicyLeftovers(cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := vyosPolicyLeftovers(map[string]interface{}{}); got != nil {
		t.Errorf("no policy node: got %v", got)
	}
	var d VyOSRouterDriver
	if got := d.LeftoverCommands("ns", "pod", types.ActionEntry{Type: "bgp_add_network", CIDR: "10.1.0.0/24"}); got != nil {
		t.Errorf("an action that leaves nothing: got %v", got)
	}
}

// A bfd node is written anew, so a profile left out of a second call goes.
func TestVyOSBFD(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"ospf on the interface's profile", d.OSPFSetBFD("eth1"), [][]string{{"delete protocols ospf interface eth1 bfd"}, {"set protocols ospf interface eth1 bfd"}, {"set protocols ospf interface eth1 bfd profile kubendt-if-eth1"}}},
		{"no ospf bfd", d.OSPFRemoveBFD("eth1"), [][]string{{"delete protocols ospf interface eth1 bfd"}}},
		{"ospfv3", d.OSPF6SetBFD("eth1"), [][]string{{"delete protocols ospfv3 interface eth1 bfd"}, {"set protocols ospfv3 interface eth1 bfd"}, {"set protocols ospfv3 interface eth1 bfd profile kubendt-if-eth1"}}},
		{"no ospfv3 bfd", d.OSPF6RemoveBFD("eth1"), [][]string{{"delete protocols ospfv3 interface eth1 bfd"}}},
		{"isis, a subinterface's profile with no dot", d.ISISSetBFD("eth2.10"), [][]string{{"delete protocols isis interface eth2.10 bfd"}, {"set protocols isis interface eth2.10 bfd"}, {"set protocols isis interface eth2.10 bfd profile kubendt-if-eth2_10"}}},
		{"no isis bfd", d.ISISRemoveBFD("eth2"), [][]string{{"delete protocols isis interface eth2 bfd"}}},
		{"a profile, whole", d.BFDSetProfile(capabilities.BFDProfile{Name: "fast", Transmit: 100, Receive: 100, Multiplier: 3}), [][]string{{"delete protocols bfd profile fast"},
			{"set protocols bfd profile fast interval transmit 100"}, {"set protocols bfd profile fast interval receive 100"}, {"set protocols bfd profile fast interval multiplier 3"}}},
		{"a profile with one value", d.BFDSetProfile(capabilities.BFDProfile{Name: "fast", Multiplier: 5}), [][]string{{"delete protocols bfd profile fast"}, {"set protocols bfd profile fast interval multiplier 5"}}},
		{"no profile", d.BFDRemoveProfile("fast"), [][]string{{"delete protocols bfd profile fast"}}},
		{"an interface's timers, in its own profile", d.BFDSetInterface("eth1", capabilities.BFDTimers{Transmit: 100, Multiplier: 3}), [][]string{{"delete protocols bfd profile kubendt-if-eth1"},
			{"set protocols bfd profile kubendt-if-eth1 interval transmit 100"}, {"set protocols bfd profile kubendt-if-eth1 interval multiplier 3"}}},
		{"no timers for an interface: its profile emptied and kept", d.BFDRemoveInterface("eth1"), [][]string{{"delete protocols bfd profile kubendt-if-eth1 interval"}, {"set protocols bfd profile kubendt-if-eth1"}}},
		{"a neighbour watched on a profile", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65002, BFD: true, BFDProfile: "fast"})[8:], [][]string{
			{"delete protocols bgp neighbor 10.0.0.2 bfd"}, {"set protocols bgp neighbor 10.0.0.2 bfd"}, {"set protocols bgp neighbor 10.0.0.2 bfd profile fast"}}},
		{"a static route watched by bfd", d.AddMonitoredStaticRoute("10.1.0.0/16", "10.0.0.254", "", 0, ""), [][]string{{"delete protocols static route 10.1.0.0/16 next-hop 10.0.0.254"}, {"set protocols static route 10.1.0.0/16 next-hop 10.0.0.254"},
			{"set protocols static route 10.1.0.0/16 next-hop 10.0.0.254 bfd"}}},
		{"a backup watched on a profile, with its interface", d.AddMonitoredStaticRoute("fd00:99::/64", "fd00:1::2", "eth2", 200, "fast"), [][]string{{"delete protocols static route6 fd00:99::/64 next-hop fd00:1::2"}, {"set protocols static route6 fd00:99::/64 next-hop fd00:1::2"},
			{"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 distance 200"}, {"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 bfd"}, {"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 bfd profile fast"},
			{"set protocols static route6 fd00:99::/64 next-hop fd00:1::2 interface eth2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
}

func TestVyOSRouterAdvert(t *testing.T) {
	var d VyOSRouterDriver
	node := "service router-advert interface eth1"
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"a router and no prefix", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1"}), [][]string{{"delete " + node}, {"set " + node}}},
		{"prefixes and an interval", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1", Prefixes: []string{"fd00:10::/64", "fd00:11::/64"}, Interval: 10}),
			[][]string{{"delete " + node}, {"set " + node}, {"set " + node + " prefix fd00:10::/64"}, {"set " + node + " prefix fd00:11::/64"}, {"set " + node + " interval max 10"}}},
		{"a lifetime is both of a prefix's", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1", Prefixes: []string{"fd00:10::/64"}, Lifetime: 3600}),
			[][]string{{"delete " + node}, {"set " + node}, {"set " + node + " prefix fd00:10::/64 valid-lifetime 3600"}, {"set " + node + " prefix fd00:10::/64 preferred-lifetime 3600"}}},
		{"stopping", d.RARemoveInterface("eth1.10"), [][]string{{"delete service router-advert interface eth1.10"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}

	var cfg map[string]interface{}
	raw := `{"service":{"ntp":{},"router-advert":{"interface":{
		"eth2":{"interval":{"max":"10"},"prefix":{"fd00:20::/64":{"valid-lifetime":"3600","preferred-lifetime":"3600"},"fd00:21::/64":{}}},
		"eth1":{},
		"eth2.10":{"prefix":{"fd00:22::/64":{}}}}}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	want := capabilities.Rows{
		{"interface": "eth1", "prefixes": "", "interval": "600", "lifetime": ""},
		{"interface": "eth2", "prefixes": "fd00:20::/64, fd00:21::/64", "interval": "10", "lifetime": "3600, 2592000"},
		{"interface": "eth2.10", "prefixes": "fd00:22::/64", "interval": "600", "lifetime": "2592000"},
	}
	if got := vyosRouterAdverts(cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("the read:\n got  %v\n want %v", got, want)
	}
	if got := vyosRouterAdverts(map[string]interface{}{}); len(got) != 0 {
		t.Errorf("a config with no advertisements: %v", got)
	}

	// An interface that goes takes its advertisement, and its subinterface's.
	lines, kept := vyosForgetInterfaceLines(cfg, []string{"eth2"})
	if !reflect.DeepEqual(lines, [][]string{{"delete service router-advert interface eth2"}, {"delete service router-advert interface eth2.10"}}) || len(kept) != 0 {
		t.Errorf("forgetting eth2: %v, kept %v", lines, kept)
	}
}

func TestVyOSVRRP(t *testing.T) {
	var d VyOSRouterDriver
	node := "high-availability vrrp group kubendt-eth1-10"
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		// The group's MAC, as an FRR router answers with, and nothing of the
		// version: VyOS speaks 2 unless its whole router is told otherwise.
		{"a group as the router has it", d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "eth1", VRID: 10, Addresses: []string{"10.0.1.254"}}),
			[][]string{{"delete " + node}, {"set " + node + " interface eth1"}, {"set " + node + " vrid 10"}, {"set " + node + " rfc3768-compatibility"}, {"set " + node + " address 10.0.1.254/32"}}},
		{"every option", d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "eth1", VRID: 10, Addresses: []string{"10.0.1.254", "10.0.1.253"}, Priority: 200, Interval: 2, NoPreempt: true}),
			[][]string{{"delete " + node}, {"set " + node + " interface eth1"}, {"set " + node + " vrid 10"}, {"set " + node + " rfc3768-compatibility"}, {"set " + node + " address 10.0.1.254/32"}, {"set " + node + " address 10.0.1.253/32"},
				{"set " + node + " priority 200"}, {"set " + node + " advertise-interval 2"}, {"set " + node + " no-preempt"}}},
		{"removing, on a subinterface", d.VRRPRemoveGroup("eth1.10", 7), [][]string{{"delete high-availability vrrp group kubendt-eth1.10-7"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}

	// The configuration as the guest's API gives it, and keepalived's state.
	var cfg map[string]interface{}
	raw := `{"high-availability":{"vrrp":{"group":{
		"kubendt-eth1-10":{"address":{"10.50.0.253/32":{},"10.50.0.254/32":{}},"advertise-interval":"2","interface":"eth1","no-preempt":{},"priority":"50","rfc3768-compatibility":{},"vrid":"10"},
		"kubendt-eth1.10-7":{"address":{"10.60.0.254/32":{}},"interface":"eth1.10","rfc3768-compatibility":{},"vrid":"7"},
		"by-hand":{"address":{"10.70.0.1/24":{}},"interface":"eth3","vrid":"3"}}}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	state := `[{"data":{"iname":"kubendt-eth1-10","vmac_ifname":"eth1v10v4","vrid":10,"base_priority":50,"adver_int":1,"nopreempt":true,"state":1,"version":2,"vips":["10.50.0.253 dev eth1v10v4@eth1 scope global"]},"stats":{"advert_rcvd":4}},
		{"data":{"iname":"kubendt-eth1.10-7","vrid":7,"state":2,"version":2},"stats":{}},
		{"data":{"iname":"by-hand","vrid":3,"state":3,"version":2},"stats":{}}]`
	want := capabilities.Rows{
		{"interface": "eth1", "vrid": "10", "state": "Backup", "priority": "50", "addresses": "10.50.0.253, 10.50.0.254", "interval": "2", "preempt": "no"},
		{"interface": "eth1.10", "vrid": "7", "state": "Master", "priority": "100", "addresses": "10.60.0.254", "interval": "1", "preempt": "yes"},
		{"interface": "eth3", "vrid": "3", "state": "Fault", "priority": "100", "addresses": "10.70.0.1/24", "interval": "1", "preempt": "yes"},
	}
	if got, err := vyosVRRPGroups(cfg, []byte(state)); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the read:\n got  %v, %v\n want %v", got, err, want)
	}

	// An interface that goes takes its groups, and its subinterface's: VyOS
	// would let it go from under them.
	lines, kept := vyosForgetInterfaceLines(cfg, []string{"eth1"})
	if !reflect.DeepEqual(lines, [][]string{{"delete high-availability vrrp group kubendt-eth1-10"}, {"delete high-availability vrrp group kubendt-eth1.10-7"}}) || len(kept) != 0 {
		t.Errorf("forgetting eth1: %v, kept %v", lines, kept)
	}
	if lines, _ := vyosForgetInterfaceLines(cfg, []string{"eth1.10"}); !reflect.DeepEqual(lines, [][]string{{"delete high-availability vrrp group kubendt-eth1.10-7"}}) {
		t.Errorf("forgetting eth1.10: %v", lines)
	}
}

// The default route on VyOS is the next hops of the route to everything that
// carry no distance: a set leaves one of them, a remove none, and a backup,
// a blackhole or anything else under the route stays as it read.
func TestVyOSDefaultRouteLeavesTheBackups(t *testing.T) {
	var cfg map[string]interface{}
	raw := `{"protocols":{"static":{
		"route":{"0.0.0.0/0":{"next-hop":{"10.0.1.1":{},"10.0.1.5":{"interface":"eth1"},"10.0.2.1":{"distance":"200","bfd":{"profile":"fast"}},"10.0.3.1":{"distance":"210","interface":"eth3"}},
			"blackhole":{"distance":"250"},"description":"the way out"},
			"10.9.0.0/16":{"next-hop":{"10.0.1.1":{}}}},
		"route6":{"::/0":{"next-hop":{"fd00:1::1":{}}}}}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	lines := func(a types.ActionEntry) []string {
		var out []string
		for _, l := range vyosDefaultRouteLeftovers(cfg, a) {
			out = append(out, strings.Join(l, " "))
		}
		return out
	}
	route := "protocols static route 0.0.0.0/0"
	for _, c := range []struct {
		name string
		a    types.ActionEntry
		want []string
	}{
		{"a set takes the other hops with no distance out", types.ActionEntry{Type: "set_default_route", Gateway: "10.0.1.9"},
			[]string{"delete " + route + " next-hop 10.0.1.1", "delete " + route + " next-hop 10.0.1.5"}},
		{"and leaves its own gateway when it is already there", types.ActionEntry{Type: "set_default_route", Gateway: "10.0.1.1"},
			[]string{"delete " + route + " next-hop 10.0.1.5"}},
		{"a remove puts back what carries a distance or is no next hop", types.ActionEntry{Type: "remove_default_route"}, []string{
			"set " + route + " blackhole distance 250",
			`set ` + route + ` description "the way out"`,
			"set " + route + " next-hop 10.0.2.1 bfd profile fast", "set " + route + " next-hop 10.0.2.1 distance 200",
			"set " + route + " next-hop 10.0.3.1 distance 210", "set " + route + " next-hop 10.0.3.1 interface eth3"}},
		{"IPv6 by its gateway", types.ActionEntry{Type: "set_default_route", Gateway: "fd00:1::9"}, []string{"delete protocols static route6 ::/0 next-hop fd00:1::1"}},
		{"IPv6 by its family, with nothing to put back", types.ActionEntry{Type: "remove_default_route", Family: "6"}, nil},
	} {
		if got := lines(c.a); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
	if got := vyosDefaultRouteLeftovers(map[string]interface{}{}, types.ActionEntry{Type: "remove_default_route"}); len(got) != 0 {
		t.Errorf("a config with no static routes: %v", got)
	}
	// A node with nothing under it and a list of values.
	got := vyosSetLines("x", map[string]interface{}{"bfd": map[string]interface{}{}, "address": []interface{}{"10.0.0.1/24", "fd00::1/64"}})
	if want := [][]string{{"set x address 10.0.0.1/24"}, {"set x address fd00::1/64"}, {"set x bfd"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("set lines: %q", got)
	}
}

func TestVyOSDHCP(t *testing.T) {
	var d VyOSRouterDriver
	network := "service dhcp-server shared-network-name kubendt-192.168.1.0-24"
	subnet := network + " subnet 192.168.1.0/24"
	hostfile := []string{"set service dhcp-server hostfile-update"}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		// The subnet's number is its network address, which no other has.
		{"a range and nothing else", d.DHCPAddPool(capabilities.DHCPPool{Subnet: "192.168.1.0/24", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.199"}),
			[][]string{{"delete " + network}, {"set " + subnet + " subnet-id 3232235776"}, {"set " + subnet + " range 0 start 192.168.1.100"}, {"set " + subnet + " range 0 stop 192.168.1.199"}, hostfile}},
		{"every option", d.DHCPAddPool(capabilities.DHCPPool{Subnet: "192.168.1.0/24", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.199", Gateway: "192.168.1.1", DNSServers: []string{"192.168.1.1", "9.9.9.9"}, Domain: "lan", Lifetime: 600,
			Static: []types.DHCPStaticLease{{Hostname: "printer", MAC: "02:00:00:00:01:0a", Address: "192.168.1.20"}}}),
			[][]string{{"delete " + network}, {"set " + subnet + " subnet-id 3232235776"}, {"set " + subnet + " range 0 start 192.168.1.100"}, {"set " + subnet + " range 0 stop 192.168.1.199"},
				{"set " + subnet + " option default-router 192.168.1.1"}, {"set " + subnet + " option name-server 192.168.1.1"}, {"set " + subnet + " option name-server 9.9.9.9"}, {"set " + subnet + " option domain-name lan"},
				{"set " + subnet + " lease 600"}, {"set " + subnet + " static-mapping printer mac 02:00:00:00:01:0a"}, {"set " + subnet + " static-mapping printer ip-address 192.168.1.20"}, hostfile}},
		{"static leases alone", d.DHCPAddPool(capabilities.DHCPPool{Subnet: "10.0.0.4/30", Static: []types.DHCPStaticLease{{Hostname: "a", MAC: "02:00:00:00:00:01", Address: "10.0.0.6"}}}),
			[][]string{{"delete service dhcp-server shared-network-name kubendt-10.0.0.4-30"}, {"set service dhcp-server shared-network-name kubendt-10.0.0.4-30 subnet 10.0.0.4/30 subnet-id 167772164"},
				{"set service dhcp-server shared-network-name kubendt-10.0.0.4-30 subnet 10.0.0.4/30 static-mapping a mac 02:00:00:00:00:01"},
				{"set service dhcp-server shared-network-name kubendt-10.0.0.4-30 subnet 10.0.0.4/30 static-mapping a ip-address 10.0.0.6"}, hostfile}},
		{"removing", d.DHCPRemovePool("192.168.1.0/24"), [][]string{{"delete " + network}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}

	// The server goes with its last pool and stays while another is there,
	// ours or made by hand.
	whole := [][]string{{"delete service dhcp-server"}}
	for _, c := range []struct {
		name string
		cfg  string
		want [][]string
	}{
		{"the only pool", `{"service":{"dhcp-server":{"hostfile-update":{},"shared-network-name":{"kubendt-192.168.1.0-24":{}}}}}`, whole},
		{"another of ours", `{"service":{"dhcp-server":{"shared-network-name":{"kubendt-192.168.1.0-24":{},"kubendt-10.0.0.0-24":{}}}}}`, nil},
		{"one made by hand", `{"service":{"dhcp-server":{"shared-network-name":{"kubendt-192.168.1.0-24":{},"LAN":{}}}}}`, nil},
		{"a server left with none", `{"service":{"dhcp-server":{"hostfile-update":{}}}}`, whole},
		{"no server", `{"service":{"ssh":{}}}`, nil},
	} {
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(c.cfg), &cfg); err != nil {
			t.Fatal(err)
		}
		if got := vyosDHCPLeftovers(cfg, "192.168.1.0/24"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("leftovers, %s: got %q, want %q", c.name, got, c.want)
		}
	}
	if !d.LeavesLeftovers(types.ActionEntry{Type: "dhcp_remove_pool"}) || d.LeavesLeftovers(types.ActionEntry{Type: "dhcp_add_pool"}) {
		t.Error("only the removal of a pool reads the node for what it leaves")
	}

	// Kea's own answer with the guest's clock under it: a lease held, one
	// given back, one reclaimed, one that ran out, one declined, and one of a
	// subnet made by hand.
	var networks map[string]interface{}
	if err := json.Unmarshal([]byte(`{"kubendt-192.168.10.0-24":{"subnet":{"192.168.10.0/24":{"subnet-id":"3232238080","range":{"0":{"start":"192.168.10.100","stop":"192.168.10.199"}}}}},
		"LAN":{"subnet":{"10.0.0.0/24":{"subnet-id":"7"}}}}`), &networks); err != nil {
		t.Fatal(err)
	}
	raw := `{ "arguments": { "leases": [
		{ "cltt": 1797241208, "hostname": "h1", "hw-address": "B6:DD:D7:6F:F0:14", "ip-address": "192.168.10.100", "state": 3, "subnet-id": 3232238080, "valid-lft": 0 },
		{ "cltt": 1797241207, "hostname": "h2.", "hw-address": "7e:4f:82:fc:1b:cc", "ip-address": "192.168.10.101", "state": 0, "subnet-id": 3232238080, "valid-lft": 120 },
		{ "cltt": 1797241000, "hostname": "", "hw-address": "02:00:00:00:00:01", "ip-address": "192.168.10.102", "state": 2, "subnet-id": 3232238080, "valid-lft": 0 },
		{ "cltt": 1797241000, "hostname": "late", "hw-address": "02:00:00:00:00:02", "ip-address": "192.168.10.20", "state": 0, "subnet-id": 3232238080, "valid-lft": 120 },
		{ "cltt": 1797241200, "hostname": "", "hw-address": "", "ip-address": "192.168.10.103", "state": 1, "subnet-id": 3232238080, "valid-lft": 86400 },
		{ "cltt": 1797241200, "hostname": "printer", "hw-address": "EA:BD:78:85:4F:81", "ip-address": "10.0.0.9", "state": 0, "subnet-id": 7, "valid-lft": 600 }
		] }, "result": 0, "text": "6 IPv4 lease(s) found." }

1797241210
`
	want := capabilities.Rows{
		{"address": "10.0.0.9", "mac": "ea:bd:78:85:4f:81", "hostname": "printer", "pool": "10.0.0.0/24", "state": "active", "remaining": "590"},
		{"address": "192.168.10.20", "mac": "02:00:00:00:00:02", "hostname": "late", "pool": "192.168.10.0/24", "state": "expired", "remaining": "0"},
		{"address": "192.168.10.101", "mac": "7e:4f:82:fc:1b:cc", "hostname": "h2", "pool": "192.168.10.0/24", "state": "active", "remaining": "117"},
		{"address": "192.168.10.103", "mac": "", "hostname": "", "pool": "192.168.10.0/24", "state": "declined", "remaining": "86390"},
	}
	if got, err := vyosDHCPLeaseRows(networks, []byte(raw)); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("leases:\n got  %v, %v\n want %v", got, err, want)
	}
	none := `{ "arguments": { "leases": [ ] }, "result": 3, "text": "0 IPv4 lease(s) found." }` + "\n\n1797241210\n"
	if got, err := vyosDHCPLeaseRows(networks, []byte(none)); err != nil || len(got) != 0 {
		t.Errorf("no leases: got %v, %v", got, err)
	}
	// socat finding nobody on the socket says so and the clock still follows.
	if _, err := vyosDHCPLeaseRows(networks, []byte("socat: No such file or directory\n\n1797241210")); err == nil {
		t.Error("an answer that is no JSON was taken")
	}
}

func TestVyOSDNSServer(t *testing.T) {
	var d VyOSRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		// VyOS refuses a forwarder that names no network to answer.
		{"an address alone", d.DNSSetServer(capabilities.DNSServer{Addresses: []string{"192.168.1.1"}}),
			[][]string{{"delete service dns forwarding"}, {"set service dns forwarding listen-address 192.168.1.1"}, {"set service dns forwarding allow-from 0.0.0.0/0"}, {"set service dns forwarding allow-from ::/0"}}},
		{"its networks and where it asks", d.DNSSetServer(capabilities.DNSServer{Addresses: []string{"192.168.1.1", "fd00::1"}, AllowFrom: []string{"192.168.1.0/24"}, Upstream: []string{"9.9.9.9"}}),
			[][]string{{"delete service dns forwarding"}, {"set service dns forwarding listen-address 192.168.1.1"}, {"set service dns forwarding listen-address fd00::1"}, {"set service dns forwarding allow-from 192.168.1.0/24"}, {"set service dns forwarding name-server 9.9.9.9"}}},
		{"removing", d.DNSRemoveServer(), [][]string{{"delete service dns forwarding"}}},
		{"a name of both families", d.DNSAddHost("nas.lan", []string{"192.168.1.50", "fd00::50"}),
			[][]string{{"delete system static-host-mapping host-name nas.lan"}, {"set system static-host-mapping host-name nas.lan inet 192.168.1.50"}, {"set system static-host-mapping host-name nas.lan inet fd00::50"}}},
		{"a name removed", d.DNSRemoveHost("nas.lan"), [][]string{{"delete system static-host-mapping host-name nas.lan"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
}

// Every interface a masquerade rule leaves by, for the summary to pick the
// way out among them.
func TestVyOSSNATInterfaces(t *testing.T) {
	rule := func(iface, address string, flat bool) map[string]interface{} {
		out := map[string]interface{}{"translation": map[string]interface{}{"address": address}}
		if flat {
			out["outbound-interface"] = iface
		} else {
			out["outbound-interface"] = map[string]interface{}{"name": iface}
		}
		return out
	}
	cfg := map[string]interface{}{"nat": map[string]interface{}{"source": map[string]interface{}{"rule": map[string]interface{}{
		"200": rule("eth0", "masquerade", false),
		"100": rule("eth1", "masquerade", false),
		"150": rule("eth3", "192.0.2.1", false),
		"300": rule("eth2", "masquerade", true),
		"400": rule("eth1", "masquerade", false),
	}}}}
	if got := vyosSNATInterfacesFromConfig(cfg); !reflect.DeepEqual(got, []string{"eth1", "eth0", "eth2"}) {
		t.Errorf("masqueraded interfaces by rule number, each once: %v", got)
	}
	if got := vyosSNATInterfacesFromConfig(map[string]interface{}{}); len(got) != 0 {
		t.Errorf("no NAT: %v", got)
	}
}

// What a delete emptied goes, the outermost of it, and what an action left
// empty on purpose or holds a value stays.
func TestVyOSHollowNodes(t *testing.T) {
	cfg := func(text string) map[string]interface{} {
		var out map[string]interface{}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for name, tc := range map[string]struct {
		cfg  string
		want []string
	}{
		"a route with no next hop left": {`{"protocols": {"static": {"route": {"10.1.0.0/16": {}, "0.0.0.0/0": {"next-hop": {"10.244.1.1": {}}}}}}}`,
			[]string{"delete protocols static route 10.1.0.0/16"}},
		"the last route takes the block with it": {`{"protocols": {"static": {"route": {"10.1.0.0/16": {}}}}, "interfaces": {"ethernet": {"eth1": {}}}}`,
			[]string{"delete protocols static"}},
		"a blackhole is a route": {`{"protocols": {"static": {"route": {"10.9.0.0/16": {"blackhole": {}}}}}}`, nil},
		"a static neighbour's interface, and the table with it": {`{"protocols": {"static": {"arp": {"interface": {"eth1": {}}}, "route": {"10.1.0.0/16": {"next-hop": {"10.0.0.2": {}}}}}}}`,
			[]string{"delete protocols static arp"}},
		"an OSPF with nothing but what the driver wrote": {`{"protocols": {"ospf": {"capability": {"opaque": {}}, "area": {"0": {}}, "interface": {"eth1": {}}}}}`,
			[]string{"delete protocols ospf"}},
		"an OSPF that keeps its router id loses the empty area alone": {`{"protocols": {"ospf": {"capability": {"opaque": {}}, "parameters": {"router-id": "10.255.0.1"}, "area": {"0": {}, "1": {"network": ["10.0.1.0/24"]}}}}}`,
			[]string{"delete protocols ospf area 0"}},
		"a passive interface is a setting": {`{"protocols": {"ospf": {"interface": {"eth1": {"passive": {}}}, "default-information": {"originate": {"always": {}}}}}}`, nil},
		"OSPFv3, its parts and then itself": {`{"protocols": {"ospfv3": {"parameters": {}, "interface": {"eth1": {}}, "redistribute": {}, "default-information": {}, "area": {"2": {}}}}}`,
			[]string{"delete protocols ospfv3"}},
		"what IS-IS redistributed and originated": {`{"protocols": {"isis": {"net": "49.0001.0000.0000.0001.00", "interface": {"eth1": {}}, "redistribute": {"ipv6": {}}, "default-information": {"originate": {"ipv6": {}}}}}}`,
			[]string{"delete protocols isis default-information", "delete protocols isis redistribute"}},
		"an interface in IS-IS or PIM is one with nothing under it": {`{"protocols": {"isis": {"net": "49.0001.0000.0000.0001.00", "interface": {"eth1": {}}}, "pim": {"interface": {"lo": {}}}}}`, nil},
		"a BFD profile is kept empty for its sessions":              {`{"protocols": {"bfd": {"profile": {"kubendt-if-eth1": {}}}}}`, nil},
		"BGP: a family of the process, a neighbour's maps, not the family it is active in": {`{"protocols": {"bgp": {"system-as": "65001", "address-family": {"ipv4-unicast": {}, "ipv6-unicast": {"redistribute": {}}},
			"neighbor": {"10.0.0.2": {"remote-as": "65001", "address-family": {"ipv4-unicast": {"route-map": {}}, "ipv6-unicast": {}}}}}}, "policy": {}}`,
			[]string{"delete policy", "delete protocols bgp address-family", "delete protocols bgp neighbor 10.0.0.2 address-family ipv4-unicast route-map"}},
		"a policy with a map in it stays": {`{"policy": {"route-map": {"kubendt-lab": {"rule": {"10": {"action": "deny"}}}}, "prefix-list": {}}}`,
			[]string{"delete policy prefix-list"}},
		"RIP with nothing, RIPng that redistributes": {`{"protocols": {"rip": {}, "ripng": {"redistribute": {"connected": {}}}}}`, []string{"delete protocols rip"}},
		"the services": {`{"service": {"dns": {}, "router-advert": {"interface": {}}, "ssh": {}}, "system": {"static-host-mapping": {}, "host-name": "n-0"}, "high-availability": {"vrrp": {}}}`,
			[]string{"delete high-availability", "delete service dns", "delete service router-advert", "delete system static-host-mapping"}},
		"the firewall and the NAT": {`{"firewall": {"ipv4": {"forward": {"filter": {}}, "input": {"filter": {"default-action": "drop"}}}}, "nat": {"source": {}, "destination": {"rule": {"10": {"destination": {"port": "80"}}}}}}`,
			[]string{"delete firewall ipv4 forward", "delete nat source"}},
		"a firewall with nothing at all": {`{"firewall": {"ipv4": {"forward": {"filter": {}}}}, "nat": {"source": {}, "destination": {}}}`, []string{"delete firewall", "delete nat"}},
		"a config with nothing of it":    {`{"interfaces": {"ethernet": {"eth1": {"address": ["10.0.0.3/24"]}}, "loopback": {"lo": {}}}, "service": {"ssh": {}}}`, nil},
	} {
		var got []string
		for _, row := range vyosHollow(cfg(tc.cfg)) {
			got = append(got, strings.Join(row, " "))
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}
