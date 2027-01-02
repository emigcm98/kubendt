package vyos

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

func NewVyOSRouterDriver() *VyOSRouterDriver {
	return &VyOSRouterDriver{
		Meta: drivers_meta.NewMeta("VyOSRouterDriver", "router"),
		// Every action is a configure-mode batch through the guest's HTTP API,
		// one atomic commit each. Reads go through vyos_api on their own.
		ExecutorMeta: executor.NewExecutorMeta(executor.VyOSAPIApplyExecutorName),
	}
}

var _ capabilities.L2Capable = (*VyOSRouterDriver)(nil)
var _ capabilities.L3Capable = (*VyOSRouterDriver)(nil)
var _ capabilities.OSPFCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.RIPCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.OSPF6Capable = (*VyOSRouterDriver)(nil)
var _ capabilities.BGPCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.ISISCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.BFDCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.BFDInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.RouterAdvertCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.RouterAdvertInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.VRRPCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.VRRPInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.DHCPServerCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.DHCPInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.DNSServerCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.StaticRouteMonitor = (*VyOSRouterDriver)(nil)
var _ capabilities.DefaultRouteMonitor = (*VyOSRouterDriver)(nil)
var _ capabilities.VtyshRunner = (*VyOSRouterDriver)(nil)
var _ capabilities.RouteInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.NeighborInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.NATRuleInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.OSPFInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.OSPF6Inspector = (*VyOSRouterDriver)(nil)
var _ capabilities.RIPInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.BGPInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.ISISInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.MPLSCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.LDPCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.LDPInspector = (*VyOSRouterDriver)(nil)
var _ capabilities.SegmentRoutingCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.SegmentRoutingInspector = (*VyOSRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceInspector = (*VyOSRouterDriver)(nil)
var _ drivers_meta.EffectiveSingleInterfaceInspector = (*VyOSRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceStateInspector = (*VyOSRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*VyOSRouterDriver)(nil)
var _ drivers_meta.GuestToolProvider = (*VyOSRouterDriver)(nil)
var _ drivers_meta.GuestMTUSetter = (*VyOSRouterDriver)(nil)
var _ drivers_meta.InterfaceForgetter = (*VyOSRouterDriver)(nil)
var _ drivers_meta.LeftoverSweeper = (*VyOSRouterDriver)(nil)
var _ drivers_meta.Tidier = (*VyOSRouterDriver)(nil)
var _ drivers_meta.StaticRouteKeeper = (*VyOSRouterDriver)(nil)
var _ drivers_meta.DeviceProvider = (*VyOSRouterDriver)(nil)
var _ drivers_meta.ShellProvider = (*VyOSRouterDriver)(nil)
var _ drivers_meta.InterfaceNameConstrainer = (*VyOSRouterDriver)(nil)
var _ drivers_meta.RuntimeProvider = (*VyOSRouterDriver)(nil)

// Runtime tells the rest of the backend that VyOS pods run a QEMU guest VM,
// which drives pod-spec choices like KVM device requests, privileged mode,
// the iface-counts ConfigMap mount and the serial-shell behaviour. The flag
// is derived here rather than asked from the user.
func (VyOSRouterDriver) Runtime() string {
	return drivers_meta.RuntimeQEMU
}

// vyosIfacePath is the config path of an interface: `ethernet eth1`,
// `ethernet eth1 vif 10` for the subinterface eth1.10, `loopback lo`,
// `dummy dum0`, `tunnel tun0`, `vxlan vxlan10` and `bridge br0`. Everywhere
// else (protocols, operational commands) VyOS names them as the kernel does.
func vyosIfacePath(iface string) string {
	if iface == "lo" {
		return "loopback lo"
	}
	if vyosBridgeNameRe.MatchString(iface) {
		return "bridge " + iface
	}
	if capabilities.IsLoopbackName(iface) {
		return "dummy " + iface
	}
	if capabilities.IsGREName(iface) {
		return "tunnel " + iface
	}
	if capabilities.IsVXLANName(iface) {
		return "vxlan " + iface
	}
	if parent, vif, ok := strings.Cut(iface, "."); ok {
		return "ethernet " + parent + " vif " + vif
	}
	return "ethernet " + iface
}

var _ capabilities.SubinterfaceCapable = (*VyOSRouterDriver)(nil)

func (VyOSRouterDriver) AddVLANSubinterface(parent string, vlan int, cidr string) [][]string {
	path := "interfaces ethernet " + parent + " vif " + strconv.Itoa(vlan)
	cmds := [][]string{{"set " + path}}
	if cidr != "" {
		cmds = append(cmds, []string{"set " + path + " address " + cidr})
	}
	return cmds
}

func (VyOSRouterDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	return [][]string{{"delete interfaces ethernet " + parent + " vif " + strconv.Itoa(vlan)}}
}

var _ capabilities.LoopbackCapable = (*VyOSRouterDriver)(nil)

func (VyOSRouterDriver) AddLoopback(iface, cidr string) [][]string {
	path := "interfaces dummy " + iface
	cmds := [][]string{{"set " + path}}
	if cidr != "" {
		cmds = append(cmds, []string{"set " + path + " address " + cidr})
	}
	return cmds
}

func (VyOSRouterDriver) RemoveLoopback(iface string) [][]string {
	return [][]string{{"delete interfaces dummy " + iface}}
}

var _ capabilities.GRECapable = (*VyOSRouterDriver)(nil)
var _ capabilities.GREInspector = (*VyOSRouterDriver)(nil)

// The MTU is set: VyOS gives a tunnel 1476 whatever it runs over.
func (VyOSRouterDriver) GREAddTunnel(t capabilities.GRETunnel) [][]string {
	path := "interfaces tunnel " + t.Iface
	cmds := [][]string{
		{"set " + path + " encapsulation gre"},
		{"set " + path + " source-address " + t.Local},
		{"set " + path + " remote " + t.Remote},
		{"set " + path + " mtu " + strconv.Itoa(t.MTU)},
	}
	if t.CIDR != "" {
		cmds = append(cmds, []string{"set " + path + " address " + t.CIDR})
	}
	return cmds
}

func (VyOSRouterDriver) GRERemoveTunnel(iface string) [][]string {
	return [][]string{{"delete interfaces tunnel " + iface}}
}

func (VyOSRouterDriver) GRETunnels(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.LinuxGRETunnelsThrough(func(argv []string) ([]byte, error) {
		return executor.ExecAndGet(namespace, pod, append([]string{"ssh_qemu", "sudo"}, argv...))
	})
}

var _ capabilities.VXLANCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.VXLANInspector = (*VyOSRouterDriver)(nil)

// The other end is written anew: VyOS keeps a list of them, and one sent
// again would stand beside the old.
func (VyOSRouterDriver) VXLANAddTunnel(t capabilities.VXLANTunnel) [][]string {
	path := "interfaces vxlan " + t.Iface
	return [][]string{
		{"set " + path + " vni " + strconv.Itoa(t.VNI)},
		{"set " + path + " source-address " + t.Local},
		{"delete " + path + " remote"},
		{"set " + path + " remote " + t.Remote},
		{"set " + path + " port " + strconv.Itoa(capabilities.VXLANPort)},
		{"set " + path + " mtu " + strconv.Itoa(t.MTU)},
	}
}

func (VyOSRouterDriver) VXLANRemoveTunnel(iface string) [][]string {
	return [][]string{{"delete interfaces vxlan " + iface}}
}

func (VyOSRouterDriver) VXLANTunnels(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.LinuxVXLANTunnelsThrough(func(argv []string) ([]byte, error) {
		return executor.ExecAndGet(namespace, pod, append([]string{"ssh_qemu", "sudo"}, argv...))
	})
}

var _ capabilities.SwitchCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.FDBInspector = (*VyOSRouterDriver)(nil)

// VyOS takes no other name for a bridge and says so itself.
var vyosBridgeNameRe = regexp.MustCompile(`^br\d+$`)

// The MTU is set: a VyOS bridge says 1500 whatever its ports say, where a
// Linux one takes theirs.
func (VyOSRouterDriver) SetupBridge(bridge string, ifaces []string) [][]string {
	path := "interfaces bridge " + bridge
	cmds := [][]string{{"set " + path + " mtu " + strconv.Itoa(capabilities.UnderlayMTU())}}
	for _, iface := range ifaces {
		cmds = append(cmds, []string{"set " + path + " member interface " + iface})
	}
	return cmds
}

func (VyOSRouterDriver) TeardownBridge(bridge string) [][]string {
	return [][]string{{"delete interfaces bridge " + bridge}}
}

func (VyOSRouterDriver) AddInterfaceToBridge(iface, bridge string) [][]string {
	return [][]string{{"set interfaces bridge " + bridge + " member interface " + iface}}
}

func (VyOSRouterDriver) RemoveInterfaceFromBridge(iface, bridge string) [][]string {
	return [][]string{{"delete interfaces bridge " + bridge + " member interface " + iface}}
}

func (VyOSRouterDriver) BridgeFDB(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.LinuxFDBThrough(func(argv []string) ([]byte, error) {
		return executor.ExecAndGet(namespace, pod, append([]string{"ssh_qemu", "sudo"}, argv...))
	})
}

// vyosIfaceNameRe enforces VyOS' ethernet config schema: only ethN names.
var vyosIfaceNameRe = regexp.MustCompile(`^eth\d+$`)

// InterfaceNameConstraints reflects what VyOS' configd accepts for
// `interfaces ethernet <name>`. eth0 is reserved for the cluster (primary CNI)
// passthrough NIC.
func (VyOSRouterDriver) InterfaceNameConstraints() drivers_meta.InterfaceNameConstraints {
	return drivers_meta.InterfaceNameConstraints{
		Pattern:      vyosIfaceNameRe,
		PatternHuman: "ethN (e.g. eth1, eth10, eth42)",
		Reserved:     []string{"eth0"},
	}
}

// ReadinessProbeCommands makes the pod Ready only when both control channels
// into the guest answer: ssh_qemu (rescue path) and the HTTP API (hot path,
// what configure and replay use). SSH comes up well before the API, so
// probing SSH alone made Ready arrive while the router could not yet be
// configured. Probing starts at 30 s (boot optimisations pulled the envelope
// below the historical ~73 s) with the same total failure budget as before,
// 30 + 5*21 = 135 s.
func (VyOSRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	return drivers_meta.ReadinessProbeSpec{
		Command: []string{"sh", "-c",
			`ssh_qemu echo ok >/dev/null && vyos_api retrieve '{"op":"showConfig","path":["system","host-name"]}' >/dev/null`},
		InitialDelaySeconds: 30,
		PeriodSeconds:       5,
		TimeoutSeconds:      12, // a guest that is silent takes ssh_qemu up to 11 s to say so
		FailureThreshold:    21,
	}
}

// GuestWrapper runs a Linux argv inside the guest over ssh_qemu, with sudo
// for raw sockets. The pod netns has no connectivity (the cluster IP lives
// in the guest) and a tool must use the guest routing table anyway.
func (VyOSRouterDriver) GuestWrapper() []string {
	return []string{"ssh_qemu", "sudo"}
}

// GuestTools lists what the guest image ships: traceroute, tcptraceroute and
// mtr from VyOS itself, and the static iperf3 that Dockerfile.kubendt puts
// in the overlay, since VyOS's own 3.12 has no --json-stream.
func (VyOSRouterDriver) GuestTools() []string {
	return []string{drivers_meta.ToolTrace, drivers_meta.ToolIperf}
}

// Devices: the VM needs KVM.
func (VyOSRouterDriver) Devices() []string { return []string{"/dev/kvm"} }

var (
	_ drivers_meta.LiveLinksProvider = (*VyOSRouterDriver)(nil)
	_ drivers_meta.LiveLinksProber   = (*VyOSRouterDriver)(nil)
	_ drivers_meta.InterfaceAttacher = (*VyOSRouterDriver)(nil)
	_ drivers_meta.InterfaceReleaser = (*VyOSRouterDriver)(nil)
)

// vyosHotplug is the image's helper that gives the running guest a NIC for a
// pod interface, or takes it away: the tap, the redirect, the NIC under the
// interface's name and the guest's interface config.
const vyosHotplug = "/usr/local/bin/kubendt-hotplug"

// TakesLinksLive: the guest gets and loses NICs while it runs, on an image
// that carries the helper.
func (VyOSRouterDriver) TakesLinksLive() bool { return true }

func (VyOSRouterDriver) LiveLinksProbe() []string { return []string{"test", "-x", vyosHotplug} }

// AttachInterface gives the guest its NIC and, while segment routing runs,
// MPLS on it as on the links that were there: no action by interface would
// see to it later.
func (VyOSRouterDriver) AttachInterface(iface string) [][]string {
	return [][]string{
		{vyosHotplug, "add", iface},
		{"sh", "-c", `vyos_api retrieve '{"op":"showConfig","path":["protocols","isis","segment-routing"]}' >/dev/null 2>&1 || exit 0; ` +
			`vyos_api configure '[{"op":"set","path":["protocols","mpls","interface","` + iface + `"]}]' >/dev/null`},
	}
}

func (VyOSRouterDriver) ReleaseInterface(iface string) [][]string {
	return [][]string{{vyosHotplug, "del", iface}}
}

// The per-interface nodes this driver's actions write outside the interface's
// own. With the interface gone VyOS refuses every later commit of OSPF,
// OSPFv3 or IS-IS while one of theirs still names it, and LDP and radvd
// would run again on one that came back under the name.
var vyosInterfaceNodes = [][]string{
	{"protocols", "ospf", "interface"},
	{"protocols", "ospfv3", "interface"},
	{"protocols", "isis", "interface"},
	{"protocols", "mpls", "ldp", "interface"},
	{"protocols", "pim", "interface"},
	{"protocols", "static", "arp", "interface"},
	{"service", "router-advert", "interface"},
}

// LeftoverCommands is what an action leaves to do that only the guest's
// config can tell, in the same commit. When BGP stops, the route-maps and
// prefix lists the policies of its neighbours left: `delete protocols bgp`
// takes the bindings and leaves them, and nothing is ever bound to a policy
// that is gone. And the default route kept to its own place.
func (VyOSRouterDriver) LeavesLeftovers(a types.ActionEntry) bool {
	switch a.Type {
	case "bgp_remove_router", "set_default_route", "remove_default_route", "dhcp_remove_pool", "pim_remove_rp":
		return true
	}
	return vyosTouchesMPLS(a)
}

func (d VyOSRouterDriver) LeftoverCommands(namespace, pod string, a types.ActionEntry) [][]string {
	if !d.LeavesLeftovers(a) {
		return nil
	}
	cfg, err := vyosFetchConfig(namespace, pod)
	if err != nil {
		return nil
	}
	if vyosTouchesMPLS(a) {
		return vyosMPLSLeftovers(cfg, a)
	}
	if a.Type == "bgp_remove_router" {
		return vyosPolicyLeftovers(cfg)
	}
	if a.Type == "dhcp_remove_pool" {
		return vyosDHCPLeftovers(cfg, a.CIDR)
	}
	if a.Type == "pim_remove_rp" {
		rp, groups, err := capabilities.PIMRendezvousPoint(a)
		if err != nil {
			return nil
		}
		return vyosPIMLeftovers(cfg, rp, groups)
	}
	return vyosDefaultRouteLeftovers(cfg, a)
}

// vyosHollowNodes are the nodes that say nothing with nothing under them.
// VyOS keeps the one a delete emptied and shows it in its configuration, so
// taking a route away leaves `protocols static route <prefix>` behind. A "*"
// is any name. A node some action makes empty on purpose is none of them:
// an interface in IS-IS or in PIM, a BFD profile left for its sessions, a
// family a BGP neighbour is active in.
var vyosHollowNodes = [][]string{
	{"protocols", "static", "route", "*"}, {"protocols", "static", "route"},
	{"protocols", "static", "route6", "*"}, {"protocols", "static", "route6"},
	{"protocols", "static", "arp", "interface", "*"}, {"protocols", "static", "arp", "interface"}, {"protocols", "static", "arp"},
	{"protocols", "static"},
	{"policy", "route-map"}, {"policy", "prefix-list"}, {"policy", "prefix-list6"}, {"policy"},
	{"protocols", "bgp", "neighbor", "*", "address-family", "*", "route-map"},
	{"protocols", "bgp", "neighbor", "*", "address-family", "*", "prefix-list"},
	{"protocols", "bgp", "address-family", "*", "redistribute"}, {"protocols", "bgp", "address-family", "*"}, {"protocols", "bgp", "address-family"},
	{"protocols", "isis", "redistribute", "*"}, {"protocols", "isis", "redistribute"},
	{"protocols", "isis", "default-information", "originate", "*"}, {"protocols", "isis", "default-information", "originate"}, {"protocols", "isis", "default-information"},
	{"protocols", "ospf", "area", "*"}, {"protocols", "ospf", "area"}, {"protocols", "ospf", "interface", "*"}, {"protocols", "ospf", "interface"},
	{"protocols", "ospf", "redistribute"}, {"protocols", "ospf", "default-information"}, {"protocols", "ospf", "parameters"}, {"protocols", "ospf"},
	{"protocols", "ospfv3", "area", "*"}, {"protocols", "ospfv3", "area"}, {"protocols", "ospfv3", "interface", "*"}, {"protocols", "ospfv3", "interface"},
	{"protocols", "ospfv3", "redistribute"}, {"protocols", "ospfv3", "default-information"}, {"protocols", "ospfv3", "parameters"}, {"protocols", "ospfv3"},
	{"protocols", "rip", "redistribute"}, {"protocols", "rip"}, {"protocols", "ripng", "redistribute"}, {"protocols", "ripng"},
	{"service", "dns", "forwarding"}, {"service", "dns"},
	{"system", "static-host-mapping", "host-name"}, {"system", "static-host-mapping"},
	{"service", "router-advert", "interface"}, {"service", "router-advert"},
	{"high-availability", "vrrp", "group"}, {"high-availability", "vrrp"}, {"high-availability"},
	{"firewall", "ipv4", "*", "filter", "rule"}, {"firewall", "ipv4", "*", "filter"}, {"firewall", "ipv4", "*"}, {"firewall", "ipv4"},
	{"firewall", "ipv6", "*", "filter", "rule"}, {"firewall", "ipv6", "*", "filter"}, {"firewall", "ipv6", "*"}, {"firewall", "ipv6"},
	{"firewall"},
	{"nat", "source", "rule"}, {"nat", "source"}, {"nat", "destination", "rule"}, {"nat", "destination"}, {"nat"},
}

// vyosOwnLines is what the driver writes beside a protocol's first action,
// which alone does not keep the protocol: OSPF's opaque capability.
var vyosOwnLines = map[string][]string{"protocols ospf": {"capability"}}

// vyosHollowAt says whether a path is one of the nodes, and whether one of
// them lies under it.
func vyosHollowAt(path []string) (is, under bool) {
	for _, node := range vyosHollowNodes {
		if len(node) < len(path) {
			continue
		}
		fits := true
		for i, name := range path {
			fits = fits && (node[i] == "*" || node[i] == name)
		}
		if fits {
			is, under = is || len(node) == len(path), under || len(node) > len(path)
		}
	}
	return is, under
}

// vyosHollow is the deletes of the nodes of that list the config holds with
// nothing under them, the outermost of each: a node whose last child goes
// with this goes too.
func vyosHollow(cfg map[string]interface{}) [][]string {
	var walk func(node map[string]interface{}, path []string) ([][]string, bool)
	walk = func(node map[string]interface{}, path []string) ([][]string, bool) {
		var deletes [][]string
		var kept []string
		for _, name := range slices.Sorted(maps.Keys(node)) {
			at := append(slices.Clone(path), name)
			is, under := vyosHollowAt(at)
			child, isNode := node[name].(map[string]interface{})
			if !isNode || (!is && !under) {
				kept = append(kept, name)
				continue
			}
			inner, empty := walk(child, at)
			if is && empty {
				deletes = append(deletes, []string{"delete " + strings.Join(at, " ")})
				continue
			}
			deletes = append(deletes, inner...)
			kept = append(kept, name)
		}
		own := vyosOwnLines[strings.Join(path, " ")]
		return deletes, !slices.ContainsFunc(kept, func(name string) bool { return !slices.Contains(own, name) })
	}
	deletes, _ := walk(cfg, nil)
	return deletes
}

// TidyCommands takes out what the undos of a request left empty.
func (VyOSRouterDriver) TidyCommands(namespace, pod string) [][]string {
	cfg, err := vyosFetchConfig(namespace, pod)
	if err != nil {
		return nil
	}
	return vyosHollow(cfg)
}

// vyosDefaultRouteLeftovers keeps set_default_route and remove_default_route
// to the default route's own place: the next hops of the route to everything
// that carry no distance. A set takes out the others of them, which it
// would leave next to the new one. A remove has deleted the whole route by
// then, and what carries a distance, a backup, or is no next hop is put
// back as it read.
func vyosDefaultRouteLeftovers(cfg map[string]interface{}, a types.ActionEntry) [][]string {
	prefix := "0.0.0.0/0"
	if a.Family == "6" || capabilities.IsIPv6(a.Gateway) {
		prefix = "::/0"
	}
	node := vyosStaticRoute(prefix) + prefix
	route, _ := cfgChild(cfg, strings.Fields(node)...)
	hops, _ := route["next-hop"].(map[string]interface{})
	backup := func(gw string) (map[string]interface{}, bool) {
		hop, _ := hops[gw].(map[string]interface{})
		_, has := hop["distance"]
		return hop, has
	}
	var lines [][]string
	if a.Type == "set_default_route" {
		for _, gw := range slices.Sorted(maps.Keys(hops)) {
			if _, stays := backup(gw); !stays && gw != a.Gateway {
				lines = append(lines, []string{"delete " + node + " next-hop " + gw})
			}
		}
		return lines
	}
	for _, key := range slices.Sorted(maps.Keys(route)) {
		if key != "next-hop" {
			lines = append(lines, vyosSetLines(node+" "+key, route[key])...)
			continue
		}
		for _, gw := range slices.Sorted(maps.Keys(hops)) {
			if hop, stays := backup(gw); stays {
				lines = append(lines, vyosSetLines(node+" next-hop "+gw, hop)...)
			}
		}
	}
	return lines
}

// vyosSetLines is the set lines that write a piece of the guest's config as
// it reads: a node with nothing under it, a value, or a list of them.
func vyosSetLines(path string, node interface{}) [][]string {
	switch v := node.(type) {
	case map[string]interface{}:
		if len(v) == 0 {
			return [][]string{{"set " + path}}
		}
		var out [][]string
		for _, key := range slices.Sorted(maps.Keys(v)) {
			out = append(out, vyosSetLines(path+" "+key, v[key])...)
		}
		return out
	case []interface{}:
		var out [][]string
		for _, item := range v {
			out = append(out, vyosSetLines(path, item)...)
		}
		return out
	case string:
		if strings.ContainsAny(v, " \t") {
			v = `"` + v + `"`
		}
		return [][]string{{"set " + path + " " + v}}
	}
	return nil
}

var vyosPolicyNameRe = regexp.MustCompile(`^kubendt-.*-(in|out)$`)

// vyosPolicyLeftovers is the deletes of every route-map and prefix list of
// a neighbour's policy that the config holds.
func vyosPolicyLeftovers(cfg map[string]interface{}) [][]string {
	policy, _ := cfg["policy"].(map[string]interface{})
	var lines [][]string
	for _, kind := range []string{"route-map", "prefix-list", "prefix-list6"} {
		held, _ := policy[kind].(map[string]interface{})
		names := make([]string, 0, len(held))
		for name := range held {
			if vyosPolicyNameRe.MatchString(name) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			lines = append(lines, []string{"delete policy " + kind + " " + name})
		}
	}
	return lines
}

// The protocols VyOS commits only with an interface, and what stops each.
var vyosNeedsInterface = map[string]struct{ name, stop string }{
	"isis": {"IS-IS", "isis_remove_router"},
	"ldp":  {"LDP", "ldp_remove_router"},
}

// ForgetInterfaceCommands deletes what the guest's config holds of the
// interfaces under those nodes, as a RIP passive interface, as the
// interface of a VRRP group and as a bridge's port, read from the guest so
// that only what is there is deleted. A router's only IS-IS or LDP
// interface cannot go while the protocol stays, VyOS refuses it: that one
// is left and said, with the rest still taken out.
func (VyOSRouterDriver) ForgetInterfaceCommands(namespace, pod string, ifaces []string) ([][]string, error) {
	cfg, err := vyosFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	lines, kept := vyosForgetInterfaceLines(cfg, ifaces)
	var stays []error
	for _, protocol := range slices.Sorted(maps.Keys(kept)) {
		p := vyosNeedsInterface[protocol]
		stays = append(stays, fmt.Errorf("%s is all the %s interfaces the router has and VyOS does not let them go while %s stays (%s stops it)", strings.Join(kept[protocol], ", "), p.name, p.name, p.stop))
	}
	return lines, errors.Join(stays...)
}

// vyosForgetInterfaceLines is the deletes, and by protocol the interfaces
// left in place because none other would remain.
func vyosForgetInterfaceLines(cfg map[string]interface{}, ifaces []string) (lines [][]string, kept map[string][]string) {
	// A vif is named after its interface, eth2.10, and goes with it.
	names := func(name string) bool {
		return slices.ContainsFunc(ifaces, func(iface string) bool { return name == iface || strings.HasPrefix(name, iface+".") })
	}
	for _, path := range vyosInterfaceNodes {
		node, _ := cfgChild(cfg, path...)
		held := make([]string, 0, len(node))
		for name := range node {
			if names(name) {
				held = append(held, name)
			}
		}
		sort.Strings(held)
		// The node before `interface` names the protocol.
		protocol := path[len(path)-2]
		if _, needs := vyosNeedsInterface[protocol]; needs && len(held) > 0 && len(held) == len(node) {
			if kept == nil {
				kept = map[string][]string{}
			}
			kept[protocol] = held
			continue
		}
		for _, name := range held {
			lines = append(lines, []string{"delete " + strings.Join(path, " ") + " " + name})
		}
	}
	// MPLS on an interface is a list under its node, and VyOS does not drop
	// an interface that is in it.
	for _, name := range cfgLeaves(cfg, "protocols", "mpls", "interface") {
		if names(name) {
			lines = append(lines, []string{"delete protocols mpls interface " + name})
		}
	}
	for _, v6 := range []bool{false, true} {
		for _, name := range cfgLeaves(cfg, strings.Fields(vyosRIP(v6)+"passive-interface")...) {
			if names(name) {
				lines = append(lines, []string{"delete " + vyosRIP(v6) + "passive-interface " + name})
			}
		}
	}
	// A VRRP group names its interface inside, and VyOS lets the interface
	// go from under it: the group would run again on one that came back.
	groups, _ := cfgChild(cfg, strings.Fields(vyosVRRP)...)
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		node, _ := groups[group].(map[string]interface{})
		if iface, ok := cfgLeaf(node, "interface"); ok && names(iface) {
			lines = append(lines, []string{"delete " + vyosVRRP + group})
		}
	}
	// A bridge's port cannot be deleted while it is one.
	bridges, _ := cfgChild(cfg, "interfaces", "bridge")
	for _, bridge := range slices.Sorted(maps.Keys(bridges)) {
		node, _ := bridges[bridge].(map[string]interface{})
		ports, _ := cfgChild(node, "member", "interface")
		for _, port := range slices.Sorted(maps.Keys(ports)) {
			if names(port) {
				lines = append(lines, []string{"delete interfaces bridge " + bridge + " member interface " + port})
			}
		}
	}
	return lines, kept
}

// GuestMTUCommands sets the MTU of a guest interface through the API; the
// pod's ethN and tapN are set by the platform itself.
func (VyOSRouterDriver) GuestMTUCommands(iface string, mtu int) [][]string {
	return [][]string{{"set interfaces " + vyosIfacePath(iface) + " mtu " + strconv.Itoa(mtu)}}
}

// Shells: the VyOS CLI, an ssh session into the guest over the same channel
// the executors use, which lands in the operational shell. Configure mode
// refuses a plain exit while a change waits for its commit.
func (VyOSRouterDriver) Shells() []drivers_meta.ShellSpec {
	return []drivers_meta.ShellSpec{{Mode: "vyos", Label: "VyOS CLI (ssh)", Command: []string{"ssh_qemu"}, Leave: "exit discard\n"}}
}

type VyOSRouterDriver struct {
	drivers_meta.Meta
	executor.ExecutorMeta
	capabilities.L2Base
	capabilities.NATBase
}

var _ capabilities.NATCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.NAT64Capable = (*VyOSRouterDriver)(nil)
var _ drivers_meta.SNATInterfaceInspector = (*VyOSRouterDriver)(nil)

// ─── NAT ─────────────────────────────────────────────────────────────────────

// vyosNATRuleNum returns a deterministic NAT rule number derived from the
// key string and the base offset (100 for SNAT, 200 for DNAT).
func vyosNATRuleNum(key string, base int) string {
	sum := 0
	for _, c := range key {
		sum += int(c)
	}
	return strconv.Itoa(base + (sum%90)*10)
}

// `nat` and `nat66` carry the same rule tree; the v6 source match is a
// prefix where the v4 one is an address.
func vyosNAT(v6 bool) string {
	if v6 {
		return "nat66"
	}
	return "nat"
}

// EnableSNAT configures MASQUERADE on VyOS for the given interface.
func (VyOSRouterDriver) EnableSNAT(iface string, v6 bool) [][]string {
	rule := vyosNATRuleNum(iface, 100)
	p := "set " + vyosNAT(v6) + " source rule " + rule + " "
	match := "source address 0.0.0.0/0"
	if v6 {
		match = "source prefix ::/0"
	}
	return [][]string{
		{p + "outbound-interface name " + iface},
		{p + match},
		{p + "translation address masquerade"},
	}
}

// DisableSNAT removes the MASQUERADE rule on VyOS for the given interface.
func (VyOSRouterDriver) DisableSNAT(iface string, v6 bool) [][]string {
	return [][]string{
		{"delete " + vyosNAT(v6) + " source rule " + vyosNATRuleNum(iface, 100)},
	}
}

// EnableDNAT configures DNAT port-forwarding on VyOS. A forward on eth0 needs
// what it sends in masqueraded, which VyOS's rules cannot say: the image's
// own table does it (kubendt-nat-in).
func (VyOSRouterDriver) EnableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	rule := vyosNATRuleNum(fmt.Sprintf("%s%d%s", iface, externalPort, protocol), 200)
	p := "set " + vyosNAT(v6) + " destination rule " + rule + " "
	return [][]string{
		{p + "inbound-interface name " + iface},
		{p + "protocol " + protocol},
		{p + "destination port " + strconv.Itoa(externalPort)},
		{p + "translation address " + internalIP},
		{p + "translation port " + strconv.Itoa(internalPort)},
	}
}

