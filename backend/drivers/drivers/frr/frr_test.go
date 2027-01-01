package frr

import (
	"kubendt/actions"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

func TestFRRRoutesGoThroughStaticd(t *testing.T) {
	var d FRRRouterDriver
	drop4 := "{ ! ip -o route show default dev eth0 | grep -q . || ip route del default dev eth0; }"
	drop6 := "{ ! ip -6 -o route show default dev eth0 | grep -q . || ip -6 route del default dev eth0; }"
	// Only the lines of the prefix with no distance: a backup and a blackhole stay.
	clear := func(prefix string) string {
		return `vtysh -c 'show running-config' | awk -v p='` + prefix + `' 'index($0, p " ") == 1 && $4 != "blackhole" && $5 !~ /^[0-9]+$/ && ($5 == "bfd" || $6 !~ /^[0-9]+$/)' | ` +
			`while read -r l; do vtysh -c 'configure terminal' -c "no $l"; done`
	}
	clear4, clear6 := clear("ip route 0.0.0.0/0"), clear("ipv6 route ::/0")
	// A gateway's line that holds a bfd it should not goes first, then the line.
	route := func(hop, line string) [][]string {
		return [][]string{{"sh", "-c", "vtysh -c 'show running-config' | awk -v h='" + hop + "' -v w='" + line + `' '(index($0, h " ") == 1 || $0 == h) && / bfd( |$)/ && $0 != w' | ` +
			"while read -r l; do vtysh -c 'configure terminal' -c 'no " + hop + "'; done; vtysh -c 'configure terminal' -c '" + line + "'"}}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"default v4", d.SetDefaultRoute("10.0.0.1"), [][]string{{"sh", "-c",
			drop4 + " && { vtysh -c 'show running-config' | grep -qxF 'ip route 0.0.0.0/0 10.0.0.1' || { " + clear4 + " && vtysh -c 'configure terminal' -c 'ip route 0.0.0.0/0 10.0.0.1'; }; }"}}},
		{"default v6", d.SetDefaultRoute("fd00:1::2"), [][]string{{"sh", "-c",
			drop6 + " && { vtysh -c 'show running-config' | grep -qxF 'ipv6 route ::/0 fd00:1::2' || { " + clear6 + " && vtysh -c 'configure terminal' -c 'ipv6 route ::/0 fd00:1::2'; }; }"}}},
		{"default watched by bfd", d.SetMonitoredDefaultRoute("10.0.0.1", ""), [][]string{{"sh", "-c",
			drop4 + " && { vtysh -c 'show running-config' | grep -qxF 'ip route 0.0.0.0/0 10.0.0.1 bfd' || { " + clear4 + " && vtysh -c 'configure terminal' -c 'ip route 0.0.0.0/0 10.0.0.1 bfd'; }; }"}}},
		{"default v6 watched on a profile", d.SetMonitoredDefaultRoute("fd00:1::2", "fast"), [][]string{{"sh", "-c",
			drop6 + " && { vtysh -c 'show running-config' | grep -qxF 'ipv6 route ::/0 fd00:1::2 bfd profile fast' || { " + clear6 + " && vtysh -c 'configure terminal' -c 'ipv6 route ::/0 fd00:1::2 bfd profile fast'; }; }"}}},
		{"remove default v4", d.RemoveDefaultRoute(), [][]string{{"sh", "-c", drop4 + " && " + clear4}}},
		{"remove default v6", d.RemoveDefaultRoute6(), [][]string{{"sh", "-c", drop6 + " && " + clear6}}},
		{"static with device, next to any other gateway", d.AddStaticRoute("10.1.0.0/16", "10.0.0.254", "eth2", 0), route("ip route 10.1.0.0/16 10.0.0.254 eth2", "ip route 10.1.0.0/16 10.0.0.254 eth2")},
		{"static, distance 1 is the default", d.AddStaticRoute("10.1.0.0/16", "10.0.0.254", "", 1), route("ip route 10.1.0.0/16 10.0.0.254", "ip route 10.1.0.0/16 10.0.0.254")},
		{"static backup", d.AddStaticRoute("10.1.0.0/16", "10.0.1.254", "eth3", 200), route("ip route 10.1.0.0/16 10.0.1.254 eth3", "ip route 10.1.0.0/16 10.0.1.254 eth3 200")},
		{"static v6 with a distance", d.AddStaticRoute("fd00:99::/64", "fd00:1::2", "", 200), route("ipv6 route fd00:99::/64 fd00:1::2", "ipv6 route fd00:99::/64 fd00:1::2 200")},
		{"static watched by bfd", d.AddMonitoredStaticRoute("10.1.0.0/16", "10.0.0.254", "eth2", 0, ""), route("ip route 10.1.0.0/16 10.0.0.254 eth2", "ip route 10.1.0.0/16 10.0.0.254 eth2 bfd")},
		{"static backup watched on a profile", d.AddMonitoredStaticRoute("fd00:99::/64", "fd00:1::2", "", 200, "fast"), route("ipv6 route fd00:99::/64 fd00:1::2", "ipv6 route fd00:99::/64 fd00:1::2 200 bfd profile fast")},
		{"remove static with device, whatever its distance", d.RemoveStaticRoute("10.1.0.0/16", "10.0.0.254", "eth2"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "no ip route 10.1.0.0/16 10.0.0.254 eth2"}}},
		{"blackhole", d.AddBlackholeRoute("10.9.0.0/16", 0), [][]string{{"vtysh", "-c", "configure terminal", "-c", "ip route 10.9.0.0/16 blackhole"}}},
		{"blackhole v6 with a distance", d.AddBlackholeRoute("fd00:9::/48", 250), [][]string{{"vtysh", "-c", "configure terminal", "-c", "ipv6 route fd00:9::/48 blackhole 250"}}},
		{"remove blackhole", d.RemoveBlackholeRoute("10.9.0.0/16"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "no ip route 10.9.0.0/16 blackhole"}}},
		{"remove static v6", d.RemoveStaticRoute("fd00:99::/64", "fd00:1::2", ""), [][]string{{"vtysh", "-c", "configure terminal", "-c", "no ipv6 route fd00:99::/64 fd00:1::2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
}

// A label by hand: the kernel is told to take labels on every link first,
// the route's label is one more word of its line, and an entry is cleared
// before it is set so one label has one next hop.
func TestFRRLabelsByHand(t *testing.T) {
	var d FRRRouterDriver
	on := []string{"sh", "-c", frrMPLSOn}
	route := d.AddLabelledStaticRoute("10.0.0.4/32", "10.0.0.2", "", 0, []int{2003})
	if len(route) != 2 || !reflect.DeepEqual(route[0], on) || !strings.HasSuffix(route[1][2], "-c 'ip route 10.0.0.4/32 10.0.0.2 label 2003'") {
		t.Errorf("a route with a label: %v", route)
	}
	if got := d.AddLabelledStaticRoute("10.0.0.4/32", "10.0.0.2", "eth2", 200, []int{2003}); !strings.HasSuffix(got[1][2], "-c 'ip route 10.0.0.4/32 10.0.0.2 eth2 200 label 2003'") {
		t.Errorf("with a device and a distance: %v", got)
	}
	// More than one, the outermost first, as FRR writes them.
	if got := d.AddLabelledStaticRoute("10.0.2.0/24", "10.0.0.2", "", 0, []int{16005, 16003, 16004}); !strings.HasSuffix(got[1][2], "-c 'ip route 10.0.2.0/24 10.0.0.2 label 16005/16003/16004'") {
		t.Errorf("three labels: %v", got)
	}
	swap := d.MPLSAddLabelSwap(capabilities.LabelSwap{Label: 2003, Gateway: "10.0.0.2", OutLabel: 2004})
	if len(swap) != 2 || !reflect.DeepEqual(swap[0], on) ||
		swap[1][2] != "vtysh -c 'configure terminal' -c 'no mpls lsp 2003' >/dev/null 2>&1; vtysh -c 'configure terminal' -c 'mpls lsp 2003 10.0.0.2 2004'" {
		t.Errorf("an entry: %v", swap)
	}
	if got := d.MPLSAddLabelSwap(capabilities.LabelSwap{Label: 2003, Gateway: "10.0.0.2"}); !strings.HasSuffix(got[1][2], "'mpls lsp 2003 10.0.0.2 implicit-null'") {
		t.Errorf("an entry that takes the label off: %v", got)
	}
	if got := d.MPLSRemoveLabelSwap(2003); len(got) != 1 || !strings.Contains(got[0][2], "grep -q '^mpls lsp 2003 ' || exit 0") || !strings.HasSuffix(got[0][2], "-c 'no mpls lsp 2003'") {
		t.Errorf("an entry removed, or nothing where there is none: %v", got)
	}
	if !strings.Contains(frrMPLSOn, "platform_labels") || !strings.Contains(frrMPLSOn, "conf/*/input") || !strings.Contains(frrMPLSOn, "*/conf/eth0/input) ;;") {
		t.Errorf("what makes the kernel take labels: %s", frrMPLSOn)
	}
	// The kernel's MPLS is asked for wherever a label is, and nowhere else.
	for name, c := range map[string]struct {
		capability string
		a          types.ActionEntry
		asked      bool
	}{
		"an entry":             {"StaticLabelCapable", types.ActionEntry{Type: "mpls_add_label_swap", Label: 2003}, true},
		"a route with a label": {"L3Capable", types.ActionEntry{Type: "add_static_route", Labels: []int{2003}}, true},
		"a route without":      {"L3Capable", types.ActionEntry{Type: "add_static_route"}, false},
		"an address on a link": {"L3Capable", types.ActionEntry{Type: "set_ip"}, false},
	} {
		// The command says why itself: the modules, or a node made before them.
		cmd, failure, ok := d.CapabilityPrecondition(c.capability, c.a)
		if ok != c.asked || (ok && (failure != "" || !strings.Contains(cmd[2], "/proc/sys/net/mpls") || !strings.Contains(cmd[2], "modprobe -a mpls_router mpls_iptunnel") ||
			!strings.Contains(cmd[2], "show mpls status") || !strings.Contains(cmd[2], "restart this node"))) {
			t.Errorf("%s: %v %q %v", name, cmd, failure, ok)
		}
	}
}

func TestFRRLDP(t *testing.T) {
	var d FRRRouterDriver
	on := []string{"sh", "-c", frrMPLSOn}
	cases := []struct {
		name      string
		got, want [][]string
	}{
		{"the id, which the sessions run from too, and labels for host routes alone", d.LDPSetRouter("10.0.255.1"), [][]string{on,
			{"vtysh", "-c", "configure terminal", "-c", "mpls ldp", "-c", "router-id 10.0.255.1", "-c", "address-family ipv4", "-c", "discovery transport-address 10.0.255.1", "-c", "label local allocate host-routes"}}},
		{"an interface, with the kernel taking labels on it", d.LDPAddInterface("eth2"), [][]string{on,
			{"vtysh", "-c", "configure terminal", "-c", "mpls ldp", "-c", "address-family ipv4", "-c", "interface eth2"}}},
		{"all of it", d.LDPRemoveRouter(), [][]string{{"vtysh", "-c", "configure terminal", "-c", "no mpls ldp"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
	// Entering the block makes an LDP with nothing in it, so an interface
	// leaves only where LDP has it.
	if got := d.LDPRemoveInterface("eth2"); len(got) != 1 || !strings.Contains(got[0][2], "|| exit 0; ") ||
		!strings.HasSuffix(got[0][2], "vtysh -c 'configure terminal' -c 'mpls ldp' -c 'address-family ipv4' -c 'no interface eth2'") {
		t.Errorf("an interface out: %v", got)
	}
	// Its daemon and the kernel's MPLS, each with its own reason.
	for _, typ := range []string{"ldp_set_router", "ldp_add_interface", "ldp_remove_interface", "ldp_remove_router"} {
		cmd, failure, ok := d.CapabilityPrecondition("LDPCapable", types.ActionEntry{Type: typ})
		if !ok || failure != "" || len(cmd) != 3 || !strings.HasPrefix(cmd[2], "test -S /var/run/frr/ldpd.vty || { echo \"ldpd is not running: ") ||
			!strings.Contains(cmd[2], "a node deployed before KubeNDT had LDP has to be deployed again") || !strings.HasSuffix(cmd[2], frrMPLSCheck) {
			t.Errorf("%s: %v %q %v", typ, cmd, failure, ok)
		}
	}
}

func TestFRRSegmentRouting(t *testing.T) {
	var d FRRRouterDriver
	isis := []string{"vtysh", "-c", "configure terminal", "-c", "router isis kubendt"}
	cases := []struct {
		name      string
		got, want [][]string
	}{
		{"the switch, with the kernel's MPLS ahead of it", d.ISISSetSegmentRouting(16000, 23999), [][]string{{"sh", "-c", frrMPLSOn},
			append(slices.Clone(isis), "-c", "segment-routing global-block 16000 23999", "-c", "segment-routing on")}},
		{"an index, by its prefix", d.ISISSetNodeIndex("10.0.255.1/32", 1), [][]string{append(slices.Clone(isis), "-c", "segment-routing prefix 10.0.255.1/32 index 1")}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
	// Entering the process makes one on a router that runs none, so a
	// removal looks for its line first. The switch takes the indexes along.
	got := d.ISISRemoveNodeIndex("10.0.255.1/32")
	if len(got) != 1 || !strings.Contains(got[0][2], "-v s=' segment-routing prefix 10.0.255.1/32 '") || !strings.Contains(got[0][2], "|| exit 0; ") ||
		!strings.HasSuffix(got[0][2], "-c 'router isis kubendt' -c 'no segment-routing prefix 10.0.255.1/32'") {
		t.Errorf("an index out: %v", got)
	}
	got = d.ISISRemoveSegmentRouting()
	if len(got) != 1 || !strings.Contains(got[0][2], "-v s=' segment-routing '") || !strings.Contains(got[0][2], "|| exit 0; ") ||
		!strings.Contains(got[0][2], `-c "no segment-routing prefix $p"`) || !strings.HasSuffix(got[0][2], "-c 'no segment-routing on' -c 'no segment-routing global-block'") {
		t.Errorf("the switch out: %v", got)
	}
	// IS-IS's daemon and the kernel's MPLS, each with its own reason.
	for _, typ := range []string{"isis_set_segment_routing", "isis_remove_segment_routing", "isis_set_node_index", "isis_remove_node_index"} {
		cmd, failure, ok := d.CapabilityPrecondition("SegmentRoutingCapable", types.ActionEntry{Type: typ})
		if !ok || failure != "" || len(cmd) != 3 || !strings.HasPrefix(cmd[2], "test -S /var/run/frr/isisd.vty || { echo \"isisd is not running: ") || !strings.HasSuffix(cmd[2], frrMPLSCheck) {
			t.Errorf("%s: %v %q %v", typ, cmd, failure, ok)
		}
	}
	// A link that comes to a running node takes labels when MPLS is on there,
	// and is left alone on a node with none.
	got = d.AttachInterface("eth3")
	if len(got) != 1 || !strings.Contains(got[0][2], "-ge 1048575 ] || exit 0; ") || !strings.HasSuffix(got[0][2], "echo 1 > /proc/sys/net/mpls/conf/eth3/input") {
		t.Errorf("a link that comes: %v", got)
	}
	// IS-IS itself asks for its daemon alone.
	if cmd, _, _ := d.CapabilityPrecondition("ISISCapable", types.ActionEntry{Type: "isis_set_router"}); !reflect.DeepEqual(cmd, []string{"test", "-S", "/var/run/frr/isisd.vty"}) {
		t.Errorf("IS-IS: %v", cmd)
	}
}

func TestFRRCapabilityPrecondition(t *testing.T) {
	var d FRRRouterDriver
	cmd, failure, ok := d.CapabilityPrecondition("OSPFCapable", types.ActionEntry{})
	if !ok || !reflect.DeepEqual(cmd, []string{"test", "-S", "/var/run/frr/ospfd.vty"}) || failure == "" {
		t.Errorf("OSPF precondition: %v %q %v", cmd, failure, ok)
	}
	if _, _, ok := d.CapabilityPrecondition("L3Capable", types.ActionEntry{}); ok {
		t.Errorf("L3 needs no daemon")
	}
	if cmd, _, ok := d.CapabilityPrecondition("BGPCapable", types.ActionEntry{}); !ok || cmd[2] != "/var/run/frr/bgpd.vty" {
		t.Errorf("BGP precondition: %v", cmd)
	}
	if cmd, _, ok := d.CapabilityPrecondition("ISISCapable", types.ActionEntry{}); !ok || cmd[2] != "/var/run/frr/isisd.vty" {
		t.Errorf("IS-IS precondition: %v", cmd)
	}
	for _, c := range []struct {
		a    types.ActionEntry
		want string
	}{
		{types.ActionEntry{CIDR: "10.0.0.0/24"}, "/var/run/frr/ripd.vty"},
		{types.ActionEntry{CIDR: "fd00::/64"}, "/var/run/frr/ripngd.vty"},
		{types.ActionEntry{Iface: "eth1", Family: "6"}, "/var/run/frr/ripngd.vty"},
		{types.ActionEntry{Iface: "eth1"}, "/var/run/frr/ripd.vty"},
	} {
		cmd, _, ok := d.CapabilityPrecondition("RIPCapable", c.a)
		if !ok || cmd[2] != c.want {
			t.Errorf("RIP precondition for %+v: %v", c.a, cmd)
		}
	}
}

func TestFRRRIPFamilies(t *testing.T) {
	var d FRRRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"interface v4, a network statement by its name", d.RIPAddInterface("eth1", false), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router rip", "-c", "network eth1"}}},
		{"interface v6", d.RIPAddInterface("eth1", true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "network eth1"}}},
		{"no interface", d.RIPRemoveInterface("eth1", true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "no network eth1"}}},
		{"network v4", d.RIPAddNetwork("10.0.0.0/24", false), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router rip", "-c", "network 10.0.0.0/24"}}},
		{"network v6", d.RIPAddNetwork("fd00::/64", true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "network fd00::/64"}}},
		{"redistribute ospf v6", d.RIPRedistribute(capabilities.Redistribution{Source: "ospf"}, true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "redistribute ospf6"}}},
		{"timers", d.RIPSetTimers(10, 60, 40, false), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router rip", "-c", "timers basic 10 60 40"}}},
		{"no timers v6", d.RIPRemoveTimers(true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "no timers basic"}}},
		{"default", d.RIPOriginateDefault(false), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router rip", "-c", "default-information originate"}}},
		{"no default v6", d.RIPRemoveOriginateDefault(true), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ripng", "-c", "no default-information originate"}}},
		{"ospf redistribute rip", d.OSPFRedistribute(capabilities.Redistribution{Source: "rip"}), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "redistribute rip"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// The router's own routes go through the map that leaves the pod's
// interface out, on every daemon but isisd, which cannot match by it.
func TestFRRRedistributionLeavesThePodOut(t *testing.T) {
	var d FRRRouterDriver
	labMap := []string{"vtysh", "-c", "configure terminal", "-c", "route-map kubendt-lab deny 10", "-c", "match interface eth0", "-c", "exit", "-c", "route-map kubendt-lab permit 20"}
	in := func(lines ...string) []string {
		row := []string{"vtysh", "-c", "configure terminal"}
		for _, l := range lines {
			row = append(row, "-c", l)
		}
		return row
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"connected into OSPF", d.OSPFRedistribute(capabilities.Redistribution{Source: "connected"}), [][]string{labMap, in("router ospf", "redistribute connected route-map kubendt-lab")}},
		{"static into OSPFv3, the map after the metric", d.OSPF6Redistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(50), MetricType: 1}),
			[][]string{labMap, in("router ospf6", "redistribute static metric 50 metric-type 1 route-map kubendt-lab")}},
		{"kernel into RIP", d.RIPRedistribute(capabilities.Redistribution{Source: "kernel", Metric: ptr.To(5)}, false), [][]string{labMap, in("router rip", "redistribute kernel metric 5 route-map kubendt-lab")}},
		{"connected into RIPng", d.RIPRedistribute(capabilities.Redistribution{Source: "connected"}, true), [][]string{labMap, in("router ripng", "redistribute connected route-map kubendt-lab")}},
		{"static into BGP with a metric", d.BGPRedistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(7)}, false),
			[][]string{labMap, in("router bgp", "address-family ipv4 unicast", "redistribute static metric 7 route-map kubendt-lab")}},
		{"another protocol's routes without it", d.OSPFRedistribute(capabilities.Redistribution{Source: "bgp"}), [][]string{in("router ospf", "redistribute bgp")}},
		{"IS-IS without it", d.ISISRedistribute(capabilities.Redistribution{Source: "kernel"}, "level-2", true), [][]string{in("router isis kubendt", "redistribute ipv6 kernel level-2")}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
	rows := d.BGPRedistribute(capabilities.Redistribution{Source: "connected"}, true)
	if len(rows) != 2 || !reflect.DeepEqual(rows[0], labMap) || !strings.HasSuffix(rows[1][2], "-c 'address-family ipv6 unicast' -c 'redistribute connected route-map kubendt-lab'") {
		t.Errorf("connected into BGP with no metric: %v", rows)
	}
}

func TestFRROSPF6(t *testing.T) {
	var d FRRRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router id", d.OSPF6SetRouterID("10.0.0.1"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "ospf6 router-id 10.0.0.1"}}},
		{"interface area, the process made first", d.OSPF6AddInterface("eth2", "0"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "interface eth2", "-c", "no ipv6 ospf6 area", "-c", "ipv6 ospf6 area 0"}}},
		{"cost", d.OSPF6SetCost("eth2", 50), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ipv6 ospf6 cost 50"}}},
		{"no priority", d.OSPF6RemovePriority("eth2"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "no ipv6 ospf6 priority"}}},
		{"timers", d.OSPF6SetTimers("eth2", 5, 20), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ipv6 ospf6 hello-interval 5", "-c", "ipv6 ospf6 dead-interval 20"}}},
		{"network type", d.OSPF6SetNetworkType("eth2", "point-to-point"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ipv6 ospf6 network point-to-point"}}},
		{"mtu ignore", d.OSPF6MTUIgnore("eth2"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ipv6 ospf6 mtu-ignore"}}},
		{"totally stub", d.OSPF6SetAreaType("1", "totally-stub"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "area 1 stub no-summary"}}},
		{"nssa", d.OSPF6SetAreaType("1", "nssa"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "area 1 nssa"}}},
		{"no totally nssa", d.OSPF6RemoveAreaType("1", "totally-nssa"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "no area 1 nssa"}}},
		{"range", d.OSPF6AddAreaRange("1", "fd00:1::/32"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "area 1 range fd00:1::/32"}}},
		{"no range", d.OSPF6RemoveAreaRange("1", "fd00:1::/32"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "no area 1 range fd00:1::/32"}}},
		{"passive", d.OSPF6PassiveInterface("eth1"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth1", "-c", "ipv6 ospf6 passive"}}},
		{"redistribute", d.OSPF6Redistribute(capabilities.Redistribution{Source: "ripng"}), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "redistribute ripng"}}},
		{"redistribute with a metric and its type", d.OSPF6Redistribute(capabilities.Redistribution{Source: "ripng", Metric: ptr.To(50), MetricType: 1}), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "redistribute ripng metric 50 metric-type 1"}}},
		{"no originate", d.OSPF6RemoveOriginateDefault(), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "no default-information originate"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
	cmd, _, ok := d.CapabilityPrecondition("OSPF6Capable", types.ActionEntry{})
	if !ok || cmd[2] != "/var/run/frr/ospf6d.vty" {
		t.Errorf("OSPFv3 precondition: %v %v", cmd, ok)
	}
}

func TestFRROSPFInterface(t *testing.T) {
	var d FRRRouterDriver
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"an interface joins, the process taking opaque LSAs", d.OSPFAddInterface("eth1", "0"), [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'interface eth1' -c 'no ip ospf area' >/dev/null 2>&1; " +
			"vtysh -c 'configure terminal' -c 'router ospf' -c 'capability opaque' -c 'interface eth1' -c 'ip ospf area 0'"}}},
		{"and so with a network statement", d.OSPFAddNetwork("10.0.0.0/24", "0"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "capability opaque", "-c", "network 10.0.0.0/24 area 0"}}},
		{"cost", d.OSPFSetCost("eth2", 100), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ip ospf cost 100"}}},
		{"priority", d.OSPFSetPriority("eth1", 255), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth1", "-c", "ip ospf priority 255"}}},
		{"timers", d.OSPFSetTimers("eth2", 5, 20), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ip ospf hello-interval 5", "-c", "ip ospf dead-interval 20"}}},
		{"no timers", d.OSPFRemoveTimers("eth2"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "no ip ospf hello-interval", "-c", "no ip ospf dead-interval"}}},
		{"network type", d.OSPFSetNetworkType("eth2", "point-to-point"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "ip ospf network point-to-point"}}},
		{"no network type", d.OSPFRemoveNetworkType("eth2"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth2", "-c", "no ip ospf network"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestFRROSPFAreasAndAuth(t *testing.T) {
	var d FRRRouterDriver
	ospf := func(line string) [][]string {
		return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", line}}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"stub", d.OSPFSetAreaType("3", "stub"), ospf("area 3 stub")},
		{"totally stub", d.OSPFSetAreaType("2", "totally-stub"), [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'router ospf' -c 'no area 2 stub' >/dev/null 2>&1; vtysh -c 'configure terminal' -c 'router ospf' -c 'area 2 stub no-summary'"}}},
		{"totally nssa", d.OSPFSetAreaType("4", "totally-nssa"), [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'router ospf' -c 'no area 4 nssa' >/dev/null 2>&1; vtysh -c 'configure terminal' -c 'router ospf' -c 'area 4 nssa no-summary'"}}},
		{"no totally stub", d.OSPFRemoveAreaType("2", "totally-stub"), ospf("no area 2 stub")},
		{"no nssa", d.OSPFRemoveAreaType("4", "nssa"), ospf("no area 4 nssa")},
		{"range", d.OSPFAddAreaRange("2", "172.22.16.64/26"), ospf("area 2 range 172.22.16.127/26")},
		{"no range", d.OSPFRemoveAreaRange("2", "172.22.16.64/26"), ospf("no area 2 range 172.22.16.127/26")},
		{"plain auth", d.OSPFSetAuthentication("eth1", "plain", "pass", 1), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth1", "-c", "ip ospf authentication", "-c", "ip ospf authentication-key pass"}}},
		{"md5 auth", d.OSPFSetAuthentication("eth1", "md5", "s3cret", 2), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth1", "-c", "ip ospf authentication message-digest", "-c", "ip ospf message-digest-key 2 md5 s3cret"}}},
		{"no md5 auth", d.OSPFRemoveAuthentication("eth1", "md5", 2), [][]string{{"vtysh", "-c", "configure terminal", "-c", "interface eth1", "-c", "no ip ospf authentication", "-c", "no ip ospf message-digest-key 2"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestFRRRangePrefix(t *testing.T) {
	cases := map[string]string{"172.22.16.64/26": "172.22.16.127/26", "10.0.16.0/26": "10.0.16.63/26", "172.22.16.0/22": "172.22.19.255/22", "10.0.0.0/8": "10.255.255.255/8", "nonsense": "nonsense"}
	for in, want := range cases {
		if got := frrRangePrefix(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestFRRStartupCommands(t *testing.T) {
	cmd := FRRRouterDriver{}.StartupCommands()
	if len(cmd) != 3 || cmd[0] != "sh" || cmd[1] != "-c" {
		t.Fatalf("startup command: %v", cmd)
	}
	for _, want := range []string{"s/^ospfd=no/ospfd=yes/", "s/^ospf6d=no/ospf6d=yes/", "s/^ripd=no/ripd=yes/", "s/^ripngd=no/ripngd=yes/", "s/^bgpd=no/bgpd=yes/", "s/^isisd=no/isisd=yes/", "s/^bfdd=no/bfdd=yes/", "s/^vrrpd=no/vrrpd=yes/", "touch /etc/frr/frr.conf /etc/frr/vtysh.conf", "exec /sbin/tini -- /usr/lib/frr/docker-start"} {
		if !strings.Contains(cmd[2], want) {
			t.Errorf("startup command lacks %q: %s", want, cmd[2])
		}
	}
	if strings.Contains(cmd[2], "apk") {
		t.Errorf("the default must not install packages: %s", cmd[2])
	}
}

func TestOSPFInterfaceRanges(t *testing.T) {
	prio := func(n int) *int { return &n }
	cases := []struct {
		name string
		a    types.ActionEntry
		want string // substring of the error, empty when it runs
	}{
		{"cost zero", types.ActionEntry{Type: "ospf_set_cost", Iface: "eth1", Cost: 0}, "missing required field"},
		{"cost too big", types.ActionEntry{Type: "ospf_set_cost", Iface: "eth1", Cost: 70000}, "between 1 and 65535"},
		{"cost fine", types.ActionEntry{Type: "ospf_set_cost", Iface: "eth1", Cost: 100}, ""},
		{"priority zero", types.ActionEntry{Type: "ospf_set_priority", Iface: "eth1", Priority: prio(0)}, ""},
		{"priority too big", types.ActionEntry{Type: "ospf_set_priority", Iface: "eth1", Priority: prio(256)}, "between 0 and 255"},
		{"dead not longer", types.ActionEntry{Type: "ospf_set_timers", Iface: "eth1", HelloInterval: 10, DeadInterval: 10}, "longer than hello_interval"},
		{"timers fine", types.ActionEntry{Type: "ospf_set_timers", Iface: "eth1", HelloInterval: 5, DeadInterval: 20}, ""},
		{"network type unknown", types.ActionEntry{Type: "ospf_set_network_type", Iface: "eth1", NetworkType: "serial"}, "network_type must be one of"},
		{"network type fine", types.ActionEntry{Type: "ospf_set_network_type", Iface: "eth1", NetworkType: "point-to-point"}, ""},
		{"area type unknown", types.ActionEntry{Type: "ospf_set_area_type", OSPFArea: "2", AreaType: "totally"}, "area_type must be one of"},
		{"area type fine", types.ActionEntry{Type: "ospf_set_area_type", OSPFArea: "2", AreaType: "totally-stub"}, ""},
		{"auth type unknown", types.ActionEntry{Type: "ospf_set_authentication", Iface: "eth1", AuthType: "sha", AuthKey: "k"}, "auth_type must be one of"},
		{"plain key too long", types.ActionEntry{Type: "ospf_set_authentication", Iface: "eth1", AuthType: "plain", AuthKey: "123456789"}, "at most 8 characters"},
		{"md5 key fine", types.ActionEntry{Type: "ospf_set_authentication", Iface: "eth1", AuthType: "md5", AuthKey: "1234567890123456"}, ""},
		{"key id too big", types.ActionEntry{Type: "ospf_set_authentication", Iface: "eth1", AuthType: "md5", AuthKey: "k", AuthKeyID: 300}, "between 1 and 255"},
		{"remove auth defaults the key id", types.ActionEntry{Type: "ospf_remove_authentication", Iface: "eth1", AuthType: "md5"}, ""},
	}
	for _, c := range cases {
		d, ok := actions.Lookup(c.a.Type)
		if !ok {
			t.Fatalf("%s: action %s not registered", c.name, c.a.Type)
		}
		err := d.Validate(c.a)
		if err == nil {
			_, err = d.Run(FRRRouterDriver{}, c.a)
		}
		if c.want == "" && err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: want error containing %q, got %v", c.name, c.want, err)
		}
	}
}

func TestFRRBGP(t *testing.T) {
	var d FRRRouterDriver
	conf := []string{"vtysh", "-c", "configure terminal"}
	bgp := func(lines ...string) [][]string {
		argv := append(append([]string{}, conf...), "-c", "router bgp")
		for _, l := range lines {
			argv = append(argv, "-c", l)
		}
		return [][]string{argv}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router with id", d.BGPSetRouter(65001, "10.255.0.1"), [][]string{append(append([]string{}, conf...), "-c", "router bgp 65001", "-c", "no bgp ebgp-requires-policy", "-c", "bgp router-id 10.255.0.1")}},
		{"router without id", d.BGPSetRouter(65001, ""), [][]string{append(append([]string{}, conf...), "-c", "router bgp 65001", "-c", "no bgp ebgp-requires-policy", "-c", "no bgp router-id")}},
		{"no router, and the policies its neighbours left", d.BGPRemoveRouter(), [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'no router bgp' && vtysh -c 'show running-config' | " +
			`awk '$1 == "route-map" && $2 ~ /^kubendt-.*-(in|out)$/ {print "route-map " $2} ($1 == "ip" || $1 == "ipv6") && $2 == "prefix-list" && $3 ~ /^kubendt-.*-(in|out)$/ {print $1 " prefix-list " $3}' | sort -u | ` +
			`while read -r l; do vtysh -c 'configure terminal' -c "no $l"; done`}}},
		{"neighbor v4 plain", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65002}), append(
			bgp("neighbor 10.0.0.2 remote-as 65002", "address-family ipv4 unicast", "neighbor 10.0.0.2 activate", "no neighbor 10.0.0.2 next-hop-self", "no neighbor 10.0.0.2 default-originate",
				"no neighbor 10.0.0.2 update-source", "no neighbor 10.0.0.2 ebgp-multihop", "no neighbor 10.0.0.2 password", "no neighbor 10.0.0.2 bfd"),
			[]string{"sh", "-c", "vtysh -c 'configure terminal' -c 'router bgp' -c 'address-family ipv4 unicast' -c 'no neighbor 10.0.0.2 route-reflector-client' >/dev/null 2>&1 || true"})},
		{"neighbor v6 with options", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "fd00::2", RemoteAS: 65001, UpdateSource: "eth1", Multihop: 2, Password: "s3cret", NextHopSelf: true, RouteReflectorClient: true, DefaultOriginate: true, V6: true}),
			bgp("neighbor fd00::2 remote-as 65001", "address-family ipv6 unicast", "neighbor fd00::2 activate", "neighbor fd00::2 route-reflector-client", "neighbor fd00::2 next-hop-self", "neighbor fd00::2 default-originate",
				"neighbor fd00::2 update-source eth1", "neighbor fd00::2 ebgp-multihop 2", "neighbor fd00::2 password s3cret", "no neighbor fd00::2 bfd")},
		{"neighbor watched by bfd, a profile it held cleared", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65002, BFD: true}), append(
			bgp("neighbor 10.0.0.2 remote-as 65002", "address-family ipv4 unicast", "neighbor 10.0.0.2 activate", "no neighbor 10.0.0.2 next-hop-self", "no neighbor 10.0.0.2 default-originate",
				"no neighbor 10.0.0.2 update-source", "no neighbor 10.0.0.2 ebgp-multihop", "no neighbor 10.0.0.2 password", "neighbor 10.0.0.2 bfd", "neighbor 10.0.0.2 bfd profile kubendt.none", "no neighbor 10.0.0.2 bfd profile"),
			[]string{"sh", "-c", "vtysh -c 'configure terminal' -c 'router bgp' -c 'address-family ipv4 unicast' -c 'no neighbor 10.0.0.2 route-reflector-client' >/dev/null 2>&1 || true"})},
		{"neighbor watched on a profile", d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "fd00::2", RemoteAS: 65001, RouteReflectorClient: true, BFD: true, BFDProfile: "fast", V6: true}),
			bgp("neighbor fd00::2 remote-as 65001", "address-family ipv6 unicast", "neighbor fd00::2 activate", "neighbor fd00::2 route-reflector-client", "no neighbor fd00::2 next-hop-self", "no neighbor fd00::2 default-originate",
				"no neighbor fd00::2 update-source", "no neighbor fd00::2 ebgp-multihop", "no neighbor fd00::2 password", "neighbor fd00::2 bfd", "neighbor fd00::2 bfd profile fast")},
		{"no neighbor", d.BGPRemoveNeighbor("10.0.0.2"), bgp("no neighbor 10.0.0.2", "no route-map kubendt-10-0-0-2-in", "no route-map kubendt-10-0-0-2-out", "no ip prefix-list kubendt-10-0-0-2-in", "no ip prefix-list kubendt-10-0-0-2-out")},
		{"timers", d.BGPSetTimers(3, 9), bgp("timers bgp 3 9")},
		{"no timers", d.BGPRemoveTimers(), bgp("no timers bgp")},
		{"import policy, preference alone", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.2", LocalPreference: ptr.To(200)}), [][]string{append(append([]string{}, conf...),
			"-c", "router bgp", "-c", "address-family ipv4 unicast", "-c", "neighbor 10.0.0.2 activate",
			"-c", "route-map kubendt-10-0-0-2-in permit 10", "-c", "no match ip address prefix-list", "-c", "no set as-path prepend", "-c", "set local-preference 200", "-c", "no set metric", "-c", "no set sr-te color",
			"-c", "router bgp", "-c", "address-family ipv4 unicast", "-c", "neighbor 10.0.0.2 route-map kubendt-10-0-0-2-in in", "-c", "no ip prefix-list kubendt-10-0-0-2-in")}},
		{"export policy v6, prepend and a med of 0", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "fd00::2", Export: true, MED: ptr.To(0), Prepend: []int{65001, 65001}, V6: true}), [][]string{append(append([]string{}, conf...),
			"-c", "router bgp", "-c", "address-family ipv6 unicast", "-c", "neighbor fd00::2 activate",
			"-c", "route-map kubendt-fd00--2-out permit 10", "-c", "no match ipv6 address prefix-list", "-c", "no set as-path prepend", "-c", "no set local-preference", "-c", "set as-path prepend 65001 65001", "-c", "set metric 0",
			"-c", "router bgp", "-c", "address-family ipv6 unicast", "-c", "neighbor fd00::2 route-map kubendt-fd00--2-out out", "-c", "no ipv6 prefix-list kubendt-fd00--2-out")}},
		{"no export policy", d.BGPRemovePolicy("10.0.0.2", true, false), bgp("address-family ipv4 unicast", "no neighbor 10.0.0.2 route-map kubendt-10-0-0-2-out out", "no route-map kubendt-10-0-0-2-out", "no ip prefix-list kubendt-10-0-0-2-out")},
		{"network v4", d.BGPAddNetwork("10.1.0.0/24", false), bgp("address-family ipv4 unicast", "network 10.1.0.0/24")},
		{"no network v6", d.BGPRemoveNetwork("fd00:1::/64", true), bgp("address-family ipv6 unicast", "no network fd00:1::/64")},
		{"redistribute ospf v6 with a metric", d.BGPRedistribute(capabilities.Redistribution{Source: "ospf", Metric: ptr.To(0)}, true), bgp("address-family ipv6 unicast", "redistribute ospf6 metric 0")},
		{"redistribute rip v6, a metric there taken out first", d.BGPRedistribute(capabilities.Redistribution{Source: "rip"}, true), [][]string{{"sh", "-c",
			"if vtysh -c 'show running-config' | awk -v f=' address-family ipv6 unicast' -v l='  redistribute ripng metric ' " +
				"'/^ address-family /{in_f = ($0 == f)} in_f && index($0, l) == 1 {m = 1} END{exit !m}'; then " +
				"vtysh -c 'configure terminal' -c 'router bgp' -c 'address-family ipv6 unicast' -c 'no redistribute ripng'; fi; " +
				"vtysh -c 'configure terminal' -c 'router bgp' -c 'address-family ipv6 unicast' -c 'redistribute ripng'"}}},
		{"aggregate", d.BGPAddAggregate("10.1.0.0/16", false, false), bgp("address-family ipv4 unicast", "aggregate-address 10.1.0.0/16")},
		{"aggregate alone v6", d.BGPAddAggregate("fd00:1::/32", true, true), bgp("address-family ipv6 unicast", "aggregate-address fd00:1::/32 summary-only")},
		{"no aggregate, absent or not", d.BGPRemoveAggregate("10.1.0.0/16", false), [][]string{{"sh", "-c",
			"vtysh -c 'configure terminal' -c 'router bgp' -c 'address-family ipv4 unicast' -c 'no aggregate-address 10.1.0.0/16' >/dev/null 2>&1 || true"}}},
		{"import filter: what is denied, the rest let through", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.2", Deny: []string{"10.9.0.0/16", "0.0.0.0/0"}}), [][]string{append(append([]string{}, conf...),
			"-c", "router bgp", "-c", "address-family ipv4 unicast", "-c", "neighbor 10.0.0.2 activate",
			"-c", "no ip prefix-list kubendt-10-0-0-2-in", "-c", "ip prefix-list kubendt-10-0-0-2-in seq 5 deny 10.9.0.0/16 le 32", "-c", "ip prefix-list kubendt-10-0-0-2-in seq 10 deny 0.0.0.0/0",
			"-c", "ip prefix-list kubendt-10-0-0-2-in seq 15 permit 0.0.0.0/0 le 32",
			"-c", "route-map kubendt-10-0-0-2-in permit 10", "-c", "match ip address prefix-list kubendt-10-0-0-2-in", "-c", "no set as-path prepend", "-c", "no set local-preference", "-c", "no set metric", "-c", "no set sr-te color",
			"-c", "router bgp", "-c", "address-family ipv4 unicast", "-c", "neighbor 10.0.0.2 route-map kubendt-10-0-0-2-in in")}},
		{"export filter v6: only what is permitted, less what is denied", d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "fd00::2", Export: true, Permit: []string{"fd00:1::/32"}, Deny: []string{"fd00:1:9::/48"}, MED: ptr.To(5), V6: true}), [][]string{append(append([]string{}, conf...),
			"-c", "router bgp", "-c", "address-family ipv6 unicast", "-c", "neighbor fd00::2 activate",
			"-c", "no ipv6 prefix-list kubendt-fd00--2-out", "-c", "ipv6 prefix-list kubendt-fd00--2-out seq 5 deny fd00:1:9::/48 le 128", "-c", "ipv6 prefix-list kubendt-fd00--2-out seq 10 permit fd00:1::/32 le 128",
			"-c", "route-map kubendt-fd00--2-out permit 10", "-c", "match ipv6 address prefix-list kubendt-fd00--2-out", "-c", "no set as-path prepend", "-c", "no set local-preference", "-c", "set metric 5",
			"-c", "router bgp", "-c", "address-family ipv6 unicast", "-c", "neighbor fd00::2 route-map kubendt-fd00--2-out out")}},
		{"no redistribute v4", d.BGPRemoveRedistribute("connected", false), bgp("address-family ipv4 unicast", "no redistribute connected")},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

func TestFRRISIS(t *testing.T) {
	var d FRRRouterDriver
	conf := []string{"vtysh", "-c", "configure terminal"}
	isis := func(lines ...string) [][]string {
		argv := append(append([]string{}, conf...), "-c", "router isis kubendt")
		for _, l := range lines {
			argv = append(argv, "-c", l)
		}
		return [][]string{argv}
	}
	iface := func(name string, lines ...string) [][]string {
		argv := append(append([]string{}, conf...), "-c", "interface "+name)
		for _, l := range lines {
			argv = append(argv, "-c", l)
		}
		return [][]string{argv}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"router level-2", d.ISISSetRouter("49.0001.0000.0000.0001.00", "level-2"), isis("net 49.0001.0000.0000.0001.00", "lsp-mtu 1277", "is-type level-2-only")},
		{"router default level", d.ISISSetRouter("49.0001.0000.0000.0001.00", ""), isis("net 49.0001.0000.0000.0001.00", "lsp-mtu 1277", "no is-type")},
		// The second row tells the link when the router tells its links, see TestFRRPathsFromAPCE.
		{"interface both families", d.ISISAddInterface("eth1", "", true, true)[:1], iface("eth1", "ip router isis kubendt", "ipv6 router isis kubendt", "no isis circuit-type")},
		{"interface v6 only level-1", d.ISISAddInterface("eth1", "level-1", false, true)[:1], iface("eth1", "ipv6 router isis kubendt", "no ip router isis kubendt", "isis circuit-type level-1")},
		{"passive", d.ISISPassiveInterface("eth1"), iface("eth1", "isis passive")},
		{"metric", d.ISISSetMetric("eth1", 50), iface("eth1", "isis metric 50")},
		{"no metric", d.ISISRemoveMetric("eth1"), iface("eth1", "no isis metric")},
		{"point-to-point", d.ISISSetNetworkType("eth1", "point-to-point"), iface("eth1", "isis network point-to-point")},
		{"broadcast is the default", d.ISISSetNetworkType("eth1", "broadcast"), iface("eth1", "no isis network point-to-point")},
		{"redistribute v4", d.ISISRedistribute(capabilities.Redistribution{Source: "connected"}, "level-2", false), isis("redistribute ipv4 connected level-2")},
		{"redistribute v4 with a metric", d.ISISRedistribute(capabilities.Redistribution{Source: "static", Metric: ptr.To(30)}, "level-1", false), isis("redistribute ipv4 static level-1 metric 30")},
		{"redistribute ospf v6 level-1", d.ISISRedistribute(capabilities.Redistribution{Source: "ospf"}, "level-1", true), isis("redistribute ipv6 ospf6 level-1")},
		{"no redistribute rip v6", d.ISISRemoveRedistribute("rip", "level-2", true), isis("no redistribute ipv6 ripng level-2")},
		{"default v6", d.ISISOriginateDefault("level-2", true), isis("default-information originate ipv6 level-2 always")},
		{"no default v4 level-1", d.ISISRemoveOriginateDefault("level-1", false), isis("no default-information originate ipv4 level-1")},
		{"overload", d.ISISSetOverloadBit(), isis("set-overload-bit")},
		{"no overload", d.ISISRemoveOverloadBit(), isis("no set-overload-bit")},
		{"timers", d.ISISSetTimers("eth1", 1, 3), iface("eth1", "isis hello-interval 1", "isis hello-multiplier 3")},
		{"no timers", d.ISISRemoveTimers("eth1"), iface("eth1", "no isis hello-interval", "no isis hello-multiplier")},
		{"interface md5", d.ISISSetAuthentication("eth1", "md5", "s3cret"), iface("eth1", "isis password md5 s3cret")},
		{"interface plain is clear", d.ISISSetAuthentication("eth1", "plain", "s3cret"), iface("eth1", "isis password clear s3cret")},
		{"no interface key", d.ISISRemoveAuthentication("eth1"), iface("eth1", "no isis password")},
		{"level-1 is the area's", d.ISISSetAreaAuthentication("level-1", "md5", "s3cret"), isis("area-password md5 s3cret")},
		{"level-2 is the domain's", d.ISISSetAreaAuthentication("level-2", "plain", "s3cret"), isis("domain-password clear s3cret")},
		{"no area key", d.ISISRemoveAreaAuthentication("level-1"), isis("no area-password")},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
	stop := d.ISISRemoveRouter()[0]
	if stop[0] != "sh" || !strings.Contains(stop[2], "no router isis kubendt") || !strings.Contains(stop[2], "'^ isis ' '^ (ip|ipv6) router isis '") {
		t.Errorf("stop must drop the process and sweep the interfaces, parameters first: %v", stop)
	}
	leave := d.ISISRemoveInterface("eth1")[0]
	if leave[0] != "sh" || !strings.Contains(leave[2], "if vtysh") || !strings.Contains(leave[2], "-c 'no isis passive'") || !strings.Contains(leave[2], "-c 'no isis hello-interval' -c 'no isis hello-multiplier' -c 'no isis password'") || !strings.HasSuffix(leave[2], "-c 'no ipv6 router isis kubendt'; fi") {
		t.Errorf("leaving must be guarded and end with the membership: %v", leave)
	}
}

// The bandwidth of every interface goes in one vtysh call, in whole Mbit/s.
func TestFRRLinkBandwidthCommands(t *testing.T) {
	d := FRRRouterDriver{}
	if got := d.LinkBandwidthCommands(nil); got != nil {
		t.Errorf("nothing to tell: %v", got)
	}
	got := d.LinkBandwidthCommands(map[string]int{"eth3": 0, "eth1": 1544, "eth2": 100000})
	want := [][]string{{"vtysh", "-c", "configure terminal",
		"-c", "interface eth1", "-c", "bandwidth 2",
		"-c", "interface eth2", "-c", "bandwidth 100",
		"-c", "interface eth3", "-c", "no bandwidth"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for kbit, mbit := range map[int]int{1: 1, 499: 1, 1499: 1, 1500: 2, 1544: 2, 10000: 10, 10_000_000: 10000, 900_000_000: 100000} {
		if got := frrBandwidthMbit(kbit); got != mbit {
			t.Errorf("%d kbit/s: got %d Mbit/s, want %d", kbit, got, mbit)
		}
	}
}

func TestFRRBFD(t *testing.T) {
	var d FRRRouterDriver
	iface := func(name string, lines ...string) [][]string {
		argv := []string{"vtysh", "-c", "configure terminal", "-c", "interface " + name}
		for _, l := range lines {
			argv = append(argv, "-c", l)
		}
		return [][]string{argv}
	}
	inISIS := func(name string, lines ...string) [][]string {
		set := "vtysh -c 'configure terminal' -c 'interface " + name + "'"
		for _, l := range lines {
			set += " -c '" + l + "'"
		}
		return [][]string{{"sh", "-c", "vtysh -c 'show running-config' | awk -v i=" + name + ` '$0=="interface "i{f=1;next} /^exit/{f=0} f && / router isis /{m=1} END{exit !m}' || ` +
			"{ echo '" + name + " is not in IS-IS'; exit 1; }; " + set}}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"ospf, the bfd line ahead of the interface's profile", d.OSPFSetBFD("eth1"), iface("eth1", "ip ospf bfd", "ip ospf bfd profile kubendt-if-eth1")},
		{"no ospf bfd", d.OSPFRemoveBFD("eth1"), iface("eth1", "no ip ospf bfd")},
		{"ospf6, a subinterface's profile with no dot", d.OSPF6SetBFD("eth1.10"), iface("eth1.10", "ipv6 ospf6 bfd", "ipv6 ospf6 bfd profile kubendt-if-eth1_10")},
		{"no ospf6 bfd", d.OSPF6RemoveBFD("eth1"), iface("eth1", "no ipv6 ospf6 bfd")},
		{"isis, only on an interface that is in it", d.ISISSetBFD("eth1"), inISIS("eth1", "isis bfd", "isis bfd profile kubendt-if-eth1")},
		{"no isis bfd, its profile line first since isisd keeps it", d.ISISRemoveBFD("eth1"), iface("eth1", "no isis bfd profile kubendt-if-eth1", "no isis bfd")},
		{"a profile, whole", d.BFDSetProfile(capabilities.BFDProfile{Name: "fast", Transmit: 100, Receive: 100, Multiplier: 3}),
			[][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "profile fast", "-c", "transmit-interval 100", "-c", "receive-interval 100", "-c", "detect-multiplier 3"}}},
		{"a profile with one value clears the others", d.BFDSetProfile(capabilities.BFDProfile{Name: "fast", Multiplier: 5}),
			[][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "profile fast", "-c", "no transmit-interval", "-c", "no receive-interval", "-c", "detect-multiplier 5"}}},
		{"no profile", d.BFDRemoveProfile("fast"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "no profile fast"}}},
		{"an interface's timers, in its own profile", d.BFDSetInterface("eth1", capabilities.BFDTimers{Transmit: 100, Receive: 100, Multiplier: 3}),
			[][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "profile kubendt-if-eth1", "-c", "transmit-interval 100", "-c", "receive-interval 100", "-c", "detect-multiplier 3"}}},
		{"no timers for an interface", d.BFDRemoveInterface("eth1"), [][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "no profile kubendt-if-eth1"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
}

// Nothing comes of a BFD line with bfdd down, so every action that asks for
// a session, and the profiles, wait for its socket.
func TestFRRBFDNeedsItsDaemon(t *testing.T) {
	var d FRRRouterDriver
	for name, c := range map[string]struct {
		capability string
		action     types.ActionEntry
		want       string
	}{
		"a profile":                  {"BFDCapable", types.ActionEntry{Type: "bfd_set_profile", BFDProfile: "fast"}, "bfdd"},
		"ospf_set_bfd":               {"OSPFCapable", types.ActionEntry{Type: "ospf_set_bfd", Iface: "eth1"}, "bfdd"},
		"isis_set_bfd":               {"ISISCapable", types.ActionEntry{Type: "isis_set_bfd", Iface: "eth1"}, "bfdd"},
		"a neighbour with bfd":       {"BGPCapable", types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", BFD: true}, "bfdd"},
		"a neighbour without":        {"BGPCapable", types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2"}, "bgpd"},
		"a static route with bfd":    {"L3Capable", types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254", BFD: true}, "bfdd"},
		"a static route without":     {"L3Capable", types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"}, ""},
		"ospf_remove_bfd needs none": {"OSPFCapable", types.ActionEntry{Type: "ospf_remove_bfd", Iface: "eth1"}, "ospfd"},
	} {
		cmd, failure, ok := d.CapabilityPrecondition(c.capability, c.action)
		if c.want == "" {
			if ok {
				t.Errorf("%s: wants %v", name, cmd)
			}
			continue
		}
		if !ok || cmd[2] != "/var/run/frr/"+c.want+".vty" {
			t.Errorf("%s: got %v, want the socket of %s", name, cmd, c.want)
		}
		if c.want == "bfdd" && !strings.Contains(failure, "deployed again") {
			t.Errorf("%s: the message does not say the node has to be deployed again: %q", name, failure)
		}
	}
}

func TestFRRVRRP(t *testing.T) {
	var d FRRRouterDriver
	script := func(cmds [][]string) string {
		if len(cmds) != 1 || len(cmds[0]) != 3 || cmds[0][0] != "sh" || cmds[0][1] != "-c" {
			t.Fatalf("want one shell script, got %q", cmds)
		}
		return cmds[0][2]
	}
	// In the order of the run: the macvlan made once with the group's MAC,
	// its addresses, the interface kept from answering ARP for them, then
	// vrrpd's lines with the new addresses ahead of the old ones' removal.
	ordered := func(name, s string, parts ...string) {
		at := 0
		for _, p := range parts {
			i := strings.Index(s[at:], p)
			if i < 0 {
				t.Errorf("%s: %q is missing, or out of its place, in\n%s", name, p, s)
				return
			}
			at += i + len(p)
		}
	}
	s := script(d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "eth1", VRID: 10, Addresses: []string{"10.0.1.254", "10.0.1.253"}}))
	ordered("a group as the router has it", s,
		`i=eth1 n=eth1v10v4 v=10 want=" 10.0.1.254 10.0.1.253 "`,
		"ip link show $n >/dev/null 2>&1 || { ip link add $n link $i type macvlan mode bridge && ip link set $n addrgenmode random && ip link set $n address 00:00:5e:00:01:0a; }",
		"modprobe macvlan", "exit 1",
		"ip addr replace $a/32 dev $n", "ip addr del $a dev $n", "ip link set $n up",
		"echo 1 > $c/arp_ignore && echo 2 > $c/arp_announce",
		// FRR's own version is 3, which a VyOS on the LAN does not speak: without this line there are two masters.
		`-c "interface $i" -c 'vrrp 10 version 2' -c 'no vrrp 10 priority' -c 'no vrrp 10 advertisement-interval' -c 'vrrp 10 preempt'`,
		`-c "vrrp $v ip $a"`, `-c "no vrrp $v ip $a"`, `"$@"`)
	s = script(d.VRRPAddGroup(capabilities.VRRPGroup{Iface: "eth1.10", VRID: 255, Addresses: []string{"10.0.1.254"}, Priority: 200, Interval: 2, NoPreempt: true}))
	ordered("every option, on a subinterface", s,
		`i=eth1.10 n=eth1.10v255v4 v=255 want=" 10.0.1.254 "`, "address 00:00:5e:00:01:ff",
		`-c 'vrrp 255 version 2' -c 'vrrp 255 priority 200' -c 'vrrp 255 advertisement-interval 2000' -c 'no vrrp 255 preempt'`)

	s = script(d.VRRPRemoveGroup("eth1", 10))
	ordered("a group removed", s, "i=eth1 n=eth1v10v4", `-c "interface $i" -c 'no vrrp 10' || exit 1`, "ip link del $n",
		// The interface answers ARP as before once no group rides on it.
		`ip -o link show type macvlan`, `index($2, p)`, "echo 0 > $c/arp_ignore && echo 0 > $c/arp_announce")

	// An interface down takes its groups, and its subinterfaces', out of
	// the running, after it is down so no goodbye leaves; up brings them
	// back, as backups. A router without vrrpd is left alone.
	for _, c := range []struct {
		name string
		got  [][]string
		link []string
		line string
	}{
		{"down", d.LinkDown("eth1"), []string{"ip", "link", "set", "eth1", "down"}, `-c "vrrp $v shutdown"`},
		{"up", d.LinkUp("eth1"), []string{"ip", "link", "set", "eth1", "up"}, `-c "no vrrp $v shutdown"`},
	} {
		if len(c.got) != 2 || !reflect.DeepEqual(c.got[0], c.link) {
			t.Fatalf("link %s: %q", c.name, c.got)
		}
		ordered("link "+c.name, script(c.got[1:]), "i=eth1; [ -S /var/run/frr/vrrpd.vty ] || exit 0", `on = ($2 == i || index($2, i ".") == 1)`, `on && $1 == "vrrp"`, `-c "interface $name" `+c.line)
	}

	cmd, failure, ok := d.CapabilityPrecondition("VRRPCapable", types.ActionEntry{Type: "vrrp_add_group", Iface: "eth1", VRID: 10})
	if !ok || cmd[2] != "/var/run/frr/vrrpd.vty" || !strings.Contains(failure, "deployed again") {
		t.Errorf("the daemon it waits for: %v, %q", cmd, failure)
	}
}

func TestFRRRouterAdvert(t *testing.T) {
	var d FRRRouterDriver
	// The advertising stops, the prefixes the interface held go, the new
	// lines come and it starts again, all in one vtysh run.
	script := func(iface string, lines ...string) [][]string {
		s := "set -- vtysh -c 'configure terminal' -c 'interface " + iface + "' -c 'ipv6 nd suppress-ra'; " +
			"for p in $(vtysh -c 'show running-config' | awk -v i=" + iface + ` '$1 == "interface" { on = ($2 == i) } $0 == "exit" { on = 0 } on && $2 == "nd" && $3 == "prefix" { print $4 }'); do ` +
			`set -- "$@" -c "no ipv6 nd prefix $p"; done; "$@"`
		for _, l := range lines {
			s += " -c '" + l + "'"
		}
		return [][]string{{"sh", "-c", s}}
	}
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"a router and no prefix, at zebra's own interval", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1"}),
			script("eth1", "no ipv6 nd ra-interval", "no ipv6 nd suppress-ra")},
		{"prefixes and an interval", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1", Prefixes: []string{"fd00:10::/64", "fd00:11::/64"}, Interval: 10}),
			script("eth1", "ipv6 nd prefix fd00:10::/64", "ipv6 nd prefix fd00:11::/64", "ipv6 nd ra-interval 10", "no ipv6 nd suppress-ra")},
		{"a lifetime is both of a prefix's", d.RAAddInterface(capabilities.RouterAdvert{Iface: "eth1.10", Prefixes: []string{"fd00:10::/64"}, Lifetime: 3600}),
			script("eth1.10", "ipv6 nd prefix fd00:10::/64 3600 3600", "no ipv6 nd ra-interval", "no ipv6 nd suppress-ra")},
		{"stopping leaves nothing behind", d.RARemoveInterface("eth1"), script("eth1", "no ipv6 nd ra-interval")},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.name, c.got, c.want)
		}
	}
	// zebra advertises, so there is no daemon to ask for.
	if _, _, has := d.CapabilityPrecondition("RouterAdvertCapable", types.ActionEntry{Type: "ra_add_interface", Iface: "eth1"}); has {
		t.Error("router advertisements should need no daemon")
	}
}