// DisableDNAT removes a DNAT rule on VyOS.
func (VyOSRouterDriver) DisableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	return [][]string{
		{"delete " + vyosNAT(v6) + " destination rule " + vyosNATRuleNum(fmt.Sprintf("%s%d%s", iface, externalPort, protocol), 200)},
	}
}

// GetSNATInterfaces returns the interfaces with an active MASQUERADE rule.
// Read from the cached /retrieve config JSON, which replaced the ~1.8s
// `show nat source rules` op-mode call.
func (d *VyOSRouterDriver) GetSNATInterfaces(namespace, podName string) ([]string, error) {
	cfg, err := vyosRetrieveConfig(namespace, podName)
	if err != nil {
		return nil, err
	}
	return vyosSNATInterfacesFromConfig(cfg), nil
}

// vyosSNATInterfacesFromConfig walks nat.source.rule.* for the rules whose
// translation address is "masquerade" and returns their outbound interfaces,
// each once, in the order of the rule numbers. Handles both the current
// schema (outbound-interface { name X }) and the pre-1.4 flat form
// (outbound-interface X).
func vyosSNATInterfacesFromConfig(cfg map[string]interface{}) []string {
	rules, ok := cfgChild(cfg, "nat", "source", "rule")
	if !ok {
		return nil
	}
	nums := make([]string, 0, len(rules))
	for n := range rules {
		nums = append(nums, n)
	}
	sort.Strings(nums)
	var out []string
	for _, n := range nums {
		rule, ok := rules[n].(map[string]interface{})
		if !ok {
			continue
		}
		if addr, _ := cfgLeaf(rule, "translation", "address"); addr != "masquerade" {
			continue
		}
		name, ok := cfgLeaf(rule, "outbound-interface", "name")
		if !ok {
			name, ok = cfgLeaf(rule, "outbound-interface")
		}
		if ok && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// ─── L2 ──────────────────────────────────────────────────────────────────────

// LinkDown returns the VyOS configure-mode commands to disable an interface.
func (VyOSRouterDriver) LinkDown(iface string) [][]string {
	return [][]string{{"set interfaces " + vyosIfacePath(iface) + " disable"}}
}

// LinkUp returns the VyOS configure-mode commands to enable an interface.
func (VyOSRouterDriver) LinkUp(iface string) [][]string {
	return [][]string{{"delete interfaces " + vyosIfacePath(iface) + " disable"}}
}

func (VyOSRouterDriver) SetMAC(iface, mac string) [][]string {
	return [][]string{{"set interfaces " + vyosIfacePath(iface) + " mac " + mac}}
}

// ─── L3 ──────────────────────────────────────────────────────────────────────

func (VyOSRouterDriver) SetIP(iface, cidr string) [][]string {
	return [][]string{{"set interfaces " + vyosIfacePath(iface) + " address " + cidr}}
}

func (VyOSRouterDriver) ReplaceIP(iface, cidr string) [][]string {
	return [][]string{
		{"delete interfaces " + vyosIfacePath(iface) + " address"},
		{"set interfaces " + vyosIfacePath(iface) + " address " + cidr},
	}
}

func (VyOSRouterDriver) RemoveIP(iface, cidr string) [][]string {
	return [][]string{{"delete interfaces " + vyosIfacePath(iface) + " address " + cidr}}
}

// The default route's next hop is written anew, so that one sent again
// without bfd loses it: a set merges into the hop it finds.
func vyosDefaultRoute(gateway string, more ...string) [][]string {
	prefix := "0.0.0.0/0"
	if capabilities.IsIPv6(gateway) {
		prefix = "::/0"
	}
	return vyosAnew(vyosStaticRoute(prefix)+prefix+" next-hop "+gateway, 0, more...)
}

func (VyOSRouterDriver) SetDefaultRoute(gateway string) [][]string {
	return vyosDefaultRoute(gateway)
}

func (VyOSRouterDriver) SetMonitoredDefaultRoute(gateway, profile string) [][]string {
	more := []string{"bfd"}
	if profile != "" {
		more = append(more, "bfd profile "+profile)
	}
	return vyosDefaultRoute(gateway, more...)
}

func (VyOSRouterDriver) RemoveDefaultRoute() [][]string {
	return [][]string{{"delete protocols static route 0.0.0.0/0"}}
}

func (VyOSRouterDriver) RemoveDefaultRoute6() [][]string {
	return [][]string{{"delete protocols static route6 ::/0"}}
}

// KeepsStaticRoutes: the guest's config holds a route whose link is gone.
func (VyOSRouterDriver) KeepsStaticRoutes() bool { return true }

// vyosStaticRoute is the static route node of a prefix's family.
func vyosStaticRoute(dstCIDR string) string {
	if capabilities.IsIPv6(dstCIDR) {
		return "protocols static route6 "
	}
	return "protocols static route "
}

// A node is written anew, since a set merges into it and would keep the
// distance or the interface of an earlier call.
func vyosAnew(node string, distance int, more ...string) [][]string {
	cmds := [][]string{{"delete " + node}, {"set " + node}}
	if distance > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s distance %d", node, distance)})
	}
	for _, m := range more {
		cmds = append(cmds, []string{"set " + node + " " + m})
	}
	return cmds
}

func (VyOSRouterDriver) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	hop := vyosStaticRoute(dstCIDR) + dstCIDR + " next-hop " + via
	if dev != "" {
		return vyosAnew(hop, distance, "interface "+dev)
	}
	return vyosAnew(hop, distance)
}

func (VyOSRouterDriver) AddMonitoredStaticRoute(dstCIDR, via, dev string, distance int, profile string) [][]string {
	more := []string{"bfd"}
	if profile != "" {
		more = append(more, "bfd profile "+profile)
	}
	if dev != "" {
		more = append(more, "interface "+dev)
	}
	return vyosAnew(vyosStaticRoute(dstCIDR)+dstCIDR+" next-hop "+via, distance, more...)
}

// vyosBFD writes the bfd node of an interface or a neighbour anew, so a
// profile left out of a second call goes from the config. The FRR under
// VyOS does not tell bfdd, and the session runs on that profile's timers
// until the profile itself goes or the session is made again.
func vyosBFD(node, profile string) [][]string {
	cmds := [][]string{{"delete " + node + " bfd"}, {"set " + node + " bfd"}}
	if profile != "" {
		cmds = append(cmds, []string{"set " + node + " bfd profile " + profile})
	}
	return cmds
}

func (VyOSRouterDriver) OSPFSetBFD(iface string) [][]string {
	return vyosBFD("protocols ospf interface "+iface, capabilities.BFDInterfaceProfile(iface))
}

func (VyOSRouterDriver) OSPFRemoveBFD(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " bfd"}}
}

func (VyOSRouterDriver) OSPF6SetBFD(iface string) [][]string {
	return vyosBFD("protocols ospfv3 interface "+iface, capabilities.BFDInterfaceProfile(iface))
}

func (VyOSRouterDriver) OSPF6RemoveBFD(iface string) [][]string {
	return [][]string{{"delete protocols ospfv3 interface " + iface + " bfd"}}
}

func (VyOSRouterDriver) ISISSetBFD(iface string) [][]string {
	return vyosBFD("protocols isis interface "+iface, capabilities.BFDInterfaceProfile(iface))
}

func (VyOSRouterDriver) ISISRemoveBFD(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface + " bfd"}}
}

// A profile is written anew: a set would keep the values of an earlier call.
func (VyOSRouterDriver) BFDSetProfile(p capabilities.BFDProfile) [][]string {
	node := "protocols bfd profile " + p.Name
	cmds := [][]string{{"delete " + node}}
	for _, v := range []struct {
		name  string
		value int
	}{{"transmit", p.Transmit}, {"receive", p.Receive}, {"multiplier", p.Multiplier}} {
		if v.value > 0 {
			cmds = append(cmds, []string{fmt.Sprintf("set %s interval %s %d", node, v.name, v.value)})
		}
	}
	return cmds
}

// An interface's timers are a profile of its own, which its sessions name
// whether it is there or not.
func (d VyOSRouterDriver) BFDSetInterface(iface string, t capabilities.BFDTimers) [][]string {
	return d.BFDSetProfile(capabilities.BFDProfile{Name: capabilities.BFDInterfaceProfile(iface), Transmit: t.Transmit, Receive: t.Receive, Multiplier: t.Multiplier})
}

// The profile is emptied and kept: a session does not take up one that
// goes and comes back.
func (VyOSRouterDriver) BFDRemoveInterface(iface string) [][]string {
	node := "protocols bfd profile " + capabilities.BFDInterfaceProfile(iface)
	return [][]string{{"delete " + node + " interval"}, {"set " + node}}
}

func (VyOSRouterDriver) BFDRemoveProfile(name string) [][]string {
	return [][]string{{"delete protocols bfd profile " + name}}
}

func (d VyOSRouterDriver) BFDPeers(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBFDPeers(d, namespace, pod)
}

func (VyOSRouterDriver) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	return [][]string{{"delete " + vyosStaticRoute(dstCIDR) + dstCIDR + " next-hop " + via}}
}

func (VyOSRouterDriver) AddBlackholeRoute(dstCIDR string, distance int) [][]string {
	return vyosAnew(vyosStaticRoute(dstCIDR)+dstCIDR+" blackhole", distance)
}

func (VyOSRouterDriver) RemoveBlackholeRoute(dstCIDR string) [][]string {
	return [][]string{{"delete " + vyosStaticRoute(dstCIDR) + dstCIDR + " blackhole"}}
}

// A static ARP entry hangs off the plain interface name, vifs included.
func (VyOSRouterDriver) AddStaticNeighbor(iface, address, mac string) [][]string {
	return [][]string{{"set protocols static arp interface " + iface + " address " + address + " mac " + mac}}
}

func (VyOSRouterDriver) RemoveStaticNeighbor(iface, address string) [][]string {
	return [][]string{{"delete protocols static arp interface " + iface + " address " + address}}
}

func (VyOSRouterDriver) AddDNSNameserver(server string) [][]string {
	return [][]string{{"set system name-server " + server}}
}

func (VyOSRouterDriver) RemoveDNSNameserver(server string) [][]string {
	return [][]string{{"delete system name-server " + server}}
}

func (VyOSRouterDriver) AddDNSSearch(domain string) [][]string {
	return [][]string{{"set system domain-search " + domain}}
}

func (VyOSRouterDriver) RemoveDNSSearch(domain string) [][]string {
	return [][]string{{"delete system domain-search " + domain}}
}

func (VyOSRouterDriver) SetDNS(servers, search []string) [][]string {
	cmds := [][]string{{"delete system name-server"}, {"delete system domain-search"}}
	for _, s := range servers {
		cmds = append(cmds, []string{"set system name-server " + s})
	}
	for _, d := range search {
		cmds = append(cmds, []string{"set system domain-search " + d})
	}
	return cmds
}

func (VyOSRouterDriver) ClearDNS() [][]string {
	return [][]string{{"delete system name-server"}, {"delete system domain-search"}}
}

// ─── OSPFv3 ──────────────────────────────────────────────────────────────────

func (VyOSRouterDriver) OSPF6SetRouterID(routerID string) [][]string {
	return [][]string{{"set protocols ospfv3 parameters router-id " + routerID}}
}

func (VyOSRouterDriver) OSPF6RemoveRouterID() [][]string {
	return [][]string{{"delete protocols ospfv3 parameters router-id"}}
}