// A vtysh that keeps a configuration in a file: it shows it, drops the line
// a negation undoes, and lets an interface's block go only when the
// interface is not among the live ones, as FRR does. A description goes
// with "no description" and nothing after it, and a line with "stuck" in it
// stays whatever it is told.
const stubVtysh = `#!/bin/sh
conf="$STUB/running.conf"
echo "$*" >> "$STUB/calls.log"
[ "$2" != "show running-config" ] || { cat "$conf"; exit 0; }
ctx="$4"; line="$6"
case "$ctx" in
"mpls ldp")
	name=${8#no interface }
	awk -v i="$name" '$0 == "mpls ldp" { on = 1 } $0 == "exit" { on = 0 } on && $1 == "interface" && $2 == i { skip = 1; next } skip && $1 == "exit" { skip = 0; next } !skip' "$conf" > "$conf.new" && mv "$conf.new" "$conf"
	exit 0;;
"no interface "*)
	name=${ctx#no interface }
	! grep -qx "$name" "$STUB/live" || exit 1
	awk -v i="$name" '$0 == "interface " i { skip = 1; next } skip && $0 == "exit" { skip = 0; next } !skip' "$conf" > "$conf.new" && mv "$conf.new" "$conf"
	exit 0;;
esac
case "$line" in
*stuck*|"no description "*) exit 1;;
"no description") awk -v c="$ctx" '$0 == c { on = 1 } $0 == "exit" { on = 0 } !(on && $1 == "description")' "$conf" > "$conf.new" && mv "$conf.new" "$conf"; exit 0;;
"no "*) undo=${line#no };;
*) undo="no $line";;
esac
grep -qxF " $undo" "$conf" || exit 1
awk -v c="$ctx" -v u=" $undo" '$0 == c { on = 1 } $0 == "exit" { on = 0 } !(on && $0 == u)' "$conf" > "$conf.new" && mv "$conf.new" "$conf"
`