func (VyOSRouterDriver) OSPF6AddInterface(iface, area string) [][]string {
	return [][]string{{"set protocols ospfv3 interface " + iface + " area " + area}}
}

func (VyOSRouterDriver) OSPF6RemoveInterface(iface, area string) [][]string {
	return [][]string{{"delete protocols ospfv3 interface " + iface + " area"}}
}

func (VyOSRouterDriver) OSPF6PassiveInterface(iface string) [][]string {
	return [][]string{{"set protocols ospfv3 interface " + iface + " passive"}}
}

func (VyOSRouterDriver) OSPF6RemovePassiveInterface(iface string) [][]string {
	return [][]string{{"delete protocols ospfv3 interface " + iface + " passive"}}
}

func (VyOSRouterDriver) OSPF6Redistribute(r capabilities.Redistribution) [][]string {
	return vyosRedistribute("protocols ospfv3 redistribute "+r.Source, r, true)
}

func (VyOSRouterDriver) OSPF6RemoveRedistribute(source string) [][]string {
	return [][]string{{"delete protocols ospfv3 redistribute " + source}}
}

func (VyOSRouterDriver) OSPF6OriginateDefault() [][]string {
	return [][]string{{"set protocols ospfv3 default-information originate always"}}
}

func (VyOSRouterDriver) OSPF6RemoveOriginateDefault() [][]string {
	return [][]string{{"delete protocols ospfv3 default-information originate"}}
}

func vyosOSPF6Iface(iface string) string { return "protocols ospfv3 interface " + iface + " " }

func (VyOSRouterDriver) OSPF6MTUIgnore(iface string) [][]string {
	return [][]string{{"set " + vyosOSPF6Iface(iface) + "mtu-ignore"}}
}

func (VyOSRouterDriver) OSPF6RemoveMTUIgnore(iface string) [][]string {
	return [][]string{{"delete " + vyosOSPF6Iface(iface) + "mtu-ignore"}}
}

func (VyOSRouterDriver) OSPF6SetCost(iface string, cost int) [][]string {
	return [][]string{{fmt.Sprintf("set %scost %d", vyosOSPF6Iface(iface), cost)}}
}

func (VyOSRouterDriver) OSPF6RemoveCost(iface string) [][]string {
	return [][]string{{"delete " + vyosOSPF6Iface(iface) + "cost"}}
}

func (VyOSRouterDriver) OSPF6SetPriority(iface string, priority int) [][]string {
	return [][]string{{fmt.Sprintf("set %spriority %d", vyosOSPF6Iface(iface), priority)}}
}

func (VyOSRouterDriver) OSPF6RemovePriority(iface string) [][]string {
	return [][]string{{"delete " + vyosOSPF6Iface(iface) + "priority"}}
}

func (VyOSRouterDriver) OSPF6SetTimers(iface string, hello, dead int) [][]string {
	return [][]string{
		{fmt.Sprintf("set %shello-interval %d", vyosOSPF6Iface(iface), hello)},
		{fmt.Sprintf("set %sdead-interval %d", vyosOSPF6Iface(iface), dead)},
	}
}

func (VyOSRouterDriver) OSPF6RemoveTimers(iface string) [][]string {
	return [][]string{
		{"delete " + vyosOSPF6Iface(iface) + "hello-interval"},
		{"delete " + vyosOSPF6Iface(iface) + "dead-interval"},
	}
}

func (VyOSRouterDriver) OSPF6SetNetworkType(iface, networkType string) [][]string {
	return [][]string{{"set " + vyosOSPF6Iface(iface) + "network " + networkType}}
}

func (VyOSRouterDriver) OSPF6RemoveNetworkType(iface string) [][]string {
	return [][]string{{"delete " + vyosOSPF6Iface(iface) + "network"}}
}

// vyosSetAreaType writes an area's type anew: the type is a tree, and a set
// alone would leave the other type or a no-summary next to the new one.
func vyosSetAreaType(protocol, area, areaType string) [][]string {
	node := "protocols " + protocol + " area " + area + " area-type"
	return [][]string{{"delete " + node}, {"set " + node + " " + vyosAreaType(areaType)}}
}

func (VyOSRouterDriver) OSPF6SetAreaType(area, areaType string) [][]string {
	return vyosSetAreaType("ospfv3", area, areaType)
}

func (VyOSRouterDriver) OSPF6RemoveAreaType(area, areaType string) [][]string {
	return [][]string{{"delete protocols ospfv3 area " + area + " area-type"}}
}

func (VyOSRouterDriver) OSPF6AddAreaRange(area, cidr string) [][]string {
	return [][]string{{"set protocols ospfv3 area " + area + " range " + cidr}}
}

func (VyOSRouterDriver) OSPF6RemoveAreaRange(area, cidr string) [][]string {
	return [][]string{{"delete protocols ospfv3 area " + area + " range " + cidr}}
}

// ─── RIP ─────────────────────────────────────────────────────────────────────
// `protocols rip` and `protocols ripng` carry the same nodes.

func vyosRIP(v6 bool) string {
	if v6 {
		return "protocols ripng "
	}
	return "protocols rip "
}

// VyOS names the v6 OSPF ospfv3 on the redistribute node.
func vyosRIPSource(source string, v6 bool) string {
	if source == "ospf" && v6 {
		return "ospfv3"
	}
	return source
}

func (VyOSRouterDriver) RIPAddInterface(iface string, v6 bool) [][]string {
	return [][]string{{"set " + vyosRIP(v6) + "interface " + iface}}
}

func (VyOSRouterDriver) RIPRemoveInterface(iface string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "interface " + iface}}
}

func (VyOSRouterDriver) RIPAddNetwork(network string, v6 bool) [][]string {
	return [][]string{{"set " + vyosRIP(v6) + "network " + network}}
}

func (VyOSRouterDriver) RIPRemoveNetwork(network string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "network " + network}}
}

func (VyOSRouterDriver) RIPPassiveInterface(iface string, v6 bool) [][]string {
	return [][]string{{"set " + vyosRIP(v6) + "passive-interface " + iface}}
}

func (VyOSRouterDriver) RIPRemovePassiveInterface(iface string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "passive-interface " + iface}}
}

func (VyOSRouterDriver) RIPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	return vyosRedistribute(vyosRIP(v6)+"redistribute "+vyosRIPSource(r.Source, v6), r, true)
}

func (VyOSRouterDriver) RIPRemoveRedistribute(source string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "redistribute " + vyosRIPSource(source, v6)}}
}

func (VyOSRouterDriver) RIPSetTimers(update, timeout, garbage int, v6 bool) [][]string {
	p := vyosRIP(v6)
	return [][]string{
		{fmt.Sprintf("set %stimers update %d", p, update)},
		{fmt.Sprintf("set %stimers timeout %d", p, timeout)},
		{fmt.Sprintf("set %stimers garbage-collection %d", p, garbage)},
	}
}

func (VyOSRouterDriver) RIPRemoveTimers(v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "timers"}}
}

func (VyOSRouterDriver) RIPOriginateDefault(v6 bool) [][]string {
	return [][]string{{"set " + vyosRIP(v6) + "default-information originate"}}
}

// The whole node goes: VyOS keeps originating while an empty
// default-information is left.
func (VyOSRouterDriver) RIPRemoveOriginateDefault(v6 bool) [][]string {
	return [][]string{{"delete " + vyosRIP(v6) + "default-information"}}
}

// ─── Inspections ─────────────────────────────────────────────────────────────
// VyOS runs FRR, so the routing reads are the same vtysh commands inside
// the guest; the neighbour table comes from the guest's ip, and the NAT
// rules from the configuration, which is what VyOS applies.

// ssh joins its arguments with spaces and the guest's shell splits them
// again, so the vtysh command travels in single quotes as one word.
func vyosVtyshArgv(command string) []string {
	return []string{"ssh_qemu", "sudo", "vtysh", "-c", "'" + command + "'"}
}

func (VyOSRouterDriver) Vtysh(namespace, pod, command string) ([]byte, error) {
	out, err := executor.ExecAndGet(namespace, pod, vyosVtyshArgv(command))
	return out, capabilities.VtyshError(out, err)
}

func (d VyOSRouterDriver) Routes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRRoutes(d, namespace, pod)
}

func (VyOSRouterDriver) Neighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.LinuxNeighborsThrough(func(argv []string) ([]byte, error) {
		return executor.ExecAndGet(namespace, pod, append([]string{"ssh_qemu", "sudo"}, argv...))
	})
}

func (VyOSRouterDriver) Interfaces(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.LinuxInterfacesThrough(func(argv []string) ([]byte, error) {
		return executor.ExecAndGet(namespace, pod, append([]string{"ssh_qemu", "sudo"}, argv...))
	})
}

func (d VyOSRouterDriver) OSPFNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPFNeighbors(d, namespace, pod)
}

func (d VyOSRouterDriver) OSPFInterfaces(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPFInterfaces(d, namespace, pod)
}

func (d VyOSRouterDriver) OSPF6Neighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPF6Neighbors(d, namespace, pod)
}

func (d VyOSRouterDriver) OSPF6Interfaces(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPF6Interfaces(d, namespace, pod)
}

func (d VyOSRouterDriver) RIPRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRRIPRoutes(d, namespace, pod)
}

func (d VyOSRouterDriver) BGPSummary(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBGPSummary(d, namespace, pod)
}

func (d VyOSRouterDriver) BGPRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBGPRoutes(d, namespace, pod)
}

func (d VyOSRouterDriver) ISISNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRISISNeighbors(d, namespace, pod)
}

func (d VyOSRouterDriver) MPLSLabels(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRMPLSLabels(d, namespace, pod)
}

func (d VyOSRouterDriver) LDPNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRLDPNeighbors(d, namespace, pod)
}

func (d VyOSRouterDriver) LDPBindings(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRLDPBindings(d, namespace, pod)
}

var _ capabilities.PIMCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.PIMInspector = (*VyOSRouterDriver)(nil)

// IGMP hangs from the interface's PIM node, and goes with it wherever a
// host can be.
func (VyOSRouterDriver) PIMAddInterface(iface string) [][]string {
	if capabilities.IsLoopback(iface) {
		return [][]string{{"set protocols pim interface " + iface}}
	}
	return [][]string{{"set protocols pim interface " + iface + " igmp"}}
}

func (VyOSRouterDriver) PIMRemoveInterface(iface string) [][]string {
	return [][]string{{"delete protocols pim interface " + iface}}
}

func (VyOSRouterDriver) PIMSetRP(rp, groups string) [][]string {
	return [][]string{{"set protocols pim rp address " + rp + " group " + groups}}
}

func (VyOSRouterDriver) PIMRemoveRP(rp, groups string) [][]string {
	return [][]string{{"delete protocols pim rp address " + rp + " group " + groups}}
}

// vyosPIMLeftovers takes a rendezvous point out with its last range of
// groups, since VyOS refuses the commit that leaves one with none.
func vyosPIMLeftovers(cfg map[string]interface{}, rp, groups string) [][]string {
	node := []string{"protocols", "pim", "rp", "address", rp}
	for _, g := range cfgLeaves(cfg, append(node, "group")...) {
		if g != groups {
			return nil
		}
	}
	return [][]string{{"delete " + strings.Join(node, " ")}}
}

func (d VyOSRouterDriver) PIMNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRPIMNeighbors(d, namespace, pod)
}

func (d VyOSRouterDriver) PIMRendezvousPoints(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRPIMRendezvousPoints(d, namespace, pod)
}

func (d VyOSRouterDriver) IGMPGroups(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRIGMPGroups(d, namespace, pod)
}

func (d VyOSRouterDriver) MulticastRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRMulticastRoutes(d, namespace, pod)
}

// NATRules lists the source and destination rules of nat and nat66 as the
// configuration holds them.
func (d *VyOSRouterDriver) NATRules(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := vyosRetrieveConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	var rows capabilities.Rows
	for _, t := range []struct{ tree, family string }{{"nat", "4"}, {"nat66", "6"}} {
		for _, kind := range []string{"source", "destination"} {
			rules, ok := cfgChild(cfg, t.tree, kind, "rule")
			if !ok {
				continue
			}
			nums := make([]string, 0, len(rules))
			for n := range rules {
				nums = append(nums, n)
			}
			sort.Strings(nums)
			for _, n := range nums {
				rule, _ := rules[n].(map[string]interface{})
				var parts []string
				for _, path := range [][]string{{"inbound-interface", "name"}, {"outbound-interface", "name"}, {"source", "address"}, {"source", "prefix"}, {"protocol"}, {"destination", "address"}, {"destination", "prefix"}, {"destination", "port"}, {"translation", "address"}, {"translation", "port"}} {
					if v, ok := cfgLeaf(rule, path...); ok {
						parts = append(parts, strings.Join(path, " ")+" "+v)
					}
				}
				rows = append(rows, map[string]string{"family": t.family, "chain": kind + " rule " + n, "rule": strings.Join(parts, ", ")})
			}
		}
	}
	return rows, nil
}

// ─── RouterAdvertCapable ─────────────────────────────────────────────────────
// radvd advertises, under `service router-advert`, and tells the hosts of a
// change at every commit. It says goodbye only when its last interface goes:
// one that stops while another goes on leaves its hosts the router as their
// gateway until three intervals have passed.

const vyosRA = "service router-advert interface "

// The node is written anew, so what a second call leaves out is gone. VyOS
// refuses a valid lifetime below the preferred one, hence both.
func (VyOSRouterDriver) RAAddInterface(ra capabilities.RouterAdvert) [][]string {
	node := vyosRA + ra.Iface
	cmds := [][]string{{"delete " + node}, {"set " + node}}
	for _, p := range ra.Prefixes {
		if ra.Lifetime == 0 {
			cmds = append(cmds, []string{"set " + node + " prefix " + p})
			continue
		}
		for _, kind := range []string{"valid", "preferred"} {
			cmds = append(cmds, []string{fmt.Sprintf("set %s prefix %s %s-lifetime %d", node, p, kind, ra.Lifetime)})
		}
	}
	if ra.Interval > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s interval max %d", node, ra.Interval)})
	}
	return cmds
}

func (VyOSRouterDriver) RARemoveInterface(iface string) [][]string {
	return [][]string{{"delete " + vyosRA + iface}}
}

// RouterAdverts reads the configuration, which is what radvd is given.
func (d *VyOSRouterDriver) RouterAdverts(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := vyosRetrieveConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	return vyosRouterAdverts(cfg), nil
}

func vyosRouterAdverts(cfg map[string]interface{}) capabilities.Rows {
	ifaces, _ := cfgChild(cfg, strings.Fields(vyosRA)...)
	rows := capabilities.Rows{}
	for _, name := range slices.Sorted(maps.Keys(ifaces)) {
		iface, _ := ifaces[name].(map[string]interface{})
		held, _ := cfgChild(iface, "prefix")
		prefixes := slices.Sorted(maps.Keys(held))
		lifetimes := make([]string, len(prefixes))
		for i, p := range prefixes {
			lifetimes[i], _ = cfgLeaf(held, p, "valid-lifetime")
		}
		interval, _ := cfgLeaf(iface, "interval", "max")
		rows = append(rows, capabilities.RouterAdvertRow(name, prefixes, lifetimes, interval))
	}
	return rows
}

// ─── VRRPCapable ─────────────────────────────────────────────────────────────
// keepalived runs the groups, under `high-availability vrrp`, in version 2.
// A group is named after its interface and number, and with
// rfc3768-compatibility it answers from the group's MAC, as FRR does.

const vyosVRRP = "high-availability vrrp group "

func vyosVRRPGroup(iface string, vrid int) string {
	return fmt.Sprintf("%skubendt-%s-%d", vyosVRRP, iface, vrid)
}

// The node is written anew, so what a second call leaves out is gone.
func (VyOSRouterDriver) VRRPAddGroup(g capabilities.VRRPGroup) [][]string {
	node := vyosVRRPGroup(g.Iface, g.VRID)
	cmds := [][]string{{"delete " + node}, {"set " + node + " interface " + g.Iface}, {fmt.Sprintf("set %s vrid %d", node, g.VRID)}, {"set " + node + " rfc3768-compatibility"}}
	for _, a := range g.Addresses {
		cmds = append(cmds, []string{"set " + node + " address " + a + "/32"})
	}
	if g.Priority > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s priority %d", node, g.Priority)})
	}
	if g.Interval > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s advertise-interval %d", node, g.Interval)})
	}
	if g.NoPreempt {
		cmds = append(cmds, []string{"set " + node + " no-preempt"})
	}
	return cmds
}

func (VyOSRouterDriver) VRRPRemoveGroup(iface string, vrid int) [][]string {
	return [][]string{{"delete " + vyosVRRPGroup(iface, vrid)}}
}

// The op-mode script behind `show vrrp`, asked for what it holds as JSON.
var vyosVRRPState = []string{"ssh_qemu", "sudo", "/usr/libexec/vyos/op_mode/vrrp.py", "show_summary", "--raw"}

// VRRPGroups reads the groups from the configuration and the state of each
// from keepalived, which does not run, and is not asked, with none.
func (d *VyOSRouterDriver) VRRPGroups(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := vyosRetrieveConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	if groups, _ := cfgChild(cfg, strings.Fields(vyosVRRP)...); len(groups) == 0 {
		return capabilities.Rows{}, nil
	}
	state, err := executor.ExecAndGet(namespace, pod, vyosVRRPState)
	if err != nil {
		return nil, fmt.Errorf("the VRRP state could not be read: %s", strings.TrimSpace(string(state)))
	}
	return vyosVRRPGroups(cfg, state)
}

// keepalived's states, by the words FRR has for them.
var vyosVRRPStates = map[int]string{0: "Initialize", 1: "Backup", 2: "Master", 3: "Fault"}

func vyosVRRPGroups(cfg map[string]interface{}, state []byte) (capabilities.Rows, error) {
	var running []struct {
		Data struct {
			Name  string `json:"iname"`
			State int    `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(state, &running); err != nil {
		return nil, err
	}
	states := map[string]string{}
	for _, r := range running {
		states[r.Data.Name] = vyosVRRPStates[r.Data.State]
	}
	groups, _ := cfgChild(cfg, strings.Fields(vyosVRRP)...)
	rows := capabilities.Rows{}
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		group, _ := groups[name].(map[string]interface{})
		iface, _ := cfgLeaf(group, "interface")
		vrid, _ := cfgLeaf(group, "vrid")
		held, _ := cfgChild(group, "address")
		addresses := make([]string, 0, len(held))
		for _, a := range slices.Sorted(maps.Keys(held)) {
			addresses = append(addresses, strings.TrimSuffix(a, "/32"))
		}
		priority, ok := cfgLeaf(group, "priority")
		if !ok {
			priority = "100"
		}
		interval, ok := cfgLeaf(group, "advertise-interval")
		if !ok {
			interval = "1"
		}
		_, noPreempt := group["no-preempt"]
		rows = append(rows, capabilities.VRRPGroupRow(iface, vrid, states[name], priority, addresses, interval, !noPreempt))
	}
	capabilities.SortVRRPGroups(rows)
	return rows, nil
}

// ─── DHCP server ─────────────────────────────────────────────────────────────
// A pool is a shared network of its own, named after its subnet, so one is
// written and removed without a look at the others.

const vyosDHCP = "service dhcp-server"

const vyosDHCPNetworkPrefix = "kubendt-"

func vyosDHCPNetwork(subnet string) string {
	return vyosDHCPNetworkPrefix + strings.ReplaceAll(subnet, "/", "-")
}

// DHCPAddPool writes the pool whole. Kea wants a number for each subnet, and
// the network address as one is a number no other subnet has. A static lease
// is named after its host, which is the name the lease then carries.
func (VyOSRouterDriver) DHCPAddPool(p capabilities.DHCPPool) [][]string {
	network := vyosDHCP + " shared-network-name " + vyosDHCPNetwork(p.Subnet)
	subnet := network + " subnet " + p.Subnet
	ip, _, _ := net.ParseCIDR(p.Subnet)
	cmds := [][]string{{"delete " + network}, {fmt.Sprintf("set %s subnet-id %d", subnet, binary.BigEndian.Uint32(ip.To4()))}}
	if p.RangeStart != "" {
		cmds = append(cmds, []string{"set " + subnet + " range 0 start " + p.RangeStart}, []string{"set " + subnet + " range 0 stop " + p.RangeEnd})
	}
	if p.Gateway != "" {
		cmds = append(cmds, []string{"set " + subnet + " option default-router " + p.Gateway})
	}
	for _, server := range p.DNSServers {
		cmds = append(cmds, []string{"set " + subnet + " option name-server " + server})
	}
	if p.Domain != "" {
		cmds = append(cmds, []string{"set " + subnet + " option domain-name " + p.Domain})
	}
	if p.Lifetime > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s lease %d", subnet, p.Lifetime)})
	}
	for _, l := range p.Static {
		mapping := subnet + " static-mapping " + l.Hostname
		cmds = append(cmds, []string{"set " + mapping + " mac " + l.MAC}, []string{"set " + mapping + " ip-address " + l.Address})
	}
	// The names of the leases reach the DNS server through the hosts file.
	return append(cmds, []string{"set " + vyosDHCP + " hostfile-update"})
}

func (VyOSRouterDriver) DHCPRemovePool(subnet string) [][]string {
	return [][]string{{"delete " + vyosDHCP + " shared-network-name " + vyosDHCPNetwork(subnet)}}
}

// vyosDHCPLeftovers takes the server out with its last pool, since VyOS
// refuses the commit that leaves one with no shared network.
func vyosDHCPLeftovers(cfg map[string]interface{}, subnet string) [][]string {
	server, ok := cfgChild(cfg, strings.Fields(vyosDHCP)...)
	if !ok {
		return nil
	}
	networks, _ := cfgChild(server, "shared-network-name")
	for name := range networks {
		if name != vyosDHCPNetwork(subnet) {
			return nil
		}
	}
	return [][]string{{"delete " + vyosDHCP}}
}

// Kea is asked itself, on its control socket, with the guest's clock after
// its answer. VyOS's own leases command fails for some seconds after a host
// gives its address back, on a lease state it does not know.
var vyosDHCPLeases = []string{"ssh_qemu", `echo '{"command":"lease4-get-all"}' | sudo socat - UNIX-CONNECT:/run/kea/dhcp4-ctrl-socket; echo; date +%s`}

// DHCPLeases reads the leases from Kea, which does not run, and is not
// asked, with no pool.
func (d *VyOSRouterDriver) DHCPLeases(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := vyosRetrieveConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	networks, _ := cfgChild(cfg, append(strings.Fields(vyosDHCP), "shared-network-name")...)
	if len(networks) == 0 {
		return capabilities.Rows{}, nil
	}
	out, err := executor.ExecAndGet(namespace, pod, vyosDHCPLeases)
	if err != nil {
		return nil, fmt.Errorf("the DHCP leases could not be read: %s", strings.TrimSpace(string(out)))
	}
	return vyosDHCPLeaseRows(networks, out)
}

// Kea's lease states: the ones a host holds, or refused as taken by another.
// A lease given back or run out stays in its list for a while and is no row.
const keaLeaseActive, keaLeaseDeclined = 0, 1

// vyosDHCPLeaseRows turns Kea's leases into rows, each under the subnet its
// number belongs to in the config, with what is left of it by the guest's
// clock.
func vyosDHCPLeaseRows(networks map[string]interface{}, raw []byte) (capabilities.Rows, error) {
	text := strings.TrimSpace(string(raw))
	cut := strings.LastIndex(text, "\n")
	if cut < 0 {
		return nil, fmt.Errorf("the DHCP leases could not be read: %s", text)
	}
	now, err := strconv.ParseInt(strings.TrimSpace(text[cut+1:]), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("the DHCP leases could not be read: %s", text)
	}
	var answer struct {
		Arguments struct {
			Leases []struct {
				IP       string `json:"ip-address"`
				MAC      string `json:"hw-address"`
				Hostname string `json:"hostname"`
				State    int    `json:"state"`
				SubnetID int64  `json:"subnet-id"`
				Renewed  int64  `json:"cltt"`
				Lifetime int64  `json:"valid-lft"`
			} `json:"leases"`
		} `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(text[:cut]), &answer); err != nil {
		return nil, err
	}
	subnets := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(networks)) {
		network, _ := networks[name].(map[string]interface{})
		held, _ := cfgChild(network, "subnet")
		for subnet, v := range held {
			if id, ok := cfgLeaf(v.(map[string]interface{}), "subnet-id"); ok {
				subnets[id] = subnet
			}
		}
	}
	rows := capabilities.Rows{}
	for _, l := range answer.Arguments.Leases {
		state, left := "active", l.Renewed+l.Lifetime-now
		switch {
		case l.State == keaLeaseDeclined:
			state = "declined"
		case l.State != keaLeaseActive:
			continue
		case left <= 0:
			state, left = "expired", 0
		}
		rows = append(rows, capabilities.DHCPLeaseRow(l.IP, l.MAC, strings.TrimSuffix(l.Hostname, "."), subnets[strconv.FormatInt(l.SubnetID, 10)], state, strconv.FormatInt(left, 10)))
	}
	capabilities.SortDHCPLeases(rows)
	return rows, nil
}

// ─── DNS server ──────────────────────────────────────────────────────────────
// The forwarder answers the names of the hosts file, where the static ones
// and those of the DHCP leases are, and asks upstream for the rest.

const vyosDNS = "service dns forwarding"

const vyosDNSHost = "system static-host-mapping host-name "

// DNSSetServer writes the forwarder whole. VyOS wants the networks it
// answers named, so with none it answers every one.
func (VyOSRouterDriver) DNSSetServer(s capabilities.DNSServer) [][]string {
	cmds := [][]string{{"delete " + vyosDNS}}
	for _, a := range s.Addresses {
		cmds = append(cmds, []string{"set " + vyosDNS + " listen-address " + a})
	}
	allow := s.AllowFrom
	if len(allow) == 0 {
		allow = []string{"0.0.0.0/0", "::/0"}
	}
	for _, n := range allow {
		cmds = append(cmds, []string{"set " + vyosDNS + " allow-from " + n})
	}
	for _, u := range s.Upstream {
		cmds = append(cmds, []string{"set " + vyosDNS + " name-server " + u})
	}
	return cmds
}

func (VyOSRouterDriver) DNSRemoveServer() [][]string {
	return [][]string{{"delete " + vyosDNS}}
}

func (VyOSRouterDriver) DNSAddHost(name string, addresses []string) [][]string {
	cmds := [][]string{{"delete " + vyosDNSHost + name}}
	for _, a := range addresses {
		cmds = append(cmds, []string{"set " + vyosDNSHost + name + " inet " + a})
	}
	return cmds
}

func (VyOSRouterDriver) DNSRemoveHost(name string) [][]string {
	return [][]string{{"delete " + vyosDNSHost + name}}
}

// ─── NAT64 ───────────────────────────────────────────────────────────────────
// VyOS carries its own translator (Jool): one source rule, the prefix on the
// IPv6 side, the pool on the IPv4 one with the port range Jool wants, kept
// clear of the kernel's ephemeral range as VyOS checks.

func (VyOSRouterDriver) NAT64Enable(prefix, pool string) [][]string {
	return [][]string{
		{"set nat64 source rule 1 source prefix " + prefix},
		{"set nat64 source rule 1 translation pool 1 address " + pool},
		{"set nat64 source rule 1 translation pool 1 port 1024-32767"},
	}
}

func (VyOSRouterDriver) NAT64Disable() [][]string {
	return [][]string{{"delete nat64"}}
}

// ─── Firewall ────────────────────────────────────────────────────────────────
// Rules live in VyOS's own forward, input and output chains under their
// numbers. KubeNDT reaches the guest outside its network, so no rule or
// policy here can lock it out and nothing needs to be kept open for it.

var _ capabilities.FirewallCapable = (*VyOSRouterDriver)(nil)
var _ capabilities.FirewallRuleInspector = (*VyOSRouterDriver)(nil)

func vyosFirewall(v6 bool) string {
	if v6 {
		return "firewall ipv6 "
	}
	return "firewall ipv4 "
}

func vyosFirewallRulePath(v6 bool, chain string, number int) string {
	return vyosFirewall(v6) + chain + " filter rule " + strconv.Itoa(number)
}