func TestFRRForgetsAnInterface(t *testing.T) {
	for _, tool := range []string{"sh", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	config := `!
interface eth1
 description to the office LAN
 ip ospf bfd
 ip ospf bfd profile fast
 ip ospf cost 30
 ipv6 nd prefix fd00:10::/64 3600 3600
 ipv6 ospf6 area 0
 no ipv6 nd suppress-ra
exit
!
interface eth1.10
 ipv6 ospf6 area 0
exit
!
interface eth10
 ip ospf cost 10
exit
!
`
	rip := `router rip
 passive-interface eth1
 passive-interface eth1.10
 passive-interface eth10
exit
!
`
	run := func(t *testing.T, config, live, iface string) (left, calls, out string, err error) {
		dir := t.TempDir()
		for name, content := range map[string]string{"vtysh": stubVtysh, "running.conf": config, "live": live, "calls.log": ""} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", "-c", FRRRouterDriver{}.ReleaseInterface(iface)[0][2])
		cmd.Env = append(os.Environ(), "STUB="+dir, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		b, err := cmd.CombinedOutput()
		conf, _ := os.ReadFile(filepath.Join(dir, "running.conf"))
		log, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		return string(conf), string(log), string(b), err
	}

	t.Run("an interface that is gone, with its subinterface and RIP's lines", func(t *testing.T) {
		left, _, out, err := run(t, config+rip, "eth10\n", "eth1")
		want := "!\n!\n!\ninterface eth10\n ip ospf cost 10\nexit\n!\nrouter rip\n passive-interface eth10\nexit\n!\n"
		if err != nil || left != want {
			t.Errorf("%v %s\nleft:\n%s", err, out, left)
		}
	})
	t.Run("one made again under its name keeps its block and none of its lines", func(t *testing.T) {
		left, calls, out, err := run(t, config, "eth1\neth10\n", "eth1")
		want := "!\ninterface eth1\nexit\n!\n!\ninterface eth10\n ip ospf cost 10\nexit\n!\n"
		if err != nil || left != want {
			t.Errorf("%v %s\nleft:\n%s", err, out, left)
		}
		// The profile goes ahead of the bfd line it hangs from.
		if profile, bfd := strings.Index(calls, "no ip ospf bfd profile fast"), strings.Index(calls, "-c no ip ospf bfd\n"); profile < 0 || bfd < profile {
			t.Errorf("the lines were not undone last first:\n%s", calls)
		}
		// With no RIP in the config its process is not entered, which would make it.
		if strings.Contains(calls, "router rip") {
			t.Errorf("RIP was entered on a router without it:\n%s", calls)
		}
	})
	t.Run("a subinterface alone", func(t *testing.T) {
		left, _, out, err := run(t, config+rip, "eth1\neth10\n", "eth1.10")
		if err != nil || strings.Contains(left, "eth1.10") || !strings.Contains(left, " ip ospf cost 30") || !strings.Contains(left, " passive-interface eth1\n") {
			t.Errorf("%v %s\nleft:\n%s", err, out, left)
		}
	})
	t.Run("what cannot be undone is said", func(t *testing.T) {
		_, _, out, err := run(t, "interface eth1\n ip ospf cost 30\n stuck line\nexit\n", "eth1\n", "eth1")
		if err == nil || !strings.Contains(out, "FRR still holds of eth1: eth1 stuck line") {
			t.Errorf("got %v %q", err, out)
		}
	})
	// LDP names its interfaces inside its own block, which is no interface's.
	ldp := "mpls ldp\n router-id 10.0.255.1\n !\n address-family ipv4\n  discovery transport-address 10.0.255.1\n  !\n  interface eth1\n  exit\n  !\n  interface eth10\n  exit\n  !\n exit-address-family\n !\nexit\n!\n"
	t.Run("an interface LDP runs on", func(t *testing.T) {
		left, _, out, err := run(t, config+ldp, "eth10\n", "eth1")
		want := "!\n!\n!\ninterface eth10\n ip ospf cost 10\nexit\n!\n" + strings.Replace(ldp, "  interface eth1\n  exit\n", "", 1)
		if err != nil || left != want {
			t.Errorf("%v %s\nleft:\n%s", err, out, left)
		}
	})
	t.Run("nothing held, nothing done", func(t *testing.T) {
		left, calls, out, err := run(t, "!\ninterface eth10\n ip ospf cost 10\nexit\n", "eth10\n", "eth1")
		if err != nil || !strings.Contains(left, "ip ospf cost 10") || strings.Contains(calls, "configure terminal") {
			t.Errorf("%v %s\nleft:\n%s\ncalls:\n%s", err, out, left, calls)
		}
	})
}

// A subinterface or a loopback an action deletes leaves FRR's configuration
// after the kernel's interface is gone.
func TestFRRRemovedInterfacesLeaveItsConfig(t *testing.T) {
	var d FRRRouterDriver
	for name, got := range map[string][][]string{"eth1.10": d.RemoveVLANSubinterface("eth1", 10), "dum0": d.RemoveLoopback("dum0")} {
		want := [][]string{{"ip", "link", "del", name}, {"sh", "-c", frrForgetInterface(name)}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %q\n want %q", name, got, want)
		}
	}
	// A bridge torn down is the third way an interface goes here.
	if got, want := d.TeardownBridge("br0"), [][]string{{"ip", "link", "set", "br0", "down"}, {"ip", "link", "del", "br0", "type", "bridge"}, {"sh", "-c", frrForgetInterface("br0")}}; !reflect.DeepEqual(got, want) {
		t.Errorf("br0:\n got  %q\n want %q", got, want)
	}
	if got := d.ReleaseInterface("eth2"); len(got) != 1 || !strings.HasPrefix(got[0][2], "i=eth2; ") {
		t.Errorf("ReleaseInterface: %q", got)
	}
}

// The default route's clearing run against a vtysh that shows every form
// staticd writes a line in: what carries no distance goes, a backup and a
// blackhole stay.
func TestFRRDefaultRouteLeavesTheBackups(t *testing.T) {
	for _, tool := range []string{"sh", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	config := `ip route 0.0.0.0/0 10.71.1.2
ip route 0.0.0.0/0 10.71.1.3 bfd
ip route 0.0.0.0/0 10.71.1.4 bfd profile 100
ip route 0.0.0.0/0 10.71.1.5 eth1
ip route 0.0.0.0/0 10.71.2.2 200
ip route 0.0.0.0/0 10.71.2.5 eth2 210
ip route 0.0.0.0/0 10.71.2.3 eth2 220 bfd profile 100
ip route 0.0.0.0/0 blackhole 250
ip route 10.9.0.0/16 10.71.1.2
ipv6 route ::/0 fd00:71:1::2
ipv6 route ::/0 fd00:71:2::2 200
ipv6 route ::/0 blackhole
`
	dir := t.TempDir()
	stub := "#!/bin/sh\n[ \"$2\" != 'show running-config' ] || { cat \"$STUB/running.conf\"; exit 0; }\necho \"$4\" >> \"$STUB/undone\"\n"
	for name, content := range map[string]string{"vtysh": stub, "running.conf": config, "undone": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, prefix := range []string{"0.0.0.0/0", "::/0"} {
		cmd := exec.Command("sh", "-c", frrClearMain(prefix))
		cmd.Env = append(os.Environ(), "STUB="+dir, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", prefix, err, out)
		}
	}
	undone, _ := os.ReadFile(filepath.Join(dir, "undone"))
	want := "no ip route 0.0.0.0/0 10.71.1.2\nno ip route 0.0.0.0/0 10.71.1.3 bfd\nno ip route 0.0.0.0/0 10.71.1.4 bfd profile 100\nno ip route 0.0.0.0/0 10.71.1.5 eth1\nno ipv6 route ::/0 fd00:71:1::2\n"
	if string(undone) != want {
		t.Errorf("undone:\n%s\nwant:\n%s", undone, want)
	}
}

// Paths from a PCE: an interface in IS-IS tells its link once the router
// does, pathd is the client, and a policy takes the first free binding
// label when it has none.
func TestFRRPathsFromAPCE(t *testing.T) {
	var d FRRRouterDriver
	te := d.ISISSetTrafficEngineering("10.0.0.1")
	if len(te) != 2 || !strings.HasSuffix(strings.Join(te[0], " "), "mpls-te on -c mpls-te router-address 10.0.0.1 -c mpls-te export") || !strings.Contains(te[1][2], `-c "interface $i" -c 'link-params' -c 'exit-link-params'`) {
		t.Errorf("the links told: %v", te)
	}
	if join := d.ISISAddInterface("eth1", "", true, true); len(join) != 2 || !strings.Contains(join[1][2], "mpls-te on") || !strings.HasSuffix(join[1][2], "|| exit 0; vtysh -c 'configure terminal' -c 'interface eth1' -c 'link-params' -c 'exit-link-params'") {
		t.Errorf("an interface that joins later: %v", join)
	}
	if got := d.TESetLinkMetric("eth1", 1000); got[0][2] != "vtysh -c 'configure terminal' -c 'interface eth1' -c 'link-params' -c 'metric 1000' -c 'exit-link-params'" {
		t.Errorf("a second metric: %v", got)
	}
	if got := d.ISISRemoveTrafficEngineering(); !strings.Contains(got[0][2], "-c 'no link-params'") || !strings.HasSuffix(got[0][2], "-c 'no mpls-te on'") {
		t.Errorf("no longer told: %v", got)
	}
	pce := d.SRTESetPCE("10.0.0.6", "10.0.0.1")
	if len(pce) != 2 || pce[0][2] != frrMPLSOn || !strings.HasSuffix(pce[1][2], "-c 'pcep' -c 'pce kubendt' -c 'address ip 10.0.0.6' -c 'source-address ip 10.0.0.1' -c 'exit' -c 'pcc' -c 'peer kubendt precedence 10'") {
		t.Errorf("the PCE: %v", pce)
	}
	policy := d.SRTEAddPolicy(capabilities.SRPolicy{Color: 10, Endpoint: "10.0.0.4", Minimize: "te"})
	if len(policy) != 2 || !strings.Contains(policy[1][2], "b=1000000; while") || !strings.Contains(policy[1][2], `-c 'policy color 10 endpoint 10.0.0.4' -c 'name kubendt-10-10.0.0.4' -c "binding-sid $b"`) ||
		!strings.HasSuffix(policy[1][2], "-c 'no metric igp' -c 'no metric te' -c 'metric te 1'") {
		t.Errorf("a policy: %v", policy)
	}
	if got := d.SRTERemovePolicy(10, "10.0.0.4"); !strings.HasSuffix(got[0][2], "-c 'no policy color 10 endpoint 10.0.0.4'") {
		t.Errorf("a policy out: %v", got)
	}
	if !strings.Contains(strings.Join(d.StartupCommands(), " "), "pathd=yes") || !strings.Contains(strings.Join(d.StartupCommands(), " "), `-M pathd_pcep`) {
		t.Errorf("pathd starts with its PCEP module: %v", d.StartupCommands())
	}
}

// A colour is one more thing an import policy sets: FRR resolves what it
// permits through the policy of that colour to the route's next hop.
func TestFRRColourOnWhatBGPLearns(t *testing.T) {
	var d FRRRouterDriver
	with := strings.Join(d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.4", Color: 10})[0], " ")
	if !strings.Contains(with, "route-map kubendt-10-0-0-4-in permit 10") || !strings.Contains(with, "-c set sr-te color 10 -c router bgp") {
		t.Errorf("a colour: %s", with)
	}
	if out := strings.Join(d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.0.0.4", Export: true, MED: ptr.To(5)})[0], " "); strings.Contains(out, "sr-te") {
		t.Errorf("an export policy has no colour to clear: %s", out)
	}
	if v6 := strings.Join(d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "fd00::2", MED: ptr.To(5), V6: true})[0], " "); strings.Contains(v6, "sr-te") {
		t.Errorf("nor an IPv6 one: %s", v6)
	}
}