// AddFirewallRule deletes the rule first, since a set on VyOS adds to what
// a rule already matches instead of replacing it.
func (VyOSRouterDriver) AddFirewallRule(r capabilities.FirewallRule) [][]string {
	p := vyosFirewallRulePath(r.V6, r.Chain, r.Number)
	cmds := [][]string{{"delete " + p}}
	set := func(rest string) { cmds = append(cmds, []string{"set " + p + " " + rest}) }
	set("action " + r.Action)
	if r.InIface != "" {
		set("inbound-interface name " + r.InIface)
	}
	if r.OutIface != "" {
		set("outbound-interface name " + r.OutIface)
	}
	if r.Source != "" {
		set("source address " + r.Source)
	}
	if r.Destination != "" {
		set("destination address " + r.Destination)
	}
	if proto := r.Protocol; proto != "" {
		if proto == "icmp" && r.V6 {
			proto = "ipv6-icmp"
		}
		set("protocol " + proto)
	}
	if r.DstPort != 0 {
		set("destination port " + strconv.Itoa(r.DstPort))
	}
	for _, s := range r.States {
		set("state " + s)
	}
	return cmds
}

func (VyOSRouterDriver) RemoveFirewallRule(v6 bool, chain string, number int) [][]string {
	return [][]string{{"delete " + vyosFirewallRulePath(v6, chain, number)}}
}

func (VyOSRouterDriver) SetFirewallPolicy(v6 bool, chain, policy string) [][]string {
	return [][]string{{"set " + vyosFirewall(v6) + chain + " filter default-action " + policy}}
}

// FirewallRules reads the counters from the guest's nftables, where VyOS
// renders its firewall. A commit of the firewall writes the chains anew, so
// they count from the last one.
func (VyOSRouterDriver) FirewallRules(namespace, pod string) (capabilities.Rows, error) {
	out, err := executor.ExecAndGet(namespace, pod, []string{"ssh_qemu", "sudo", "nft", "list", "ruleset"})
	if err != nil {
		return nil, fmt.Errorf("nft list ruleset: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseVyOSFirewall(string(out)), nil
}

var (
	vyosNFTTableRe = regexp.MustCompile(`^table (ip6?) vyos_filter \{`)
	vyosNFTChainRe = regexp.MustCompile(`^chain (\S+) \{`)
	vyosNFTRuleRe  = regexp.MustCompile(`^(.*?)\s*counter packets (\d+) bytes (\d+)\s*(.*?)(?:\s+comment "([^"]*)")?$`)
	vyosNFTBaseRe  = regexp.MustCompile(`^VYOS_(?:IPV6_)?(FORWARD|INPUT|OUTPUT)_filter$`)
	vyosNFTNumRe   = regexp.MustCompile(`-(\d+)$`)
)

// parseVyOSFirewall turns the vyos_filter tables of `nft list ruleset` into
// rows: per family and chain the policy, then the rules as they are
// evaluated. A rule's number comes from the comment VyOS gives it.
func parseVyOSFirewall(text string) capabilities.Rows {
	policies, rules := map[string]capabilities.Rows{}, map[string]capabilities.Rows{}
	family, chain := "", ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if m := vyosNFTTableRe.FindStringSubmatch(line); m != nil {
			family = "4"
			if m[1] == "ip6" {
				family = "6"
			}
			continue
		}
		if strings.HasPrefix(line, "table ") {
			family = ""
			continue
		}
		if family == "" {
			continue
		}
		// A block ends alone on its line; what follows a chain may be a set.
		if line == "}" {
			chain = ""
			continue
		}
		if m := vyosNFTChainRe.FindStringSubmatch(line); m != nil {
			chain = ""
			if b := vyosNFTBaseRe.FindStringSubmatch(m[1]); b != nil {
				chain = strings.ToLower(b[1])
			}
			continue
		}
		m := vyosNFTRuleRe.FindStringSubmatch(line)
		if chain == "" || m == nil {
			continue
		}
		key := family + " " + chain
		match, action, comment := strings.ReplaceAll(m[1], `"`, ""), m[4], m[5]
		row := map[string]string{"family": family, "chain": chain, "rule": "", "match": match, "action": action, "packets": m[2], "bytes": m[3]}
		if strings.Contains(comment, "default-action") {
			row["rule"] = "policy"
			policies[key] = append(policies[key], row)
			continue
		}
		if n := vyosNFTNumRe.FindStringSubmatch(comment); n != nil {
			row["rule"] = n[1]
		}
		rules[key] = append(rules[key], row)
	}
	var rows capabilities.Rows
	for _, f := range []string{"4", "6"} {
		for _, name := range []string{"forward", "input", "output"} {
			rows = append(append(rows, policies[f+" "+name]...), rules[f+" "+name]...)
		}
	}
	return rows
}

// ─── BGP ─────────────────────────────────────────────────────────────────────
// One process under `protocols bgp`; VyOS leaves ebgp-requires-policy off
// unless asked, so nothing to clear there.

func vyosBGPFamily(v6 bool) string {
	if v6 {
		return "protocols bgp address-family ipv6-unicast "
	}
	return "protocols bgp address-family ipv4-unicast "
}

// VyOS names the v6 OSPF and RIP ospfv3 and ripng on the redistribute node.
func vyosBGPSource(source string, v6 bool) string {
	if v6 {
		switch source {
		case "ospf":
			return "ospfv3"
		case "rip":
			return "ripng"
		}
	}
	return source
}

// vyosOption is the line that sets a node, or the one that deletes it when
// it was not given. A delete of a node that is not there is no error.
func vyosOption(given bool, path, value string) []string {
	if !given {
		return []string{"delete " + path}
	}
	if value == "" {
		return []string{"set " + path}
	}
	return []string{"set " + path + " " + value}
}

func (VyOSRouterDriver) BGPSetRouter(as int, routerID string) [][]string {
	return [][]string{
		{fmt.Sprintf("set protocols bgp system-as %d", as)},
		vyosOption(routerID != "", "protocols bgp parameters router-id", routerID),
	}
}

func (VyOSRouterDriver) BGPRemoveRouter() [][]string {
	return [][]string{{"delete protocols bgp"}}
}

func (VyOSRouterDriver) BGPSetTimers(keepalive, holdtime int) [][]string {
	return [][]string{
		{fmt.Sprintf("set protocols bgp timers keepalive %d", keepalive)},
		{fmt.Sprintf("set protocols bgp timers holdtime %d", holdtime)},
	}
}

func (VyOSRouterDriver) BGPRemoveTimers() [][]string {
	return [][]string{{"delete protocols bgp timers"}}
}

func vyosNeighborFamily(neighbor string, v6 bool) string {
	if v6 {
		return "protocols bgp neighbor " + neighbor + " address-family ipv6-unicast"
	}
	return "protocols bgp neighbor " + neighbor + " address-family ipv4-unicast"
}

// The options not given are deleted, so a second add replaces the first.
func (VyOSRouterDriver) BGPAddNeighbor(n capabilities.BGPNeighbor) [][]string {
	x := "protocols bgp neighbor " + n.Address
	af := vyosNeighborFamily(n.Address, n.V6)
	cmds := [][]string{
		{fmt.Sprintf("set %s remote-as %d", x, n.RemoteAS)},
		vyosOption(n.UpdateSource != "", x+" update-source", n.UpdateSource),
		vyosOption(n.Multihop > 0, x+" ebgp-multihop", fmt.Sprint(n.Multihop)),
		vyosOption(n.Password != "", x+" password", n.Password),
		{"set " + af},
		vyosOption(n.NextHopSelf, af+" nexthop-self", ""),
		vyosOption(n.RouteReflectorClient, af+" route-reflector-client", ""),
		vyosOption(n.DefaultOriginate, af+" default-originate", ""),
	}
	if !n.BFD {
		return append(cmds, []string{"delete " + x + " bfd"})
	}
	return append(cmds, vyosBFD(x, n.BFDProfile)...)
}

func vyosPrefixList(v6 bool) string {
	if v6 {
		return "policy prefix-list6 "
	}
	return "policy prefix-list "
}

// The neighbour takes its policies with it, VyOS would leave the route-maps
// and their prefix lists.
func (VyOSRouterDriver) BGPRemoveNeighbor(neighbor string) [][]string {
	in, out := capabilities.BGPRouteMap(neighbor, false), capabilities.BGPRouteMap(neighbor, true)
	list := "delete " + vyosPrefixList(capabilities.IsIPv6(neighbor))
	return [][]string{
		{"delete protocols bgp neighbor " + neighbor},
		{"delete policy route-map " + in},
		{"delete policy route-map " + out},
		{list + in},
		{list + out},
	}
}

func vyosDirection(export bool) string {
	if export {
		return "export"
	}
	return "import"
}

// The route-map is written anew, since a set merges into what a rule held:
// deleted and set in one commit, the binding never sees it missing. So is
// the prefix list its rule matches when the policy filters.
func (VyOSRouterDriver) BGPSetPolicy(p capabilities.BGPPolicy) [][]string {
	name := p.RouteMap()
	rule := "set policy route-map " + name + " rule 10 "
	list := vyosPrefixList(p.V6) + name
	cmds := [][]string{{"delete policy route-map " + name}, {"delete " + list}}
	rules := p.PrefixRules()
	for i, r := range rules {
		entry := fmt.Sprintf("set %s rule %d ", list, (i+1)*5)
		action := "deny"
		if r.Permit {
			action = "permit"
		}
		cmds = append(cmds, []string{entry + "action " + action}, []string{entry + "prefix " + r.Prefix})
		if r.Le > 0 {
			cmds = append(cmds, []string{fmt.Sprintf("%sle %d", entry, r.Le)})
		}
	}
	cmds = append(cmds, []string{rule + "action permit"})
	if len(rules) > 0 {
		family := "ip"
		if p.V6 {
			family = "ipv6"
		}
		cmds = append(cmds, []string{rule + "match " + family + " address prefix-list " + name})
	}
	if p.LocalPreference != nil {
		cmds = append(cmds, []string{fmt.Sprintf("%sset local-preference %d", rule, *p.LocalPreference)})
	}
	if len(p.Prepend) > 0 {
		cmds = append(cmds, []string{fmt.Sprintf("%sset as-path prepend %q", rule, capabilities.ASPath(p.Prepend))})
	}
	if p.MED != nil {
		cmds = append(cmds, []string{fmt.Sprintf("%sset metric %d", rule, *p.MED)})
	}
	return append(cmds, []string{fmt.Sprintf("set %s route-map %s %s", vyosNeighborFamily(p.Neighbor, p.V6), vyosDirection(p.Export), name)})
}

func (VyOSRouterDriver) BGPRemovePolicy(neighbor string, export, v6 bool) [][]string {
	name := capabilities.BGPRouteMap(neighbor, export)
	return [][]string{
		{fmt.Sprintf("delete %s route-map %s", vyosNeighborFamily(neighbor, v6), vyosDirection(export))},
		{"delete policy route-map " + name},
		{"delete " + vyosPrefixList(v6) + name},
	}
}

func (VyOSRouterDriver) BGPAddNetwork(network string, v6 bool) [][]string {
	return [][]string{{"set " + vyosBGPFamily(v6) + "network " + network}}
}

func (VyOSRouterDriver) BGPRemoveNetwork(network string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosBGPFamily(v6) + "network " + network}}
}

func (VyOSRouterDriver) BGPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	return vyosRedistribute(vyosBGPFamily(v6)+"redistribute "+vyosBGPSource(r.Source, v6), r, true)
}

func (VyOSRouterDriver) BGPAddAggregate(prefix string, summaryOnly, v6 bool) [][]string {
	node := vyosBGPFamily(v6) + "aggregate-address " + prefix
	cmds := [][]string{{"delete " + node}, {"set " + node}}
	if summaryOnly {
		cmds = append(cmds, []string{"set " + node + " summary-only"})
	}
	return cmds
}

func (VyOSRouterDriver) BGPRemoveAggregate(prefix string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosBGPFamily(v6) + "aggregate-address " + prefix}}
}

func (VyOSRouterDriver) BGPRemoveRedistribute(source string, v6 bool) [][]string {
	return [][]string{{"delete " + vyosBGPFamily(v6) + "redistribute " + vyosBGPSource(source, v6)}}
}

// ─── MPLS on the links ───────────────────────────────────────────────────────
// A link takes labelled packets only when `protocols mpls interface` names
// it, a list of its own that LDP and segment routing both lean on: LDP's
// interfaces, and every link while segment routing runs. What an action
// leaves of that list is read from the guest, in the same commit.

func vyosTouchesMPLS(a types.ActionEntry) bool {
	switch a.Type {
	case "ldp_remove_router", "ldp_remove_interface", "isis_remove_router",
		"isis_set_segment_routing", "isis_remove_segment_routing", "isis_set_node_index", "isis_remove_node_index":
		return true
	}
	return false
}

var vyosLinkRe = regexp.MustCompile(`^eth[1-9]\d*$`)

// vyosLinks is the guest's links, eth0 being the cluster's.
func vyosLinks(cfg map[string]interface{}) []string {
	held, _ := cfgChild(cfg, "interfaces", "ethernet")
	var links []string
	for name := range held {
		if vyosLinkRe.MatchString(name) {
			links = append(links, name)
		}
	}
	sort.Slice(links, func(i, j int) bool {
		a, _ := strconv.Atoi(links[i][3:])
		b, _ := strconv.Atoi(links[j][3:])
		return a < b
	})
	return links
}

func vyosLDPInterfaces(cfg map[string]interface{}) []string {
	held, _ := cfgChild(cfg, "protocols", "mpls", "ldp", "interface")
	return slices.Sorted(maps.Keys(held))
}

// VyOS runs segment routing with the first thing set under its node, a
// block or an index.
func vyosSegmentRoutingOn(cfg map[string]interface{}) bool {
	_, on := cfgChild(cfg, strings.Fields(vyosSR)...)
	return on
}

// vyosMPLSLines brings the list to the interfaces LDP keeps and, with
// segment routing staying, every link. With none left and no LDP the whole
// node goes, which also empties the kernel's table. LDP that stays with no
// interface is VyOS's own to refuse.
func vyosMPLSLines(cfg map[string]interface{}, ldp []string, ldpStays, segmentRouting bool) [][]string {
	want := slices.Clone(ldp)
	if segmentRouting {
		for _, link := range vyosLinks(cfg) {
			if !slices.Contains(want, link) {
				want = append(want, link)
			}
		}
	}
	if len(want) == 0 && !ldpStays {
		if _, has := cfgChild(cfg, "protocols", "mpls"); has {
			return [][]string{{"delete protocols mpls"}}
		}
		return nil
	}
	held := cfgLeaves(cfg, "protocols", "mpls", "interface")
	var lines [][]string
	for _, name := range held {
		if !slices.Contains(want, name) {
			lines = append(lines, []string{"delete protocols mpls interface " + name})
		}
	}
	for _, name := range want {
		if !slices.Contains(held, name) {
			lines = append(lines, []string{"set protocols mpls interface " + name})
		}
	}
	return lines
}

// vyosMPLSLeftovers is what each of those actions leaves to do, from the
// guest's config before it.
func vyosMPLSLeftovers(cfg map[string]interface{}, a types.ActionEntry) [][]string {
	ldp, on := vyosLDPInterfaces(cfg), vyosSegmentRoutingOn(cfg)
	_, ldpOn := cfgChild(cfg, "protocols", "mpls", "ldp")
	switch a.Type {
	case "ldp_remove_router":
		return vyosMPLSLines(cfg, nil, false, on)
	case "ldp_remove_interface":
		return vyosMPLSLines(cfg, slices.DeleteFunc(ldp, func(name string) bool { return name == a.Iface }), ldpOn, on)
	case "isis_set_segment_routing", "isis_set_node_index":
		return vyosMPLSLines(cfg, ldp, ldpOn, true)
	case "isis_remove_segment_routing", "isis_remove_router":
		if !on {
			return nil
		}
		return vyosMPLSLines(cfg, ldp, ldpOn, false)
	case "isis_remove_node_index":
		// The last index of a router with no block set is all its segment
		// routing: the node goes with it, and MPLS off the links.
		prefix, err := capabilities.SRPrefix(a)
		node, _ := cfgChild(cfg, strings.Fields(vyosSR)...)
		prefixes, _ := node["prefix"].(map[string]interface{})
		if _, held := prefixes[prefix]; err != nil || !held || len(prefixes) > 1 || len(node) > 1 {
			return nil
		}
		return append([][]string{{"delete " + vyosSR}}, vyosMPLSLines(cfg, ldp, ldpOn, false)...)
	}
	return nil
}

// ─── LDP ─────────────────────────────────────────────────────────────────────
// VyOS commits LDP only with an id and an interface together, so
// ldp_set_router and the first ldp_add_interface go in one configure, and
// the last interface leaves by stopping LDP. A removal leaves MPLS on the
// links to vyosMPLSLeftovers.

func (VyOSRouterDriver) LDPSetRouter(routerID string) [][]string {
	return [][]string{
		{"set protocols mpls ldp router-id " + routerID},
		{"set protocols mpls ldp discovery transport-ipv4-address " + routerID},
	}
}

func (VyOSRouterDriver) LDPRemoveRouter() [][]string {
	return [][]string{{"delete protocols mpls ldp"}}
}

func (VyOSRouterDriver) LDPAddInterface(iface string) [][]string {
	return [][]string{
		{"set protocols mpls interface " + iface},
		{"set protocols mpls ldp interface " + iface},
	}
}

func (VyOSRouterDriver) LDPRemoveInterface(iface string) [][]string {
	return [][]string{{"delete protocols mpls ldp interface " + iface}}
}

// ─── Segment routing ─────────────────────────────────────────────────────────
// The guest's zebra gives the kernel a label once, so MPLS is on the links
// by the commit that turns segment routing on, which vyosMPLSLeftovers sees
// to: VyOS writes MPLS ahead of IS-IS in a commit.

const vyosSR = "protocols isis segment-routing"

func (VyOSRouterDriver) ISISSetSegmentRouting(first, last int) [][]string {
	return [][]string{
		{fmt.Sprintf("set %s global-block low-label-value %d", vyosSR, first)},
		{fmt.Sprintf("set %s global-block high-label-value %d", vyosSR, last)},
	}
}

func (VyOSRouterDriver) ISISRemoveSegmentRouting() [][]string {
	return [][]string{{"delete " + vyosSR}}
}

func (VyOSRouterDriver) ISISSetNodeIndex(prefix string, index int) [][]string {
	return [][]string{{fmt.Sprintf("set %s prefix %s index value %d", vyosSR, prefix, index)}}
}

func (VyOSRouterDriver) ISISRemoveNodeIndex(prefix string) [][]string {
	return [][]string{{"delete " + vyosSR + " prefix " + prefix}}
}

func (d VyOSRouterDriver) SRNodes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRSRNodes(d, namespace, pod)
}

// ─── IS-IS ───────────────────────────────────────────────────────────────────
// One process under `protocols isis`. An interface joins for both families,
// VyOS has no per-family switch, so `family` is accepted and ignored. A level
// not given is deleted, so a second set or add replaces the first.
// VyOS commits the process only with a NET and an interface together, so
// isis_set_router and the first isis_add_interface go in one configure
// (one batch), and the last interface leaves by stopping IS-IS.

// The circuit type says level-2-only where the process level says level-2.
func vyosISISCircuitType(level string) string {
	if level == "level-2" {
		return "level-2-only"
	}
	return level
}

func vyosISISFamily(v6 bool) string {
	if v6 {
		return "ipv6"
	}
	return "ipv4"
}

// VyOS refuses an interface whose MTU is under the LSP MTU (1497 by
// default) and the cross-worker links are 1450, so the LSP MTU is the one
// that fits any link of 1280 or more, as on FRR.
func (VyOSRouterDriver) ISISSetRouter(net, level string) [][]string {
	return [][]string{
		{"set protocols isis net " + net},
		{fmt.Sprintf("set protocols isis lsp-mtu %d", capabilities.ISISLSPMTU)},
		vyosOption(level != "", "protocols isis level", level),
	}
}

func (VyOSRouterDriver) ISISRemoveRouter() [][]string {
	return [][]string{{"delete protocols isis"}}
}

func (VyOSRouterDriver) ISISAddInterface(iface, level string, v4, v6 bool) [][]string {
	return [][]string{
		{"set protocols isis interface " + iface},
		vyosOption(level != "", "protocols isis interface "+iface+" circuit-type", vyosISISCircuitType(level)),
	}
}

func (VyOSRouterDriver) ISISRemoveInterface(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface}}
}

func (VyOSRouterDriver) ISISPassiveInterface(iface string) [][]string {
	return [][]string{{"set protocols isis interface " + iface + " passive"}}
}

func (VyOSRouterDriver) ISISRemovePassiveInterface(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface + " passive"}}
}

func (VyOSRouterDriver) ISISSetMetric(iface string, metric int) [][]string {
	return [][]string{{fmt.Sprintf("set protocols isis interface %s metric %d", iface, metric)}}
}

func (VyOSRouterDriver) ISISRemoveMetric(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface + " metric"}}
}

func (VyOSRouterDriver) ISISSetNetworkType(iface, networkType string) [][]string {
	return [][]string{{"set protocols isis interface " + iface + " network " + networkType}}
}

func (VyOSRouterDriver) ISISRemoveNetworkType(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface + " network"}}
}

// Under IS-IS VyOS names the v6 OSPF and RIP ospf6 and ripng, as FRR does,
// not the ospfv3 it uses under BGP and RIPng.
func vyosISISSource(source string, v6 bool) string {
	if v6 {
		switch source {
		case "ospf":
			return "ospf6"
		case "rip":
			return "ripng"
		}
	}
	return source
}

// Written anew at the level, not at the source, which the other level may
// share. Without the lab's map: isisd has no match by interface, the map
// would leave every route out.
func (VyOSRouterDriver) ISISRedistribute(r capabilities.Redistribution, level string, v6 bool) [][]string {
	return vyosRedistribute("protocols isis redistribute "+vyosISISFamily(v6)+" "+vyosISISSource(r.Source, v6)+" "+level, r, false)
}

// The whole source node goes: a redistribute left without its level fails
// the commit.
func (VyOSRouterDriver) ISISRemoveRedistribute(source, level string, v6 bool) [][]string {
	return [][]string{{"delete protocols isis redistribute " + vyosISISFamily(v6) + " " + vyosISISSource(source, v6)}}
}

func (VyOSRouterDriver) ISISOriginateDefault(level string, v6 bool) [][]string {
	return [][]string{{"set protocols isis default-information originate " + vyosISISFamily(v6) + " " + level + " always"}}
}

func (VyOSRouterDriver) ISISRemoveOriginateDefault(level string, v6 bool) [][]string {
	return [][]string{{"delete protocols isis default-information originate " + vyosISISFamily(v6) + " " + level}}
}

func (VyOSRouterDriver) ISISSetOverloadBit() [][]string {
	return [][]string{{"set protocols isis set-overload-bit"}}
}

func (VyOSRouterDriver) ISISRemoveOverloadBit() [][]string {
	return [][]string{{"delete protocols isis set-overload-bit"}}
}

func (VyOSRouterDriver) ISISSetTimers(iface string, hello, multiplier int) [][]string {
	x := "protocols isis interface " + iface
	return [][]string{{fmt.Sprintf("set %s hello-interval %d", x, hello)}, {fmt.Sprintf("set %s hello-multiplier %d", x, multiplier)}}
}

func (VyOSRouterDriver) ISISRemoveTimers(iface string) [][]string {
	x := "protocols isis interface " + iface
	return [][]string{{"delete " + x + " hello-interval"}, {"delete " + x + " hello-multiplier"}}
}

// vyosISISPassword writes a password node anew: it holds a key per kind, and
// a set alone would leave the plain one next to the md5.
func vyosISISPassword(node, authType, key string) [][]string {
	kind := "plaintext-password"
	if authType == "md5" {
		kind = "md5"
	}
	return [][]string{{"delete " + node}, {"set " + node + " " + kind + " " + key}}
}

func (VyOSRouterDriver) ISISSetAuthentication(iface, authType, key string) [][]string {
	return vyosISISPassword("protocols isis interface "+iface+" password", authType, key)
}

func (VyOSRouterDriver) ISISRemoveAuthentication(iface string) [][]string {
	return [][]string{{"delete protocols isis interface " + iface + " password"}}
}

func (VyOSRouterDriver) ISISSetAreaAuthentication(level, authType, key string) [][]string {
	return vyosISISPassword("protocols isis "+capabilities.ISISAreaPassword(level), authType, key)
}

func (VyOSRouterDriver) ISISRemoveAreaAuthentication(level string) [][]string {
	return [][]string{{"delete protocols isis " + capabilities.ISISAreaPassword(level)}}
}

// ─── OSPF ────────────────────────────────────────────────────────────────────

// vyosOpaque has OSPF take opaque LSAs, which it does not on its own: a
// neighbour that sends them, a freeRtr its host name, would never get past
// the exchange. It goes with what joins OSPF.
const vyosOpaque = "set protocols ospf capability opaque"

func (VyOSRouterDriver) OSPFAddNetwork(network, area string) [][]string {
	return [][]string{{vyosOpaque}, {"set protocols ospf area " + area + " network " + network}}
}

func (VyOSRouterDriver) OSPFRemoveNetwork(network, area string) [][]string {
	return [][]string{{"delete protocols ospf area " + area + " network " + network}}
}

// By interface the area is the interface's own. VyOS refuses the commit
// while a network statement stands, as it refuses a network statement after.
func (VyOSRouterDriver) OSPFAddInterface(iface, area string) [][]string {
	return [][]string{{vyosOpaque}, {"set protocols ospf interface " + iface + " area " + area}}
}

func (VyOSRouterDriver) OSPFRemoveInterface(iface, area string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " area"}}
}

// The node is written anew: a "passive disable" left by ospf_no_passive
// would stay under a plain set and keep the interface active.
func (VyOSRouterDriver) OSPFPassiveInterface(iface string) [][]string {
	return vyosAnew("protocols ospf interface "+iface+" passive", 0)
}

func (VyOSRouterDriver) OSPFRemovePassiveInterface(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " passive"}}
}

func (VyOSRouterDriver) OSPFSetRouterID(routerID string) [][]string {
	return [][]string{{"set protocols ospf parameters router-id " + routerID}}
}

func (VyOSRouterDriver) OSPFRemoveRouterID() [][]string {
	return [][]string{{"delete protocols ospf parameters router-id"}}
}

func (VyOSRouterDriver) OSPFPassiveDefault() [][]string {
	return [][]string{{"set protocols ospf passive-interface default"}}
}

func (VyOSRouterDriver) OSPFRemovePassiveDefault() [][]string {
	return [][]string{{"delete protocols ospf passive-interface default"}}
}

// OSPFNoPassive enables OSPF on a specific interface when passive-interface
// default is active. Uses "passive disable" per interface to override
// the global default without affecting other interfaces.
func (VyOSRouterDriver) OSPFNoPassive(iface string) [][]string {
	return [][]string{{"set protocols ospf interface " + iface + " passive disable"}}
}

// OSPFRemoveNoPassive lets the global passive default control the interface again.
func (VyOSRouterDriver) OSPFRemoveNoPassive(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " passive disable"}}
}

func (VyOSRouterDriver) OSPFOriginateDefault() [][]string {
	return [][]string{{"set protocols ospf default-information originate always"}}
}

func (VyOSRouterDriver) OSPFRemoveOriginateDefault() [][]string {
	return [][]string{{"delete protocols ospf default-information originate"}}
}

func (VyOSRouterDriver) OSPFMTUIgnore(iface string) [][]string {
	return [][]string{{"set protocols ospf interface " + iface + " mtu-ignore"}}
}

func (VyOSRouterDriver) OSPFRemoveMTUIgnore(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " mtu-ignore"}}
}

// vyosLabMap is the route-map a redistribution of connected, static or
// kernel routes goes through. The pod's own network and the default route
// through it are routes like any other to VyOS: the map leaves out what
// leaves by eth0.
const vyosLabMap = "kubendt-lab"

var vyosLabMapLines = [][]string{
	{"set policy route-map " + vyosLabMap + " rule 10 action deny"},
	{"set policy route-map " + vyosLabMap + " rule 10 match interface eth0"},
	{"set policy route-map " + vyosLabMap + " rule 20 action permit"},
}

// vyosRedistribute writes a redistribute node anew, so a metric left out of
// a second call goes: a set would merge into the node. The router's own
// routes go through the lab's map when filtered.
func vyosRedistribute(node string, r capabilities.Redistribution, filtered bool) [][]string {
	cmds := [][]string{{"delete " + node}, {"set " + node}}
	if r.Metric != nil {
		cmds = append(cmds, []string{fmt.Sprintf("set %s metric %d", node, *r.Metric)})
	}
	if r.MetricType != 0 {
		cmds = append(cmds, []string{fmt.Sprintf("set %s metric-type %d", node, r.MetricType)})
	}
	if filtered && (r.Source == "connected" || r.Source == "static" || r.Source == "kernel") {
		cmds = append(append(cmds, vyosLabMapLines...), []string{"set " + node + " route-map " + vyosLabMap})
	}
	return cmds
}

func (VyOSRouterDriver) OSPFRedistribute(r capabilities.Redistribution) [][]string {
	return vyosRedistribute("protocols ospf redistribute "+r.Source, r, true)
}

func (VyOSRouterDriver) OSPFRemoveRedistribute(source string) [][]string {
	return [][]string{{"delete protocols ospf redistribute " + source}}
}

func (VyOSRouterDriver) OSPFSetCost(iface string, cost int) [][]string {
	return [][]string{{fmt.Sprintf("set protocols ospf interface %s cost %d", iface, cost)}}
}

func (VyOSRouterDriver) OSPFRemoveCost(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " cost"}}
}

func (VyOSRouterDriver) OSPFSetPriority(iface string, priority int) [][]string {
	return [][]string{{fmt.Sprintf("set protocols ospf interface %s priority %d", iface, priority)}}
}

func (VyOSRouterDriver) OSPFRemovePriority(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " priority"}}
}

func (VyOSRouterDriver) OSPFSetTimers(iface string, hello, dead int) [][]string {
	return [][]string{
		{fmt.Sprintf("set protocols ospf interface %s hello-interval %d", iface, hello)},
		{fmt.Sprintf("set protocols ospf interface %s dead-interval %d", iface, dead)},
	}
}

func (VyOSRouterDriver) OSPFRemoveTimers(iface string) [][]string {
	return [][]string{
		{"delete protocols ospf interface " + iface + " hello-interval"},
		{"delete protocols ospf interface " + iface + " dead-interval"},
	}
}

func (VyOSRouterDriver) OSPFSetNetworkType(iface, networkType string) [][]string {
	return [][]string{{"set protocols ospf interface " + iface + " network " + networkType}}
}

func (VyOSRouterDriver) OSPFRemoveNetworkType(iface string) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " network"}}
}

// vyosAreaType maps the Cisco names to VyOS's: totally means no-summary.
func vyosAreaType(areaType string) string {
	switch areaType {
	case "totally-stub":
		return "stub no-summary"
	case "totally-nssa":
		return "nssa no-summary"
	default:
		return areaType
	}
}

func (VyOSRouterDriver) OSPFSetAreaType(area, areaType string) [][]string {
	return vyosSetAreaType("ospf", area, areaType)
}

func (VyOSRouterDriver) OSPFRemoveAreaType(area, areaType string) [][]string {
	return [][]string{{"delete protocols ospf area " + area + " area-type"}}
}

func (VyOSRouterDriver) OSPFAddAreaRange(area, cidr string) [][]string {
	return [][]string{{"set protocols ospf area " + area + " range " + cidr}}
}

func (VyOSRouterDriver) OSPFRemoveAreaRange(area, cidr string) [][]string {
	return [][]string{{"delete protocols ospf area " + area + " range " + cidr}}
}

func (VyOSRouterDriver) OSPFSetAuthentication(iface, authType, key string, keyID int) [][]string {
	if authType == "md5" {
		return [][]string{{fmt.Sprintf("set protocols ospf interface %s authentication md5 key-id %d md5-key %s", iface, keyID, key)}}
	}
	return [][]string{{"set protocols ospf interface " + iface + " authentication plaintext-password " + key}}
}

func (VyOSRouterDriver) OSPFRemoveAuthentication(iface, authType string, keyID int) [][]string {
	return [][]string{{"delete protocols ospf interface " + iface + " authentication"}}
}

// ─── EffectiveInterfaceInspector ─────────────────────────────────────────────

// vyosConfigCache collapses the bursts of /retrieve calls the poller and the
// UI issue for the same pod (interfaces, states and NAT all read the same
// config snapshot). TTL is far below the poller period, so post-commit
// staleness is invisible in practice.
const vyosConfigTTL = 2 * time.Second

type vyosConfigEntry struct {
	cfg map[string]interface{}
	at  time.Time
}

var (
	vyosConfigMu       sync.Mutex
	vyosConfigCache    = map[string]vyosConfigEntry{}
	vyosConfigInflight = map[string]chan struct{}{}
)

// vyosRetrieveConfig fetches the guest's full config as JSON (POST /retrieve
// via the vyos_api wrapper), cached briefly per pod. Errors are never cached.
// Concurrent misses are deduplicated via the inflight gate: the poller fires
// the states and NAT reads in parallel, which would otherwise cost two
// identical kubectl execs per poll.
func vyosRetrieveConfig(namespace, podName string) (map[string]interface{}, error) {
	key := namespace + "/" + podName

	for {
		vyosConfigMu.Lock()
		if e, ok := vyosConfigCache[key]; ok && time.Since(e.at) < vyosConfigTTL {
			vyosConfigMu.Unlock()
			return e.cfg, nil
		}
		wait, inflight := vyosConfigInflight[key]
		if !inflight {
			ch := make(chan struct{})
			vyosConfigInflight[key] = ch
			vyosConfigMu.Unlock()

			cfg, err := vyosFetchConfig(namespace, podName)

			vyosConfigMu.Lock()
			delete(vyosConfigInflight, key)
			close(ch)
			if err == nil {
				// Prune expired entries (pods that no longer exist).
				for k, e := range vyosConfigCache {
					if time.Since(e.at) >= vyosConfigTTL {
						delete(vyosConfigCache, k)
					}
				}
				vyosConfigCache[key] = vyosConfigEntry{cfg: cfg, at: time.Now()}
			}
			vyosConfigMu.Unlock()
			return cfg, err
		}
		vyosConfigMu.Unlock()

		// Someone else is fetching; wait and re-check. If they failed, the
		// loop makes us the next fetcher instead of inheriting their error.
		<-wait
	}
}

// vyosFetchConfig is the uncached POST /retrieve round trip.
func vyosFetchConfig(namespace, podName string) (map[string]interface{}, error) {
	apiExec, err := executor.Get(executor.VyOSAPIExecutorName)
	if err != nil {
		return nil, fmt.Errorf("vyos_api executor not found: %w", err)
	}

	out, err := apiExec.ExecCommandAndGet(podName, namespace,
		executor.NewArgsCommand([]string{"retrieve", `{"op": "showConfig", "path": []}`}))
	if err != nil {
		return nil, err
	}

	return parseVyOSAPIEnvelope(out)
}

// parseVyOSAPIEnvelope unwraps the {"success": ..., "data": ..., "error": ...}
// envelope every VyOS HTTP API response uses and returns data as a map.
func parseVyOSAPIEnvelope(raw string) (map[string]interface{}, error) {
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return nil, fmt.Errorf("unparseable VyOS API response: %w (body: %.200s)", err, raw)
	}
	if !envelope.Success {
		return nil, fmt.Errorf("VyOS API error: %s", string(envelope.Error))
	}
	cfg := map[string]interface{}{}
	if err := json.Unmarshal(envelope.Data, &cfg); err != nil {
		return nil, fmt.Errorf("VyOS API data is not an object: %w", err)
	}
	return cfg, nil
}

// cfgChild walks nested config maps and returns the map at the given path.
func cfgChild(cfg map[string]interface{}, path ...string) (map[string]interface{}, bool) {
	cur := cfg
	for _, key := range path {
		next, ok := cur[key].(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

// cfgLeaf returns the string value at the given path. Multi-valued leaves
// (JSON arrays) yield their first element, matching the single-value
// semantics of the old text parsers.
func cfgLeaf(cfg map[string]interface{}, path ...string) (string, bool) {
	if values := cfgLeaves(cfg, path...); len(values) > 0 {
		return values[0], true
	}
	return "", false
}

// cfgLeaves returns every value of a leaf: VyOS gives a string for one value
// and a list for several (an interface with two addresses).
func cfgLeaves(cfg map[string]interface{}, path ...string) []string {
	cur := interface{}(cfg)
	for _, key := range path {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		if cur, ok = m[key]; !ok {
			return nil
		}
	}
	switch v := cur.(type) {
	case string:
		return []string{v}
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// vyosInterfaceEntry builds the UI interface map from one ethernet config
// node. State is the admin state (`disable` present), authoritative here:
// carrier on virtio↔tap is always up and link actions toggle exactly this flag.
func vyosInterfaceEntry(iface string, node map[string]interface{}) map[string]string {
	entry := map[string]string{
		"interface":      iface,
		"guestInterface": iface,
	}
	if _, disabled := node["disable"]; disabled {
		entry["state"] = "down"
	} else {
		entry["state"] = "up"
	}
	// The image writes each NIC's MAC as the interface's own, which a set_mac
	// changes too. hw-id is where a VyOS from before 2026.11 kept it.
	if mac, ok := cfgLeaf(node, "mac"); ok {
		entry["mac"] = mac
	} else if mac, ok := cfgLeaf(node, "hw-id"); ok {
		entry["mac"] = mac
	}
	addrs := cfgLeaves(node, "address")
	for _, addr := range addrs {
		key := "ipv4"
		if capabilities.IsIPv6(addr) {
			key = "ipv6"
		}
		if _, seen := entry[key]; !seen {
			entry[key] = addr
		}
	}
	if len(addrs) > 0 {
		entry["addresses"] = strings.Join(addrs, ",")
	}
	if mtu, ok := cfgLeaf(node, "mtu"); ok {
		entry["mtu"] = mtu
	}
	return entry
}

// GetEffectiveInterfaces implements drivers_meta.EffectiveInterfaceInspector.
// Returns IP, MAC and state for all data interfaces from one cached
// /retrieve call. VyOS always uses the same interface names as the pod, so
// the interface name doubles as the guest interface name.
func (d *VyOSRouterDriver) GetEffectiveInterfaces(namespace, podName string) ([]map[string]string, error) {
	cfg, err := vyosRetrieveConfig(namespace, podName)
	if err != nil {
		return nil, err
	}

	ethernets, _ := cfgChild(cfg, "interfaces", "ethernet")

	var result []map[string]string
	for iface, raw := range ethernets {
		node, ok := raw.(map[string]interface{})
		if !ok || types.IsPseudoInterface(iface) {
			continue
		}
		result = append(result, vyosInterfaceEntry(iface, node))
		for vif, vifNode := range vyosVifs(node) {
			result = append(result, vyosInterfaceEntry(iface+"."+vif, vifNode))
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i]["interface"] < result[j]["interface"]
	})
	return result, nil
}

// GetEffectiveInterface implements drivers_meta.EffectiveSingleInterfaceInspector.
// Returns the state of a single interface, used for the hover tooltip.
// VyOS uses the same interface name as the pod, so no name translation is needed.
func (d *VyOSRouterDriver) GetEffectiveInterface(namespace, podName, podInterface string) (map[string]string, error) {
	cfg, err := vyosRetrieveConfig(namespace, podName)
	if err != nil {
		return nil, err
	}

	entry := map[string]string{
		"interface":      podInterface,
		"guestInterface": podInterface,
	}
	if ethernets, ok := cfgChild(cfg, "interfaces", "ethernet"); ok {
		if node, ok := ethernets[podInterface].(map[string]interface{}); ok {
			entry = vyosInterfaceEntry(podInterface, node)
		}
	}
	return entry, nil
}

// GetEffectiveInterfaceStates implements drivers_meta.EffectiveInterfaceStateInspector.
// Returns up/down state for all data interfaces from the cached /retrieve call.
func (d *VyOSRouterDriver) GetEffectiveInterfaceStates(namespace, podName string) (map[string]bool, error) {
	cfg, err := vyosRetrieveConfig(namespace, podName)
	if err != nil {
		return nil, err
	}

	ethernets, _ := cfgChild(cfg, "interfaces", "ethernet")
	states := make(map[string]bool, len(ethernets))
	for iface, raw := range ethernets {
		// eth0 (cluster passthrough) has no topology link to colour.
		if iface == "eth0" {
			continue
		}
		node, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		_, disabled := node["disable"]
		states[iface] = !disabled
		for vif, vifNode := range vyosVifs(node) {
			_, vifDisabled := vifNode["disable"]
			states[iface+"."+vif] = !disabled && !vifDisabled
		}
	}
	return states, nil
}

// vyosVifs lists the subinterfaces configured under an ethernet node.
func vyosVifs(node map[string]interface{}) map[string]map[string]interface{} {
	out := map[string]map[string]interface{}{}
	vifs, ok := node["vif"].(map[string]interface{})
	if !ok {
		return out
	}
	for id, raw := range vifs {
		if vifNode, ok := raw.(map[string]interface{}); ok {
			out[id] = vifNode
		}
	}
	return out
}

var _ drivers_meta.KnownImagesProvider = (*VyOSRouterDriver)(nil)

// KnownImages is the image our Dockerfile builds, imported by hand on the
// workers; the rolling it carries is pinned in README-vyos.md.
func (VyOSRouterDriver) KnownImages() []string {
	return []string{"localhost/vyos-router:dev"}
}

var _ drivers_meta.ImageSourceProvider = (*VyOSRouterDriver)(nil)

// ImageSource: VyOS publishes its rolling as an ISO, and KubeNDT no image
// of it.
func (VyOSRouterDriver) ImageSource() drivers_meta.ImageSource {
	return drivers_meta.ImageSource{Built: "deploy/custom_images/vyos"}
}
