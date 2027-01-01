package frr

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

type FRRRouterDriver struct {
	drivers_meta.Meta
	capabilities.L2Base
	capabilities.L3Base
	capabilities.SubinterfaceBase
	capabilities.LoopbackBase
	capabilities.GREBase
	capabilities.VXLANBase
	capabilities.SwitchBase
	capabilities.VLANBase
	capabilities.STPBase
	capabilities.NATBase
	capabilities.NAT64Base
	capabilities.FirewallBase
}

func NewFRRRouterDriver() *FRRRouterDriver {
	return &FRRRouterDriver{
		Meta: drivers_meta.NewMeta("FRRRouterDriver", "router"),
	}
}

var _ capabilities.L2Capable = (*FRRRouterDriver)(nil)
var _ capabilities.L3Capable = (*FRRRouterDriver)(nil)
var _ capabilities.BFDCapable = (*FRRRouterDriver)(nil)
var _ capabilities.BFDInspector = (*FRRRouterDriver)(nil)
var _ capabilities.StaticRouteMonitor = (*FRRRouterDriver)(nil)
var _ capabilities.DefaultRouteMonitor = (*FRRRouterDriver)(nil)
var _ capabilities.SubinterfaceCapable = (*FRRRouterDriver)(nil)
var _ capabilities.LoopbackCapable = (*FRRRouterDriver)(nil)
var _ capabilities.GRECapable = (*FRRRouterDriver)(nil)
var _ capabilities.StaticLabelCapable = (*FRRRouterDriver)(nil)
var _ capabilities.MPLSCapable = (*FRRRouterDriver)(nil)
var _ capabilities.LDPCapable = (*FRRRouterDriver)(nil)
var _ capabilities.LDPInspector = (*FRRRouterDriver)(nil)
var _ capabilities.SegmentRoutingCapable = (*FRRRouterDriver)(nil)
var _ capabilities.SegmentRoutingInspector = (*FRRRouterDriver)(nil)
var _ capabilities.TrafficEngineeringCapable = (*FRRRouterDriver)(nil)
var _ capabilities.SRPolicyCapable = (*FRRRouterDriver)(nil)
var _ capabilities.SRPolicyInspector = (*FRRRouterDriver)(nil)
var _ capabilities.GREInspector = (*FRRRouterDriver)(nil)
var _ capabilities.VXLANCapable = (*FRRRouterDriver)(nil)
var _ capabilities.VXLANInspector = (*FRRRouterDriver)(nil)
var _ capabilities.SwitchCapable = (*FRRRouterDriver)(nil)
var _ capabilities.VLANCapable = (*FRRRouterDriver)(nil)
var _ capabilities.STPCapable = (*FRRRouterDriver)(nil)
var _ capabilities.DefaultRoute6Remover = (*FRRRouterDriver)(nil)
var _ capabilities.NATCapable = (*FRRRouterDriver)(nil)
var _ capabilities.NAT64Capable = (*FRRRouterDriver)(nil)
var _ capabilities.FirewallCapable = (*FRRRouterDriver)(nil)
var _ capabilities.OSPFCapable = (*FRRRouterDriver)(nil)
var _ capabilities.RIPCapable = (*FRRRouterDriver)(nil)
var _ capabilities.OSPF6Capable = (*FRRRouterDriver)(nil)
var _ capabilities.BGPCapable = (*FRRRouterDriver)(nil)
var _ capabilities.ISISCapable = (*FRRRouterDriver)(nil)
var _ capabilities.VtyshRunner = (*FRRRouterDriver)(nil)
var _ capabilities.RouteInspector = (*FRRRouterDriver)(nil)
var _ capabilities.OSPFInspector = (*FRRRouterDriver)(nil)
var _ capabilities.OSPF6Inspector = (*FRRRouterDriver)(nil)
var _ capabilities.RIPInspector = (*FRRRouterDriver)(nil)
var _ capabilities.BGPInspector = (*FRRRouterDriver)(nil)
var _ capabilities.ISISInspector = (*FRRRouterDriver)(nil)
var _ capabilities.RouterAdvertCapable = (*FRRRouterDriver)(nil)
var _ capabilities.RouterAdvertInspector = (*FRRRouterDriver)(nil)
var _ capabilities.VRRPCapable = (*FRRRouterDriver)(nil)
var _ capabilities.VRRPInspector = (*FRRRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*FRRRouterDriver)(nil)
var _ drivers_meta.LinkBandwidthSetter = (*FRRRouterDriver)(nil)
var _ drivers_meta.ShellProvider = (*FRRRouterDriver)(nil)
var _ drivers_meta.CapabilityPrecondition = (*FRRRouterDriver)(nil)
var _ drivers_meta.StartupCommandsProvider = (*FRRRouterDriver)(nil)
var _ drivers_meta.InterfaceAttacher = (*FRRRouterDriver)(nil)
var _ drivers_meta.InterfaceReleaser = (*FRRRouterDriver)(nil)
var _ drivers_meta.StaticRouteKeeper = (*FRRRouterDriver)(nil)

// ReadinessProbeCommands makes the pod Ready only when zebra, and every
// daemon enabled in /etc/frr/daemons, answer on their vty socket; the
// container runs seconds before they do, and an OSPF action landing in that
// gap fails. Daemons started by hand with ospfd=no in the file are not
// checked, so a manual startup keeps working.
func (FRRRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	return drivers_meta.ReadinessProbeSpec{
		Command: []string{"sh", "-c",
			`test -S /var/run/frr/zebra.vty && for d in $(sed -n 's/^\([a-z0-9]*d\)=yes$/\1/p' /etc/frr/daemons); do test -S /var/run/frr/$d.vty || exit 1; done`},
		InitialDelaySeconds: 0,
		PeriodSeconds:       2,
		TimeoutSeconds:      3,
		FailureThreshold:    30,
	}
}

// Daemons are the daemons behind the driver's capabilities, enabled by the
// default startup command; an FRR image enables none out of the box.
var Daemons = []string{"ospfd", "ospf6d", "ripd", "ripngd", "bgpd", "isisd", "bfdd", "vrrpd", "pimd", "ldpd", "pathd"}

// pathd speaks to a PCE through a module it loads only when told as it
// starts.
const frrPathdModule = `s/^pathd_options="\(.*\)"/pathd_options="\1 -M pathd_pcep"/`

// StartupCommands prepares a stock FRR image: the daemons the capabilities
// need, the two config files the image ships without, then the image's own
// start. The image has no iptables, NAT runs from the toolbox.
func (FRRRouterDriver) StartupCommands() []string {
	var sed []string
	for _, d := range Daemons {
		sed = append(sed, "s/^"+d+"=no/"+d+"=yes/")
	}
	sed = append(sed, frrPathdModule)
	return []string{"sh", "-c",
		"sed -i '" + strings.Join(sed, "; ") + "' /etc/frr/daemons && " +
			"touch /etc/frr/frr.conf /etc/frr/vtysh.conf && chown frr:frr /etc/frr/frr.conf /etc/frr/vtysh.conf && " +
			"exec /sbin/tini -- /usr/lib/frr/docker-start"}
}

// FRR starts a daemon only when its line in /etc/frr/daemons says yes, and
// never on the fly, so a capability that needs one is checked on the vty
// socket before its actions run, with a message that says what to enable.
func frrDaemonFor(capability string, a types.ActionEntry) string {
	// A protocol takes its BFD line with bfdd down and nothing comes of it.
	if capability == "BFDCapable" || a.BFD || strings.HasSuffix(a.Type, "_set_bfd") {
		return "bfdd"
	}
	switch capability {
	case "OSPFCapable":
		return "ospfd"
	case "OSPF6Capable":
		return "ospf6d"
	case "BGPCapable":
		return "bgpd"
	case "ISISCapable", "SegmentRoutingCapable", "TrafficEngineeringCapable":
		return "isisd"
	case "SRPolicyCapable":
		return "pathd"
	case "VRRPCapable":
		return "vrrpd"
	case "PIMCapable":
		return "pimd"
	case "LDPCapable":
		return "ldpd"
	case "RIPCapable":
		if a.Family == "6" || capabilities.IsIPv6(a.CIDR) {
			return "ripngd"
		}
		return "ripd"
	}
	return ""
}

func (FRRRouterDriver) CapabilityPrecondition(capability string, a types.ActionEntry) ([]string, string, bool) {
	// A label, in an entry or on a route, needs MPLS in the kernel.
	if capability == "StaticLabelCapable" || (a.Type == "add_static_route" && len(a.Labels) > 0) {
		return frrMPLSReady, "", true
	}
	daemon := frrDaemonFor(capability, a)
	if daemon == "" {
		return nil, "", false
	}
	hint := ", as the examples do from the node commands, and restart the node"
	// The driver starts these since KubeNDT has what they do; a node keeps
	// the startup command it was deployed with.
	switch daemon {
	case "bfdd":
		hint = "; a node deployed before KubeNDT had BFD has to be deployed again"
	case "vrrpd":
		hint = "; a node deployed before KubeNDT had VRRP has to be deployed again"
	case "pimd":
		hint = "; a node deployed before KubeNDT had PIM has to be deployed again"
	case "ldpd":
		hint = "; a node deployed before KubeNDT had LDP has to be deployed again"
	case "pathd":
		hint = "; a node deployed before KubeNDT had paths from a PCE has to be deployed again"
	}
	failure := daemon + " is not running: enable it in /etc/frr/daemons before FRR starts (" + daemon + "=yes)" + hint
	// LDP, segment routing and a PCE's paths need their daemon and MPLS in
	// the kernel: the command says which.
	if daemon == "ldpd" || daemon == "pathd" || capability == "SegmentRoutingCapable" {
		return []string{"sh", "-c", "test -S /var/run/frr/" + daemon + `.vty || { echo "` + failure + `"; exit 1; }; ` + frrMPLSCheck}, "", true
	}
	return []string{"test", "-S", "/var/run/frr/" + daemon + ".vty"}, failure, true
}

// ─── Interfaces that go ──────────────────────────────────────────────────────
// FRR keeps what was set on an interface that is gone, and one that comes
// back under the name takes it all again, which the history no longer has.

// frrForgetInterface takes an interface, and the subinterfaces named after
// it, out of FRR's configuration: every line of their blocks undone, the
// last first since a profile hangs from its bfd line, and with fewer words
// when FRR wants its no shorter, as for a description; then the blocks,
// which FRR only drops once it has seen the kernel lose the interface, a
// moment after it does, and RIP's passive lines and LDP's interfaces, which
// hang from their process. It works on an interface that is there, gone or
// made again, and fails with what it could not undo.
func frrForgetInterface(iface string) string {
	names := `($2 == i || index($2, i ".") == 1)`
	return "i=" + iface + `; ` +
		`held() { vtysh -c 'show running-config' | awk -v i="$i" '/^interface / { name = $2; on = ` + names + `; next } $0 == "exit" { on = 0 } on { sub(/^ /, ""); l[++n] = name " " $0 } END { while (n > 0) print l[n--] }'; }; ` +
		`passive() { vtysh -c 'show running-config' | awk -v i="$i" '$1 == "router" { r = $2 } $0 == "exit" { r = "" } (r == "rip" || r == "ripng") && $1 == "passive-interface" && ` + names + ` { print r " " $2 }'; }; ` +
		`ldp() { vtysh -c 'show running-config' | awk -v i="$i" '$0 == "mpls ldp" { on = 1 } $0 == "exit" { on = 0 } on && $1 == "interface" && ` + names + ` { print "ldp " $2 }'; }; ` +
		`drop() { vtysh -c 'show running-config' | awk -v i="$i" '/^interface / && ` + names + ` { print $2 }' | while read -r name; do vtysh -c 'configure terminal' -c "no interface $name" >/dev/null 2>&1; done; }; ` +
		`undo() { vtysh -c 'configure terminal' -c "interface $1" -c "$2" >/dev/null 2>&1; }; ` +
		`for pass in 1 2 3; do held | while read -r name line; do case $line in "no "*) undo "$name" "${line#no }";; ` +
		`*) line="no $line"; until undo "$name" "$line"; do case $line in *" "*" "*) line=${line% *};; *) break;; esac; done;; esac; done; [ -n "$(held)" ] || break; done; ` +
		`drop; tries=0; while [ -n "$(held)" ] && [ $tries -lt 4 ]; do sleep 0.5; drop; tries=$((tries + 1)); done; ` +
		`passive | while read -r r name; do vtysh -c 'configure terminal' -c "router $r" -c "no passive-interface $name" >/dev/null 2>&1; done; ` +
		`ldp | while read -r r name; do vtysh -c 'configure terminal' -c 'mpls ldp' -c 'address-family ipv4' -c "no interface $name" >/dev/null 2>&1; done; ` +
		`left=$(held; passive; ldp); [ -z "$left" ] || { echo "FRR still holds of $i: $left"; exit 1; }`
}

// ReleaseInterface is for an interface whose link went while the router runs.
func (FRRRouterDriver) ReleaseInterface(iface string) [][]string {
	return [][]string{{"sh", "-c", frrForgetInterface(iface)}}
}

// A subinterface, a loopback or a bridge that an action deletes goes the
// same way.
func (d FRRRouterDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	return append(d.SubinterfaceBase.RemoveVLANSubinterface(parent, vlan), d.ReleaseInterface(capabilities.SubinterfaceName(parent, vlan))...)
}

func (d FRRRouterDriver) RemoveLoopback(iface string) [][]string {
	return append(d.LoopbackBase.RemoveLoopback(iface), d.ReleaseInterface(iface)...)
}

func (d FRRRouterDriver) GRERemoveTunnel(iface string) [][]string {
	return append(d.GREBase.GRERemoveTunnel(iface), d.ReleaseInterface(iface)...)
}

func (d FRRRouterDriver) VXLANRemoveTunnel(iface string) [][]string {
	return append(d.VXLANBase.VXLANRemoveTunnel(iface), d.ReleaseInterface(iface)...)
}

func (d FRRRouterDriver) TeardownBridge(bridge string) [][]string {
	return append(d.SwitchBase.TeardownBridge(bridge), d.ReleaseInterface(bridge)...)
}

// ─── L3Capable, routes ───────────────────────────────────────────────────────
// Routes go through staticd rather than `ip route`, so they sit in the
// running-config and `redistribute static` sees them. Addresses stay on `ip`,
// zebra takes them as connected. The pod's own default route through eth0
// (metric 0) would beat a staticd one (metric 20), so it is dropped when a
// default route is set or removed, as `ip route replace` did implicitly.

// KeepsStaticRoutes: staticd holds the line of a route whose link is gone.
func (FRRRouterDriver) KeepsStaticRoutes() bool { return true }

func frrRouteWords(prefix string) string {
	if capabilities.IsIPv6(prefix) {
		return "ipv6 route"
	}
	return "ip route"
}

// frrRouteLine is a static route as the running-config prints it. The hop is
// a gateway, with its interface or not, or blackhole. Distance 1 is the
// default and is not printed.
func frrRouteLine(prefix, hop string, distance int) string {
	line := frrRouteWords(prefix) + " " + prefix + " " + hop
	if distance > 1 {
		line += fmt.Sprintf(" %d", distance)
	}
	return line
}

func frrHop(via, dev string) string {
	if dev != "" {
		return via + " " + dev
	}
	return via
}

// frrClearMain takes out the lines of a prefix that carry no distance, the
// default route's place. A line with one is a backup, a static route with a
// life of its own like a blackhole, and both stay.
func frrClearMain(prefix string) string {
	return "vtysh -c 'show running-config' | awk -v p='" + frrRouteWords(prefix) + " " + prefix + `' ` +
		`'index($0, p " ") == 1 && $4 != "blackhole" && $5 !~ /^[0-9]+$/ && ($5 == "bfd" || $6 !~ /^[0-9]+$/)' | ` +
		`while read -r l; do vtysh -c 'configure terminal' -c "no $l"; done`
}

// The line set unless it is already there as is, after clearing what it
// replaces, so a replay does not blip.
func frrEnsure(line, clear string) string {
	return "{ vtysh -c 'show running-config' | grep -qxF '" + line + "' || { " + clear + " && vtysh -c 'configure terminal' -c '" + line + "'; }; }"
}

func frrDropPodDefault(v6 bool) string {
	ip := "ip"
	if v6 {
		ip = "ip -6"
	}
	return "{ ! " + ip + " -o route show default dev eth0 | grep -q . || " + ip + " route del default dev eth0; }"
}

// frrDefaultRoute sets the default route's line, plain or with what watches
// it: sent again in another form, the one it had goes with the rest of its
// place.
func frrDefaultRoute(gateway, watched string) [][]string {
	v6 := capabilities.IsIPv6(gateway)
	prefix := "0.0.0.0/0"
	if v6 {
		prefix = "::/0"
	}
	return [][]string{{"sh", "-c", frrDropPodDefault(v6) + " && " + frrEnsure(frrRouteLine(prefix, gateway, 0)+watched, frrClearMain(prefix))}}
}

func (FRRRouterDriver) SetDefaultRoute(gateway string) [][]string {
	return frrDefaultRoute(gateway, "")
}

func (FRRRouterDriver) SetMonitoredDefaultRoute(gateway, profile string) [][]string {
	watched := " bfd"
	if profile != "" {
		watched += " profile " + profile
	}
	return frrDefaultRoute(gateway, watched)
}

func (FRRRouterDriver) RemoveDefaultRoute() [][]string {
	return [][]string{{"sh", "-c", frrDropPodDefault(false) + " && " + frrClearMain("0.0.0.0/0")}}
}

func (FRRRouterDriver) RemoveDefaultRoute6() [][]string {
	return [][]string{{"sh", "-c", frrDropPodDefault(true) + " && " + frrClearMain("::/0")}}
}

// Gateways to one prefix stand together, sharing it when they share a
// distance, as on VyOS. staticd keeps one line per gateway, so one sent
// again with another distance moves, and the same line again changes nothing.
// Sent again without bfd the line keeps it, and `no ... bfd` takes the whole
// route, so a gateway whose line holds a bfd it should not is removed first.
func frrStaticRoute(dstCIDR, via, dev, line string) [][]string {
	hop := frrRouteLine(dstCIDR, frrHop(via, dev), 0)
	return [][]string{{"sh", "-c", "vtysh -c 'show running-config' | " +
		"awk -v h='" + hop + "' -v w='" + line + "' '(index($0, h \" \") == 1 || $0 == h) && / bfd( |$)/ && $0 != w' | " +
		"while read -r l; do vtysh -c 'configure terminal' -c 'no " + hop + "'; done; " +
		"vtysh -c 'configure terminal' -c '" + line + "'"}}
}

func (FRRRouterDriver) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	return frrStaticRoute(dstCIDR, via, dev, frrRouteLine(dstCIDR, frrHop(via, dev), distance))
}

// The route stays in the table while the BFD session with its gateway is up.
func (FRRRouterDriver) AddMonitoredStaticRoute(dstCIDR, via, dev string, distance int, profile string) [][]string {
	line := frrRouteLine(dstCIDR, frrHop(via, dev), distance) + " bfd"
	if profile != "" {
		line += " profile " + profile
	}
	return frrStaticRoute(dstCIDR, via, dev, line)
}

// Removing a route that is not there is a notice from staticd, not an
// error, and the line without a distance removes it on whichever it has.
func (FRRRouterDriver) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "no " + frrRouteLine(dstCIDR, frrHop(via, dev), 0)}}
}

// ─── StaticLabelCapable ──────────────────────────────────────────────────────
// FRR hands labels to the pod's kernel, which is the worker's: MPLS is there
// with mpls_router loaded, and a route carries a label with mpls_iptunnel.
// The kernel's table holds no label until it is given a size, and takes a
// labelled packet only on an interface told to. Both are set for every link
// of the node, the label saying nothing of where it comes in: every
// interface but lo and the pod's eth0, since a link takes any name.
const frrMPLSOn = `[ "$(cat /proc/sys/net/mpls/platform_labels)" -ge 1048575 ] || echo 1048575 > /proc/sys/net/mpls/platform_labels; ` +
	`for f in /proc/sys/net/mpls/conf/*/input; do case "$f" in */conf/lo/input | */conf/eth0/input) ;; *) [ ! -e "$f" ] || echo 1 > "$f" ;; esac; done`

// frrMPLSReady passes when the pod's kernel has both and zebra uses them. It
// looks for MPLS once, as it starts, so a node made before the modules were
// loaded goes on without it. A kernel with them built in lists neither as a
// module. The command says which of the two it is.
const (
	frrMPLSMissing = "the worker's kernel has no MPLS: load the modules mpls_router and mpls_iptunnel on every worker (modprobe -a mpls_router mpls_iptunnel) and restart this node"
	frrMPLSUnseen  = "FRR started before the worker's kernel had MPLS and goes on without it: restart this node"
	frrMPLSCheck   = `if [ ! -d /proc/sys/net/mpls ] || { grep -q '^mpls_router ' /proc/modules && ! grep -q '^mpls_iptunnel ' /proc/modules; }; then echo "` + frrMPLSMissing + `"; exit 1; fi; ` +
		`vtysh -c 'show mpls status' 2>/dev/null | grep -q 'enabled: yes' || { echo "` + frrMPLSUnseen + `"; exit 1; }`
)

var frrMPLSReady = []string{"sh", "-c", frrMPLSCheck}

// AttachInterface is for a link that comes while the router runs: with MPLS
// on in the node it takes labelled packets like the links that were there.
// Segment routing has no action by interface that would see to it later.
func (FRRRouterDriver) AttachInterface(iface string) [][]string {
	return [][]string{{"sh", "-c", `[ "$(cat /proc/sys/net/mpls/platform_labels 2>/dev/null || echo 0)" -ge 1048575 ] || exit 0; echo 1 > /proc/sys/net/mpls/conf/` + iface + `/input`}}
}

// The labels are one more word of the route's line, the outermost first,
// sent again to change them, and the line without them takes them off.
func (FRRRouterDriver) AddLabelledStaticRoute(dstCIDR, via, dev string, distance int, labels []int) [][]string {
	stack := make([]string, len(labels))
	for i, label := range labels {
		stack[i] = strconv.Itoa(label)
	}
	line := frrRouteLine(dstCIDR, frrHop(via, dev), distance) + " label " + strings.Join(stack, "/")
	return append([][]string{{"sh", "-c", frrMPLSOn}}, frrStaticRoute(dstCIDR, via, dev, line)...)
}

// An entry is one label and one next hop: sent with another next hop it
// would stand beside the first, so the label is cleared before it is set.
func (FRRRouterDriver) MPLSAddLabelSwap(s capabilities.LabelSwap) [][]string {
	out := "implicit-null"
	if s.OutLabel != 0 {
		out = strconv.Itoa(s.OutLabel)
	}
	label := strconv.Itoa(s.Label)
	return [][]string{
		{"sh", "-c", frrMPLSOn},
		{"sh", "-c", "vtysh -c 'configure terminal' -c 'no mpls lsp " + label + "' >/dev/null 2>&1; " +
			"vtysh -c 'configure terminal' -c 'mpls lsp " + label + " " + s.Gateway + " " + out + "'"},
	}
}

func (FRRRouterDriver) MPLSRemoveLabelSwap(label int) [][]string {
	return [][]string{{"sh", "-c", "vtysh -c 'show running-config' | grep -q '^mpls lsp " + strconv.Itoa(label) + " ' || exit 0; " +
		"vtysh -c 'configure terminal' -c 'no mpls lsp " + strconv.Itoa(label) + "'"}}
}

func (d FRRRouterDriver) MPLSLabels(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRMPLSLabels(d, namespace, pod)
}

// ─── LDPCapable ──────────────────────────────────────────────────────────────
// ldpd speaks from the id's address. It gives labels to host routes alone,
// which VyOS does by itself, so the routers of a core label the same
// networks. The id and the interfaces come in either order.

func frrLDP(lines ...string) []string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "mpls ldp"}
	for _, l := range lines {
		argv = append(argv, "-c", l)
	}
	return argv
}

func (FRRRouterDriver) LDPSetRouter(routerID string) [][]string {
	return [][]string{
		{"sh", "-c", frrMPLSOn},
		frrLDP("router-id "+routerID, "address-family ipv4", "discovery transport-address "+routerID, "label local allocate host-routes"),
	}
}

func (FRRRouterDriver) LDPRemoveRouter() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "no mpls ldp"}}
}

func (FRRRouterDriver) LDPAddInterface(iface string) [][]string {
	return [][]string{
		{"sh", "-c", frrMPLSOn},
		frrLDP("address-family ipv4", "interface "+iface),
	}
}

// Only when LDP has the interface: the block's first line makes an LDP
// with nothing in it on a router that runs none.
func (FRRRouterDriver) LDPRemoveInterface(iface string) [][]string {
	return [][]string{{"sh", "-c",
		"vtysh -c 'show running-config' | awk -v i=" + iface + ` '$0 == "mpls ldp" { on = 1 } $0 == "exit" { on = 0 } on && $1 == "interface" && $2 == i { found = 1 } END { exit !found }' || exit 0; ` +
			"vtysh -c 'configure terminal' -c 'mpls ldp' -c 'address-family ipv4' -c 'no interface " + iface + "'"}}
}

func (d FRRRouterDriver) LDPNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRLDPNeighbors(d, namespace, pod)
}

func (d FRRRouterDriver) LDPBindings(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRLDPBindings(d, namespace, pod)
}

// ─── SegmentRoutingCapable ───────────────────────────────────────────────────
// isisd hands zebra a label for each index it learns, and zebra gives the
// kernel a label once: one that comes while the kernel has no MPLS is never
// installed. So MPLS goes on ahead of the switch. An index waits for the
// switch, and stays in the config when the switch goes.

func (FRRRouterDriver) ISISSetSegmentRouting(first, last int) [][]string {
	return append([][]string{{"sh", "-c", frrMPLSOn}},
		frrISIS(fmt.Sprintf("segment-routing global-block %d %d", first, last), "segment-routing on")...)
}

// frrHasISISLine passes when the process holds a line that starts so. The
// process's own first line would make one on a router that runs none.
func frrHasISISLine(start string) string {
	return "vtysh -c 'show running-config' | awk -v s='" + start + `' '$0 == "router isis ` + frrISISTag + `" { on = 1 } $0 == "exit" { on = 0 } on && index($0, s) == 1 { found = 1 } END { exit !found }'`
}

// The indexes go with the switch, each by its prefix.
func (FRRRouterDriver) ISISRemoveSegmentRouting() [][]string {
	isis := "vtysh -c 'configure terminal' -c 'router isis " + frrISISTag + "'"
	return [][]string{{"sh", "-c",
		frrHasISISLine(" segment-routing ") + " || exit 0; " +
			`vtysh -c 'show running-config' | awk '$0 == "router isis ` + frrISISTag + `" { on = 1 } $0 == "exit" { on = 0 } on && $1 == "segment-routing" && $2 == "prefix" { print $3 }' | ` +
			"while read -r p; do " + isis + ` -c "no segment-routing prefix $p"; done; ` +
			isis + " -c 'no segment-routing on' -c 'no segment-routing global-block'"}}
}

func (FRRRouterDriver) ISISSetNodeIndex(prefix string, index int) [][]string {
	return frrISIS(fmt.Sprintf("segment-routing prefix %s index %d", prefix, index))
}

func (FRRRouterDriver) ISISRemoveNodeIndex(prefix string) [][]string {
	return [][]string{{"sh", "-c",
		frrHasISISLine(" segment-routing prefix "+prefix+" ") + " || exit 0; " +
			"vtysh -c 'configure terminal' -c 'router isis " + frrISISTag + "' -c 'no segment-routing prefix " + prefix + "'"}}
}

func (d FRRRouterDriver) SRNodes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRSRNodes(d, namespace, pod)
}

// ─── TrafficEngineeringCapable ───────────────────────────────────────────────
// isisd tells a link only when the interface has link parameters, an empty
// block being enough, so every interface in IS-IS gets one with the switch,
// and one that joins later with it, see ISISAddInterface. The second metric
// is a line of that block.

func frrLinkParams(iface string, lines ...string) string {
	cmd := "vtysh -c 'configure terminal' -c 'interface " + iface + "' -c 'link-params'"
	for _, l := range lines {
		cmd += " -c '" + l + "'"
	}
	return cmd + " -c 'exit-link-params'"
}

// frrISISIfaces lists, on the node, the interfaces that are in IS-IS.
const frrISISIfaces = `vtysh -c 'show running-config' | awk '$1 == "interface" { i = $2 } / router isis / && i != "lo" { print i }' | sort -u`

func (FRRRouterDriver) ISISSetTrafficEngineering(routerID string) [][]string {
	return append(frrISIS("mpls-te on", "mpls-te router-address "+routerID, "mpls-te export"),
		[]string{"sh", "-c", "for i in $(" + frrISISIfaces + `); do vtysh -c 'configure terminal' -c "interface $i" -c 'link-params' -c 'exit-link-params'; done`})
}

// The links' blocks go with the switch, and their second metrics in them.
func (FRRRouterDriver) ISISRemoveTrafficEngineering() [][]string {
	return [][]string{{"sh", "-c",
		frrHasISISLine(" mpls-te on") + " || exit 0; " +
			"for i in $(" + frrISISIfaces + `); do vtysh -c 'configure terminal' -c "interface $i" -c 'no link-params'; done; ` +
			"vtysh -c 'configure terminal' -c 'router isis " + frrISISTag + "' -c 'no mpls-te on'"}}
}

func (FRRRouterDriver) TESetLinkMetric(iface string, metric int) [][]string {
	return [][]string{{"sh", "-c", frrLinkParams(iface, "metric "+strconv.Itoa(metric))}}
}

func (FRRRouterDriver) TERemoveLinkMetric(iface string) [][]string {
	return [][]string{{"sh", "-c", frrLinkParams(iface, "no metric")}}
}

// ─── SRPolicyCapable ─────────────────────────────────────────────────────────
// pathd is the PCE's client. It installs a policy's path only under a label
// that stands for it, which the catalogue has no word for: the driver gives
// each policy the first free one from a million up, far from the blocks
// IS-IS keeps, and a policy keeps the one it has.

const (
	frrSRTE      = "vtysh -c 'configure terminal' -c 'segment-routing' -c 'traffic-eng'"
	frrPCEName   = "kubendt"
	frrBindFirst = 1000000
)

func (FRRRouterDriver) SRTESetPCE(pce, local string) [][]string {
	return [][]string{
		{"sh", "-c", frrMPLSOn},
		{"sh", "-c", frrSRTE + " -c 'mpls-te on' -c 'mpls-te import isis' -c 'pcep' -c 'pce " + frrPCEName + "' -c 'address ip " + pce + "' -c 'source-address ip " + local + "' -c 'exit' -c 'pcc' -c 'peer " + frrPCEName + " precedence 10'"},
	}
}

// With the PCE goes the topology it was fed from, which only SRTESetPCE
// turns on. The block is gone from the configuration once it is empty.
func (FRRRouterDriver) SRTERemovePCE() [][]string {
	return [][]string{{"sh", "-c", frrSRTE + " -c 'no pcep' -c 'no mpls-te import' -c 'no mpls-te on'"}}
}

func frrPolicy(color int, endpoint string) string {
	return "policy color " + strconv.Itoa(color) + " endpoint " + endpoint
}

func (FRRRouterDriver) SRTEAddPolicy(p capabilities.SRPolicy) [][]string {
	policy := frrPolicy(p.Color, p.Endpoint)
	return [][]string{
		{"sh", "-c", frrMPLSOn},
		{"sh", "-c",
			"cfg=$(vtysh -c 'show running-config'); " +
				`b=$(printf '%s\n' "$cfg" | awk -v p='  ` + policy + `' '$0 == p { on = 1; next } on && $0 == "  exit" { on = 0 } on && $1 == "binding-sid" { print $2 }'); ` +
				`if [ -z "$b" ]; then b=` + strconv.Itoa(frrBindFirst) + `; while printf '%s\n' "$cfg" | grep -q "^ *binding-sid $b\$"; do b=$((b + 1)); done; fi; ` +
				frrSRTE + " -c '" + policy + "' -c 'name " + p.Name() + `' -c "binding-sid $b" -c 'candidate-path preference 100 name dynamic dynamic' ` +
				"-c 'no metric igp' -c 'no metric te' -c 'metric " + p.Minimize + " 1'"},
	}
}

func (FRRRouterDriver) SRTERemovePolicy(color int, endpoint string) [][]string {
	return [][]string{{"sh", "-c", frrSRTE + " -c 'no " + frrPolicy(color, endpoint) + "'"}}
}

func (d FRRRouterDriver) SRTEPCE(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRSRTEPCE(d, namespace, pod)
}

func (d FRRRouterDriver) SRTEPolicies(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRSRTEPolicies(d, namespace, pod)
}

// staticd moves a blackhole sent again with another distance, and refuses
// one on the distance of a gateway.
func (FRRRouterDriver) AddBlackholeRoute(dstCIDR string, distance int) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", frrRouteLine(dstCIDR, "blackhole", distance)}}
}

func (FRRRouterDriver) RemoveBlackholeRoute(dstCIDR string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "no " + frrRouteLine(dstCIDR, "blackhole", 0)}}
}

// ─── OSPFCapable ─────────────────────────────────────────────────────────────
// Uses vtysh FRR syntax to apply configuration directly to the running process.

// frrOpaque has ospfd take opaque LSAs, which it does not on its own: a
// neighbour that sends them, a freeRtr its host name, would never get past
// the exchange. It goes with what joins OSPF, sent again it changes nothing.
const frrOpaque = "capability opaque"

func (FRRRouterDriver) OSPFAddNetwork(network, area string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", frrOpaque, "-c", fmt.Sprintf("network %s area %s", network, area)}}
}

func (FRRRouterDriver) OSPFRemoveNetwork(network, area string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", fmt.Sprintf("no network %s area %s", network, area)}}
}

// By interface the area is a line of the interface's own block. ospfd wants
// the one it has gone before it takes another, and refuses the line while a
// network statement stands, as it refuses a network statement after it.
func (FRRRouterDriver) OSPFAddInterface(iface, area string) [][]string {
	return [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'interface " + iface + "' -c 'no ip ospf area' >/dev/null 2>&1; " +
		"vtysh -c 'configure terminal' -c 'router ospf' -c '" + frrOpaque + "' -c 'interface " + iface + "' -c 'ip ospf area " + area + "'"}}
}

func (FRRRouterDriver) OSPFRemoveInterface(iface, area string) [][]string {
	return frrOSPFIface(iface, "no ip ospf area "+area)
}

func (FRRRouterDriver) OSPFPassiveInterface(iface string) [][]string {
	return frrOSPFIface(iface, "ip ospf passive")
}

func (FRRRouterDriver) OSPFRemovePassiveInterface(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf passive")
}

func (FRRRouterDriver) OSPFSetRouterID(routerID string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", fmt.Sprintf("ospf router-id %s", routerID)}}
}

func (FRRRouterDriver) OSPFRemoveRouterID() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "no ospf router-id"}}
}

func (FRRRouterDriver) OSPFPassiveDefault() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "passive-interface default"}}
}

func (FRRRouterDriver) OSPFRemovePassiveDefault() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "no passive-interface default"}}
}

func (FRRRouterDriver) OSPFNoPassive(iface string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", fmt.Sprintf("no passive-interface %s", iface)}}
}

func (FRRRouterDriver) OSPFRemoveNoPassive(iface string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", fmt.Sprintf("passive-interface %s", iface)}}
}

func (FRRRouterDriver) OSPFOriginateDefault() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "default-information originate always"}}
}

func (FRRRouterDriver) OSPFRemoveOriginateDefault() [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "no default-information originate"}}
}

func (FRRRouterDriver) OSPFMTUIgnore(iface string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", fmt.Sprintf("interface %s", iface), "-c", "ip ospf mtu-ignore"}}
}

func (FRRRouterDriver) OSPFRemoveMTUIgnore(iface string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", fmt.Sprintf("interface %s", iface), "-c", "no ip ospf mtu-ignore"}}
}

// frrLabMap is the route-map a redistribution of connected, static or kernel
// routes goes through. The pod's own network and the cluster's routes are
// routes like any other to FRR: the map leaves out what leaves by eth0.
const frrLabMap = "kubendt-lab"

var frrLabMapRow = []string{"vtysh", "-c", "configure terminal", "-c", "route-map " + frrLabMap + " deny 10", "-c", "match interface eth0",
	"-c", "exit", "-c", "route-map " + frrLabMap + " permit 20"}

func frrOwnRoutes(source string) bool {
	return source == "connected" || source == "static" || source == "kernel"
}

// frrThroughLabMap puts the map's row ahead of a redistribution of the
// router's own routes.
func frrThroughLabMap(source string, rows [][]string) [][]string {
	if !frrOwnRoutes(source) {
		return rows
	}
	return append([][]string{frrLabMapRow}, rows...)
}

// frrRedistribute is a redistribute line with its metric, and the lab's map
// when filtered. Sent again it replaces the one there, metric and type
// included, on every daemon but bgpd.
func frrRedistribute(what string, r capabilities.Redistribution, filtered bool) string {
	line := "redistribute " + what
	if r.Metric != nil {
		line += fmt.Sprintf(" metric %d", *r.Metric)
	}
	if r.MetricType != 0 {
		line += fmt.Sprintf(" metric-type %d", r.MetricType)
	}
	if filtered && frrOwnRoutes(r.Source) {
		line += " route-map " + frrLabMap
	}
	return line
}

func (FRRRouterDriver) OSPFRedistribute(r capabilities.Redistribution) [][]string {
	return frrThroughLabMap(r.Source, [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", frrRedistribute(r.Source, r, true)}})
}

func (FRRRouterDriver) OSPFRemoveRedistribute(source string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", "no redistribute " + source}}
}

// frrOSPFIface applies interface-level OSPF lines (`ip ospf ...`).
func frrOSPFIface(iface string, lines ...string) [][]string {
	cmd := []string{"vtysh", "-c", "configure terminal", "-c", "interface " + iface}
	for _, l := range lines {
		cmd = append(cmd, "-c", l)
	}
	return [][]string{cmd}
}

// frrNoBFDProfile is a profile no action can make, its name has a dot. A
// daemon that drops a session's profile does not tell bfdd, and the session
// keeps the profile's timers; moved to a profile that is not there it goes
// back to bfdd's own at once, and then the line can go.
const frrNoBFDProfile = "kubendt.none"

// frrBFD is the lines that put BFD on an interface or a neighbour: the bfd
// line, which the profile one needs ahead of it, then the profile or, with
// none, what takes the session off the one it held. bare is "no <base>
// profile", which isisd wants with the profile's name.
func frrBFD(base, profile, bare string) []string {
	if profile != "" {
		return []string{base, base + " profile " + profile}
	}
	return []string{base, base + " profile " + frrNoBFDProfile, bare}
}

// frrIfaceBFD is the lines that put BFD on an interface for a protocol:
// the bfd line and the interface's own profile, which holds its timers once
// bfd_set_interface makes it and leaves the session on bfdd's own until then.
func frrIfaceBFD(base, iface string) []string {
	return []string{base, base + " profile " + capabilities.BFDInterfaceProfile(iface)}
}

func (FRRRouterDriver) OSPFSetBFD(iface string) [][]string {
	return frrOSPFIface(iface, frrIfaceBFD("ip ospf bfd", iface)...)
}

func (FRRRouterDriver) OSPFRemoveBFD(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf bfd")
}

func (FRRRouterDriver) OSPFSetCost(iface string, cost int) [][]string {
	return frrOSPFIface(iface, fmt.Sprintf("ip ospf cost %d", cost))
}

func (FRRRouterDriver) OSPFRemoveCost(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf cost")
}

func (FRRRouterDriver) OSPFSetPriority(iface string, priority int) [][]string {
	return frrOSPFIface(iface, fmt.Sprintf("ip ospf priority %d", priority))
}

func (FRRRouterDriver) OSPFRemovePriority(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf priority")
}

func (FRRRouterDriver) OSPFSetTimers(iface string, hello, dead int) [][]string {
	return frrOSPFIface(iface, fmt.Sprintf("ip ospf hello-interval %d", hello), fmt.Sprintf("ip ospf dead-interval %d", dead))
}

func (FRRRouterDriver) OSPFRemoveTimers(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf hello-interval", "no ip ospf dead-interval")
}

func (FRRRouterDriver) OSPFSetNetworkType(iface, networkType string) [][]string {
	return frrOSPFIface(iface, "ip ospf network "+networkType)
}

func (FRRRouterDriver) OSPFRemoveNetworkType(iface string) [][]string {
	return frrOSPFIface(iface, "no ip ospf network")
}

func frrOSPF(line string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf", "-c", line}}
}

// frrAreaType maps the Cisco names to FRR's: totally means no-summary.
func frrAreaType(areaType string) string {
	switch areaType {
	case "totally-stub":
		return "stub no-summary"
	case "totally-nssa":
		return "nssa no-summary"
	default:
		return areaType
	}
}

// A no-summary set on an area that is already stub or nssa only flips a
// flag in FRR, nothing withdraws the summaries until the next ABR run, so
// the area type is dropped and set again, which does schedule one.
func (FRRRouterDriver) OSPFSetAreaType(area, areaType string) [][]string {
	if !strings.HasPrefix(areaType, "totally-") {
		return frrOSPF("area " + area + " " + frrAreaType(areaType))
	}
	kind := strings.TrimPrefix(areaType, "totally-")
	return [][]string{{"sh", "-c",
		"vtysh -c 'configure terminal' -c 'router ospf' -c 'no area " + area + " " + kind + "' >/dev/null 2>&1; " +
			"vtysh -c 'configure terminal' -c 'router ospf' -c 'area " + area + " " + frrAreaType(areaType) + "'"}}
}

// Dropping the stub or nssa flag drops its no-summary with it.
func (FRRRouterDriver) OSPFRemoveAreaType(area, areaType string) [][]string {
	kind := "stub"
	if strings.HasSuffix(areaType, "nssa") {
		kind = "nssa"
	}
	return frrOSPF("no area " + area + " " + kind)
}

// frrRangePrefix writes the range with its host bits set. ospfd dies when a
// range summary collides in Link State ID with a more specific summary this
// router already originated (RFC 2328 E.3 in ospf_handle_summarylsa_lsId_chg,
// FRR 9.1 to 10.7.1); an ID with the host bits set is what appendix E gives
// a colliding summary anyway, receivers mask it, and FRR shows the range
// normalized in its running-config.
func frrRangePrefix(cidr string) string {
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil || ipnet.IP.To4() == nil {
		return cidr
	}
	ip := ipnet.IP.To4()
	for i := range ip {
		ip[i] |= ^ipnet.Mask[i]
	}
	ones, _ := ipnet.Mask.Size()
	return fmt.Sprintf("%s/%d", ip, ones)
}

func (FRRRouterDriver) OSPFAddAreaRange(area, cidr string) [][]string {
	return frrOSPF("area " + area + " range " + frrRangePrefix(cidr))
}

func (FRRRouterDriver) OSPFRemoveAreaRange(area, cidr string) [][]string {
	return frrOSPF("no area " + area + " range " + frrRangePrefix(cidr))
}

func (FRRRouterDriver) OSPFSetAuthentication(iface, authType, key string, keyID int) [][]string {
	if authType == "md5" {
		return frrOSPFIface(iface, "ip ospf authentication message-digest", fmt.Sprintf("ip ospf message-digest-key %d md5 %s", keyID, key))
	}
	return frrOSPFIface(iface, "ip ospf authentication", "ip ospf authentication-key "+key)
}

func (FRRRouterDriver) OSPFRemoveAuthentication(iface, authType string, keyID int) [][]string {
	if authType == "md5" {
		return frrOSPFIface(iface, "no ip ospf authentication", fmt.Sprintf("no ip ospf message-digest-key %d", keyID))
	}
	return frrOSPFIface(iface, "no ip ospf authentication", "no ip ospf authentication-key")
}

// ─── OSPF6Capable ────────────────────────────────────────────────────────────
// The process lives under `router ospf6`, the membership under the interface.

func frrOSPF6(line string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", line}}
}

func frrOSPF6Iface(iface string, lines ...string) [][]string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "interface " + iface}
	for _, l := range lines {
		argv = append(argv, "-c", l)
	}
	return [][]string{argv}
}

func (FRRRouterDriver) OSPF6SetRouterID(routerID string) [][]string {
	return frrOSPF6("ospf6 router-id " + routerID)
}

func (FRRRouterDriver) OSPF6RemoveRouterID() [][]string { return frrOSPF6("no ospf6 router-id") }

// FRR leaves an interface in the area it has when told another, with no
// error, so it leaves first: a second add moves the interface. The process
// is entered first, which makes it: an interface's area alone starts none.
func (FRRRouterDriver) OSPF6AddInterface(iface, area string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router ospf6", "-c", "interface " + iface, "-c", "no ipv6 ospf6 area", "-c", "ipv6 ospf6 area " + area}}
}

func (FRRRouterDriver) OSPF6RemoveInterface(iface, area string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 area "+area)
}

func (FRRRouterDriver) OSPF6PassiveInterface(iface string) [][]string {
	return frrOSPF6Iface(iface, "ipv6 ospf6 passive")
}

func (FRRRouterDriver) OSPF6RemovePassiveInterface(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 passive")
}

func (FRRRouterDriver) OSPF6SetBFD(iface string) [][]string {
	return frrOSPF6Iface(iface, frrIfaceBFD("ipv6 ospf6 bfd", iface)...)
}

func (FRRRouterDriver) OSPF6RemoveBFD(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 bfd")
}

func (FRRRouterDriver) OSPF6Redistribute(r capabilities.Redistribution) [][]string {
	return frrThroughLabMap(r.Source, frrOSPF6(frrRedistribute(r.Source, r, true)))
}

func (FRRRouterDriver) OSPF6RemoveRedistribute(source string) [][]string {
	return frrOSPF6("no redistribute " + source)
}

func (FRRRouterDriver) OSPF6OriginateDefault() [][]string {
	return frrOSPF6("default-information originate always")
}

func (FRRRouterDriver) OSPF6RemoveOriginateDefault() [][]string {
	return frrOSPF6("no default-information originate")
}

func (FRRRouterDriver) OSPF6MTUIgnore(iface string) [][]string {
	return frrOSPF6Iface(iface, "ipv6 ospf6 mtu-ignore")
}

func (FRRRouterDriver) OSPF6RemoveMTUIgnore(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 mtu-ignore")
}

func (FRRRouterDriver) OSPF6SetCost(iface string, cost int) [][]string {
	return frrOSPF6Iface(iface, fmt.Sprintf("ipv6 ospf6 cost %d", cost))
}

func (FRRRouterDriver) OSPF6RemoveCost(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 cost")
}

func (FRRRouterDriver) OSPF6SetPriority(iface string, priority int) [][]string {
	return frrOSPF6Iface(iface, fmt.Sprintf("ipv6 ospf6 priority %d", priority))
}

func (FRRRouterDriver) OSPF6RemovePriority(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 priority")
}

func (FRRRouterDriver) OSPF6SetTimers(iface string, hello, dead int) [][]string {
	return frrOSPF6Iface(iface, fmt.Sprintf("ipv6 ospf6 hello-interval %d", hello), fmt.Sprintf("ipv6 ospf6 dead-interval %d", dead))
}

func (FRRRouterDriver) OSPF6RemoveTimers(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 hello-interval", "no ipv6 ospf6 dead-interval")
}

func (FRRRouterDriver) OSPF6SetNetworkType(iface, networkType string) [][]string {
	return frrOSPF6Iface(iface, "ipv6 ospf6 network "+networkType)
}

func (FRRRouterDriver) OSPF6RemoveNetworkType(iface string) [][]string {
	return frrOSPF6Iface(iface, "no ipv6 ospf6 network")
}

// ospf6d takes one type over another as it stands, the summaries follow at
// once, so none of ospfd's dropping and setting again.
func (FRRRouterDriver) OSPF6SetAreaType(area, areaType string) [][]string {
	return frrOSPF6("area " + area + " " + frrAreaType(areaType))
}

func (FRRRouterDriver) OSPF6RemoveAreaType(area, areaType string) [][]string {
	kind := "stub"
	if strings.HasSuffix(areaType, "nssa") {
		kind = "nssa"
	}
	return frrOSPF6("no area " + area + " " + kind)
}

func (FRRRouterDriver) OSPF6AddAreaRange(area, cidr string) [][]string {
	return frrOSPF6("area " + area + " range " + cidr)
}

func (FRRRouterDriver) OSPF6RemoveAreaRange(area, cidr string) [][]string {
	return frrOSPF6("no area " + area + " range " + cidr)
}

// ─── RIPCapable ──────────────────────────────────────────────────────────────
// The same statements under `router rip` or `router ripng`, by family.

func frrRIP(v6 bool, line string) [][]string {
	router := "router rip"
	if v6 {
		router = "router ripng"
	}
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", router, "-c", line}}
}

// FRR names the v6 OSPF ospf6 on the redistribute line.
func frrRIPSource(source string, v6 bool) string {
	if source == "ospf" && v6 {
		return "ospf6"
	}
	return source
}

// A network statement takes an interface's name as it takes a prefix.
func (FRRRouterDriver) RIPAddInterface(iface string, v6 bool) [][]string {
	return frrRIP(v6, "network "+iface)
}

func (FRRRouterDriver) RIPRemoveInterface(iface string, v6 bool) [][]string {
	return frrRIP(v6, "no network "+iface)
}

func (FRRRouterDriver) RIPAddNetwork(network string, v6 bool) [][]string {
	return frrRIP(v6, "network "+network)
}

func (FRRRouterDriver) RIPRemoveNetwork(network string, v6 bool) [][]string {
	return frrRIP(v6, "no network "+network)
}

func (FRRRouterDriver) RIPPassiveInterface(iface string, v6 bool) [][]string {
	return frrRIP(v6, "passive-interface "+iface)
}

func (FRRRouterDriver) RIPRemovePassiveInterface(iface string, v6 bool) [][]string {
	return frrRIP(v6, "no passive-interface "+iface)
}

func (FRRRouterDriver) RIPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	return frrThroughLabMap(r.Source, frrRIP(v6, frrRedistribute(frrRIPSource(r.Source, v6), r, true)))
}

func (FRRRouterDriver) RIPRemoveRedistribute(source string, v6 bool) [][]string {
	return frrRIP(v6, "no redistribute "+frrRIPSource(source, v6))
}

func (FRRRouterDriver) RIPSetTimers(update, timeout, garbage int, v6 bool) [][]string {
	return frrRIP(v6, fmt.Sprintf("timers basic %d %d %d", update, timeout, garbage))
}

func (FRRRouterDriver) RIPRemoveTimers(v6 bool) [][]string {
	return frrRIP(v6, "no timers basic")
}

func (FRRRouterDriver) RIPOriginateDefault(v6 bool) [][]string {
	return frrRIP(v6, "default-information originate")
}

func (FRRRouterDriver) RIPRemoveOriginateDefault(v6 bool) [][]string {
	return frrRIP(v6, "no default-information originate")
}

// ─── BGPCapable ──────────────────────────────────────────────────────────────
// One process per router. `router bgp` with no AS enters the one configured
// and fails with "No BGP process is configured" otherwise, so only
// bgp_set_router carries the number.

func frrBGP(lines ...string) [][]string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "router bgp"}
	for _, l := range lines {
		argv = append(argv, "-c", l)
	}
	return [][]string{argv}
}

func frrBGPFamily(v6 bool, lines ...string) [][]string {
	return frrBGP(append([]string{frrFamily(v6)}, lines...)...)
}

// FRR names the v6 OSPF and RIP ospf6 and ripng on a redistribute line.
func frrV6Source(source string, v6 bool) string {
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

// FRR's RFC 8212 default drops every eBGP route that no policy allows,
// which a lab never wants, so the process starts with it off. Re-setting
// with another AS fails in FRR ("already running"); stop BGP first.
func (FRRRouterDriver) BGPSetRouter(as int, routerID string) [][]string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", fmt.Sprintf("router bgp %d", as), "-c", "no bgp ebgp-requires-policy"}
	if routerID != "" {
		argv = append(argv, "-c", "bgp router-id "+routerID)
	} else {
		argv = append(argv, "-c", "no bgp router-id")
	}
	return [][]string{argv}
}

// The process takes the bindings of its neighbours' policies with it and
// would leave their route-maps and prefix lists behind, so they are swept
// by their name.
func (FRRRouterDriver) BGPRemoveRouter() [][]string {
	return [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'no router bgp' && vtysh -c 'show running-config' | " +
		`awk '$1 == "route-map" && $2 ~ /^kubendt-.*-(in|out)$/ {print "route-map " $2} ` +
		`($1 == "ip" || $1 == "ipv6") && $2 == "prefix-list" && $3 ~ /^kubendt-.*-(in|out)$/ {print $1 " prefix-list " $3}' | sort -u | ` +
		`while read -r l; do vtysh -c 'configure terminal' -c "no $l"; done`}}
}

func (FRRRouterDriver) BGPSetTimers(keepalive, holdtime int) [][]string {
	return frrBGP(fmt.Sprintf("timers bgp %d %d", keepalive, holdtime))
}

func (FRRRouterDriver) BGPRemoveTimers() [][]string {
	return frrBGP("no timers bgp")
}

func frrFamily(v6 bool) string {
	if v6 {
		return "address-family ipv6 unicast"
	}
	return "address-family ipv4 unicast"
}

// frrOption is the line that sets an option, or the one that clears it when
// it was not given.
func frrOption(given bool, base, value string) string {
	if !given {
		return "no " + base
	}
	if value == "" {
		return base
	}
	return base + " " + value
}

// The options not given are cleared, so a second add replaces the first.
// FRR refuses the reflector line on an eBGP neighbour, the no form too: it
// goes ahead of the other options, and its clearing runs apart and may fail.
func (FRRRouterDriver) BGPAddNeighbor(n capabilities.BGPNeighbor) [][]string {
	x := "neighbor " + n.Address
	lines := []string{fmt.Sprintf("%s remote-as %d", x, n.RemoteAS), frrFamily(n.V6), x + " activate"}
	if n.RouteReflectorClient {
		lines = append(lines, x+" route-reflector-client")
	}
	lines = append(lines,
		frrOption(n.NextHopSelf, x+" next-hop-self", ""),
		frrOption(n.DefaultOriginate, x+" default-originate", ""),
		frrOption(n.UpdateSource != "", x+" update-source", n.UpdateSource),
		frrOption(n.Multihop > 0, x+" ebgp-multihop", fmt.Sprint(n.Multihop)),
		frrOption(n.Password != "", x+" password", n.Password),
	)
	if n.BFD {
		lines = append(lines, frrBFD(x+" bfd", n.BFDProfile, "no "+x+" bfd profile")...)
	} else {
		lines = append(lines, "no "+x+" bfd")
	}
	if n.RouteReflectorClient {
		return frrBGP(lines...)
	}
	clear := fmt.Sprintf("vtysh -c 'configure terminal' -c 'router bgp' -c '%s' -c 'no %s route-reflector-client' >/dev/null 2>&1 || true", frrFamily(n.V6), x)
	return append(frrBGP(lines...), []string{"sh", "-c", clear})
}

func frrPrefixList(v6 bool) string {
	if v6 {
		return "ipv6 prefix-list "
	}
	return "ip prefix-list "
}

// The neighbour takes its policies with it: FRR drops the bindings and
// would leave the route-maps and their prefix lists behind.
func (FRRRouterDriver) BGPRemoveNeighbor(neighbor string) [][]string {
	in, out := capabilities.BGPRouteMap(neighbor, false), capabilities.BGPRouteMap(neighbor, true)
	list := "no " + frrPrefixList(capabilities.IsIPv6(neighbor))
	return frrBGP("no neighbor "+neighbor, "no route-map "+in, "no route-map "+out, list+in, list+out)
}

func frrDirection(export bool) string {
	if export {
		return "out"
	}
	return "in"
}

// One permit entry with the set clauses, the ones not given cleared, then
// the binding in the neighbour's family. The route-map is never deleted on
// the way: a neighbour bound to a missing one drops every route. The first
// line changes nothing and fails on a neighbour that is not there.
// A filter is a prefix list the entry matches, not one bound to the
// neighbour, which bgpd would not read again when its lines change.
func (FRRRouterDriver) BGPSetPolicy(p capabilities.BGPPolicy) [][]string {
	name := p.RouteMap()
	list, match := frrPrefixList(p.V6)+name, "match ip address prefix-list"
	if p.V6 {
		match = "match ipv6 address prefix-list"
	}
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "router bgp", "-c", frrFamily(p.V6), "-c", "neighbor " + p.Neighbor + " activate"}
	rules := p.PrefixRules()
	if len(rules) > 0 {
		argv = append(argv, "-c", "no "+list)
	}
	for i, r := range rules {
		line := fmt.Sprintf("%s seq %d deny %s", list, (i+1)*5, r.Prefix)
		if r.Permit {
			line = fmt.Sprintf("%s seq %d permit %s", list, (i+1)*5, r.Prefix)
		}
		if r.Le > 0 {
			line += fmt.Sprintf(" le %d", r.Le)
		}
		argv = append(argv, "-c", line)
	}
	argv = append(argv, "-c", "route-map "+name+" permit 10", "-c", frrOption(len(rules) > 0, match, name), "-c", "no set as-path prepend")
	if p.LocalPreference != nil {
		argv = append(argv, "-c", fmt.Sprintf("set local-preference %d", *p.LocalPreference))
	} else {
		argv = append(argv, "-c", "no set local-preference")
	}
	if len(p.Prepend) > 0 {
		argv = append(argv, "-c", "set as-path prepend "+capabilities.ASPath(p.Prepend))
	}
	if p.MED != nil {
		argv = append(argv, "-c", fmt.Sprintf("set metric %d", *p.MED))
	} else {
		argv = append(argv, "-c", "no set metric")
	}
	// What it permits goes into the path of this colour to its next hop.
	if p.Color != 0 {
		argv = append(argv, "-c", fmt.Sprintf("set sr-te color %d", p.Color))
	} else if !p.Export && !p.V6 {
		argv = append(argv, "-c", "no set sr-te color")
	}
	argv = append(argv, "-c", "router bgp", "-c", frrFamily(p.V6), "-c", fmt.Sprintf("neighbor %s route-map %s %s", p.Neighbor, name, frrDirection(p.Export)))
	if len(rules) == 0 {
		argv = append(argv, "-c", "no "+list)
	}
	return [][]string{argv}
}

func (FRRRouterDriver) BGPRemovePolicy(neighbor string, export, v6 bool) [][]string {
	name := capabilities.BGPRouteMap(neighbor, export)
	return frrBGP(frrFamily(v6), fmt.Sprintf("no neighbor %s route-map %s %s", neighbor, name, frrDirection(export)), "no route-map "+name, "no "+frrPrefixList(v6)+name)
}

func (FRRRouterDriver) BGPAddNetwork(network string, v6 bool) [][]string {
	return frrBGPFamily(v6, "network "+network)
}

func (FRRRouterDriver) BGPRemoveNetwork(network string, v6 bool) [][]string {
	return frrBGPFamily(v6, "no network "+network)
}

// bgpd keeps the metric of a redistribute line sent again without one, and
// has no line that clears it alone: the redistribution is taken out first,
// only when it holds a metric, so a replay withdraws nothing.
func (FRRRouterDriver) BGPAddAggregate(prefix string, summaryOnly, v6 bool) [][]string {
	if summaryOnly {
		return frrBGPFamily(v6, "aggregate-address "+prefix+" summary-only")
	}
	return frrBGPFamily(v6, "aggregate-address "+prefix)
}

// bgpd fails on an aggregate that is not there, which is nothing to remove.
func (FRRRouterDriver) BGPRemoveAggregate(prefix string, v6 bool) [][]string {
	return [][]string{{"sh", "-c", "vtysh -c 'configure terminal' -c 'router bgp' -c '" + frrFamily(v6) + "' -c 'no aggregate-address " + prefix + "' >/dev/null 2>&1 || true"}}
}

func (FRRRouterDriver) BGPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	what := frrV6Source(r.Source, v6)
	line := frrRedistribute(what, r, true)
	if r.Metric != nil {
		return frrThroughLabMap(r.Source, frrBGPFamily(v6, line))
	}
	family := "vtysh -c 'configure terminal' -c 'router bgp' -c '" + frrFamily(v6) + "' -c '"
	return frrThroughLabMap(r.Source, [][]string{{"sh", "-c",
		"if vtysh -c 'show running-config' | awk -v f=' " + frrFamily(v6) + "' -v l='  redistribute " + what + " metric ' " +
			"'/^ address-family /{in_f = ($0 == f)} in_f && index($0, l) == 1 {m = 1} END{exit !m}'; then " +
			family + "no redistribute " + what + "'; fi; " + family + line + "'"}})
}

func (FRRRouterDriver) BGPRemoveRedistribute(source string, v6 bool) [][]string {
	return frrBGPFamily(v6, "no redistribute "+frrV6Source(source, v6))
}

// ─── ISISCapable ─────────────────────────────────────────────────────────────
// One process, `router isis kubendt`, since FRR wants a tag and VyOS has
// none. Interface parameters need the interface in IS-IS first (the YANG
// model refuses them otherwise), and stopping the process leaves every
// interface line in place, so the stop sweeps them, parameters first.

const frrISISTag = "kubendt"

func frrISIS(lines ...string) [][]string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "router isis " + frrISISTag}
	for _, l := range lines {
		argv = append(argv, "-c", l)
	}
	return [][]string{argv}
}

func frrISISIface(iface string, lines ...string) [][]string {
	argv := []string{"vtysh", "-c", "configure terminal", "-c", "interface " + iface}
	for _, l := range lines {
		argv = append(argv, "-c", l)
	}
	return [][]string{argv}
}

// FRR says level-2-only where the others say level-2.
func frrISISLevel(level string) string {
	if level == "level-2" {
		return "level-2-only"
	}
	return level
}

func (FRRRouterDriver) ISISSetRouter(net, level string) [][]string {
	mtu := fmt.Sprintf("lsp-mtu %d", capabilities.ISISLSPMTU)
	if level == "" {
		return frrISIS("net "+net, mtu, "no is-type")
	}
	return frrISIS("net "+net, mtu, "is-type "+frrISISLevel(level))
}

func (FRRRouterDriver) ISISRemoveRouter() [][]string {
	return [][]string{{"sh", "-c",
		"vtysh -c 'configure terminal' -c 'no router isis " + frrISISTag + "'; " +
			"for p in '^ isis ' '^ (ip|ipv6) router isis '; do " +
			"vtysh -c 'show running-config' | awk -v p=\"$p\" '/^interface /{i=$2} $0 ~ p {print i\" \"$0}' | " +
			"while read -r i l; do vtysh -c 'configure terminal' -c \"interface $i\" -c \"no $l\"; done; done"}}
}

// The wanted family joins first so the interface holds the area tag before
// the other family is cleared.
func (FRRRouterDriver) ISISAddInterface(iface, level string, v4, v6 bool) [][]string {
	var lines []string
	if v4 {
		lines = append(lines, "ip router isis "+frrISISTag)
	}
	if v6 {
		lines = append(lines, "ipv6 router isis "+frrISISTag)
	}
	if !v4 {
		lines = append(lines, "no ip router isis "+frrISISTag)
	}
	if !v6 {
		lines = append(lines, "no ipv6 router isis "+frrISISTag)
	}
	if level == "" {
		lines = append(lines, "no isis circuit-type")
	} else {
		lines = append(lines, "isis circuit-type "+frrISISLevel(level))
	}
	return append(frrISISIface(iface, lines...), []string{"sh", "-c", frrHasISISLine(" mpls-te on") + " || exit 0; " + frrLinkParams(iface)})
}

// Only when the interface is in IS-IS, since the parameter lines fail on
// one that is not; nothing to do then.
func (FRRRouterDriver) ISISRemoveInterface(iface string) [][]string {
	return [][]string{{"sh", "-c",
		"if vtysh -c 'show running-config' | awk -v i=" + iface + " '$0==\"interface \"i{f=1;next} /^exit/{f=0} f && / router isis /{m=1} END{exit !m}'; then " +
			"vtysh -c 'configure terminal' -c 'interface " + iface + "' -c 'no isis passive' -c 'no isis metric' -c 'no isis circuit-type' -c 'no isis network point-to-point' " +
			"-c 'no isis hello-interval' -c 'no isis hello-multiplier' -c 'no isis password' " +
			"-c 'no ip router isis " + frrISISTag + "' -c 'no ipv6 router isis " + frrISISTag + "'; fi"}}
}

func (FRRRouterDriver) ISISPassiveInterface(iface string) [][]string {
	return frrISISIface(iface, "isis passive")
}

func (FRRRouterDriver) ISISRemovePassiveInterface(iface string) [][]string {
	return frrISISIface(iface, "no isis passive")
}

func (FRRRouterDriver) ISISSetMetric(iface string, metric int) [][]string {
	return frrISISIface(iface, fmt.Sprintf("isis metric %d", metric))
}

func (FRRRouterDriver) ISISRemoveMetric(iface string) [][]string {
	return frrISISIface(iface, "no isis metric")
}

// Broadcast is FRR's default and has no keyword of its own.
func (FRRRouterDriver) ISISSetNetworkType(iface, networkType string) [][]string {
	if networkType == "point-to-point" {
		return frrISISIface(iface, "isis network point-to-point")
	}
	return frrISISIface(iface, "no isis network point-to-point")
}

func (FRRRouterDriver) ISISRemoveNetworkType(iface string) [][]string {
	return frrISISIface(iface, "no isis network point-to-point")
}

func frrISISFamily(v6 bool) string {
	if v6 {
		return "ipv6"
	}
	return "ipv4"
}

// isisd takes `isis bfd` on an interface outside IS-IS with a note and does
// nothing with it, where its other interface settings fail: so does this.
func (FRRRouterDriver) ISISSetBFD(iface string) [][]string {
	set := "vtysh -c 'configure terminal' -c 'interface " + iface + "'"
	for _, l := range frrIfaceBFD("isis bfd", iface) {
		set += " -c '" + l + "'"
	}
	return [][]string{{"sh", "-c",
		"vtysh -c 'show running-config' | awk -v i=" + iface + ` '$0=="interface "i{f=1;next} /^exit/{f=0} f && / router isis /{m=1} END{exit !m}' || ` +
			"{ echo '" + iface + " is not in IS-IS'; exit 1; }; " + set}}
}

// The profile line first: isisd keeps it when only the bfd line goes.
func (FRRRouterDriver) ISISRemoveBFD(iface string) [][]string {
	return frrISISIface(iface, "no isis bfd profile "+capabilities.BFDInterfaceProfile(iface), "no isis bfd")
}

// Without the lab's map: isisd has no match by interface, the map would
// leave every route out.
func (FRRRouterDriver) ISISRedistribute(r capabilities.Redistribution, level string, v6 bool) [][]string {
	return frrISIS(frrRedistribute(frrISISFamily(v6)+" "+frrV6Source(r.Source, v6)+" "+level, r, false))
}

func (FRRRouterDriver) ISISRemoveRedistribute(source, level string, v6 bool) [][]string {
	return frrISIS("no redistribute " + frrISISFamily(v6) + " " + frrV6Source(source, v6) + " " + level)
}

// Always, as with OSPF: the default goes out whether the router has one or not.
func (FRRRouterDriver) ISISOriginateDefault(level string, v6 bool) [][]string {
	return frrISIS("default-information originate " + frrISISFamily(v6) + " " + level + " always")
}

func (FRRRouterDriver) ISISRemoveOriginateDefault(level string, v6 bool) [][]string {
	return frrISIS("no default-information originate " + frrISISFamily(v6) + " " + level)
}

func (FRRRouterDriver) ISISSetOverloadBit() [][]string { return frrISIS("set-overload-bit") }

func (FRRRouterDriver) ISISRemoveOverloadBit() [][]string { return frrISIS("no set-overload-bit") }

func (FRRRouterDriver) ISISSetTimers(iface string, hello, multiplier int) [][]string {
	return frrISISIface(iface, fmt.Sprintf("isis hello-interval %d", hello), fmt.Sprintf("isis hello-multiplier %d", multiplier))
}

func (FRRRouterDriver) ISISRemoveTimers(iface string) [][]string {
	return frrISISIface(iface, "no isis hello-interval", "no isis hello-multiplier")
}

// FRR says clear where the actions say plain.
func frrISISKey(authType, key string) string {
	if authType == "md5" {
		return "md5 " + key
	}
	return "clear " + key
}

func (FRRRouterDriver) ISISSetAuthentication(iface, authType, key string) [][]string {
	return frrISISIface(iface, "isis password "+frrISISKey(authType, key))
}

func (FRRRouterDriver) ISISRemoveAuthentication(iface string) [][]string {
	return frrISISIface(iface, "no isis password")
}

func (FRRRouterDriver) ISISSetAreaAuthentication(level, authType, key string) [][]string {
	return frrISIS(capabilities.ISISAreaPassword(level) + " " + frrISISKey(authType, key))
}

func (FRRRouterDriver) ISISRemoveAreaAuthentication(level string) [][]string {
	return frrISIS("no " + capabilities.ISISAreaPassword(level))
}

// ─── Inspections ─────────────────────────────────────────────────────────────
// Every read goes through vtysh in JSON; the routing table comes from zebra
// rather than `ip route`, since it carries the protocol and the distance.

func (FRRRouterDriver) Vtysh(namespace, pod, command string) ([]byte, error) {
	out, err := executor.ExecAndGet(namespace, pod, []string{"vtysh", "-c", command})
	return out, capabilities.VtyshError(out, err)
}

func (d FRRRouterDriver) Routes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRRoutes(d, namespace, pod)
}

func (d FRRRouterDriver) OSPFNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPFNeighbors(d, namespace, pod)
}

func (d FRRRouterDriver) OSPFInterfaces(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPFInterfaces(d, namespace, pod)
}

func (d FRRRouterDriver) OSPF6Neighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPF6Neighbors(d, namespace, pod)
}

func (d FRRRouterDriver) OSPF6Interfaces(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRROSPF6Interfaces(d, namespace, pod)
}

func (d FRRRouterDriver) RIPRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRRIPRoutes(d, namespace, pod)
}

func (d FRRRouterDriver) BGPSummary(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBGPSummary(d, namespace, pod)
}

func (d FRRRouterDriver) BGPRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBGPRoutes(d, namespace, pod)
}

// ─── BFDCapable ──────────────────────────────────────────────────────────────
// A profile is written whole. One that is in use changes its sessions as
// they run, and one that goes leaves them on bfdd's own timers. An
// interface's timers are a profile of its own, which its sessions name
// whether it is there or not.

func (d FRRRouterDriver) BFDSetInterface(iface string, t capabilities.BFDTimers) [][]string {
	return d.BFDSetProfile(capabilities.BFDProfile{Name: capabilities.BFDInterfaceProfile(iface), Transmit: t.Transmit, Receive: t.Receive, Multiplier: t.Multiplier})
}

func (d FRRRouterDriver) BFDRemoveInterface(iface string) [][]string {
	return d.BFDRemoveProfile(capabilities.BFDInterfaceProfile(iface))
}

func (FRRRouterDriver) BFDSetProfile(p capabilities.BFDProfile) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "profile " + p.Name,
		"-c", frrOption(p.Transmit > 0, "transmit-interval", fmt.Sprint(p.Transmit)),
		"-c", frrOption(p.Receive > 0, "receive-interval", fmt.Sprint(p.Receive)),
		"-c", frrOption(p.Multiplier > 0, "detect-multiplier", fmt.Sprint(p.Multiplier))}}
}

func (FRRRouterDriver) BFDRemoveProfile(name string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "bfd", "-c", "no profile " + name}}
}

func (d FRRRouterDriver) BFDPeers(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRBFDPeers(d, namespace, pod)
}

// ─── PIMCapable ──────────────────────────────────────────────────────────────

var _ capabilities.PIMCapable = (*FRRRouterDriver)(nil)
var _ capabilities.PIMInspector = (*FRRRouterDriver)(nil)

func frrPIMIface(iface string, lines ...string) [][]string {
	cmd := []string{"vtysh", "-c", "configure terminal", "-c", "interface " + iface}
	for _, l := range lines {
		cmd = append(cmd, "-c", l)
	}
	return [][]string{cmd}
}

// IGMP goes with PIM wherever a host can be, so a member is heard on any
// of the router's networks. A loopback has none behind it.
func (FRRRouterDriver) PIMAddInterface(iface string) [][]string {
	if capabilities.IsLoopback(iface) {
		return frrPIMIface(iface, "ip pim")
	}
	return frrPIMIface(iface, "ip pim", "ip igmp")
}

func (FRRRouterDriver) PIMRemoveInterface(iface string) [][]string {
	if capabilities.IsLoopback(iface) {
		return frrPIMIface(iface, "no ip pim")
	}
	return frrPIMIface(iface, "no ip igmp", "no ip pim")
}

func (FRRRouterDriver) PIMSetRP(rp, groups string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router pim", "-c", "rp " + rp + " " + groups}}
}

func (FRRRouterDriver) PIMRemoveRP(rp, groups string) [][]string {
	return [][]string{{"vtysh", "-c", "configure terminal", "-c", "router pim", "-c", "no rp " + rp + " " + groups}}
}

func (d FRRRouterDriver) PIMNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRPIMNeighbors(d, namespace, pod)
}

func (d FRRRouterDriver) PIMRendezvousPoints(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRPIMRendezvousPoints(d, namespace, pod)
}

func (d FRRRouterDriver) IGMPGroups(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRIGMPGroups(d, namespace, pod)
}

func (d FRRRouterDriver) MulticastRoutes(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRMulticastRoutes(d, namespace, pod)
}

func (d FRRRouterDriver) ISISNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRISISNeighbors(d, namespace, pod)
}

// ─── RouterAdvertCapable ─────────────────────────────────────────────────────
// zebra advertises, with no daemon of its own, and says nothing of a change
// until its next turn, up to ten minutes away. An interface is written with
// its advertising stopped and started again in the same run, so the hosts
// hear the new one at once, with no gap in their default route.

// frrRA stops the advertising of an interface, takes out the prefixes its
// running-config holds, there being no line that clears them all, and
// applies lines.
func frrRA(iface string, lines ...string) [][]string {
	script := "set -- vtysh -c 'configure terminal' -c 'interface " + iface + "' -c 'ipv6 nd suppress-ra'; " +
		"for p in $(vtysh -c 'show running-config' | awk -v i=" + iface + ` '$1 == "interface" { on = ($2 == i) } $0 == "exit" { on = 0 } on && $2 == "nd" && $3 == "prefix" { print $4 }'); do ` +
		`set -- "$@" -c "no ipv6 nd prefix $p"; done; "$@"`
	for _, l := range lines {
		script += " -c '" + l + "'"
	}
	return [][]string{{"sh", "-c", script}}
}

func (FRRRouterDriver) RAAddInterface(ra capabilities.RouterAdvert) [][]string {
	var lines []string
	for _, p := range ra.Prefixes {
		if ra.Lifetime > 0 {
			p += fmt.Sprintf(" %d %d", ra.Lifetime, ra.Lifetime)
		}
		lines = append(lines, "ipv6 nd prefix "+p)
	}
	lines = append(lines, frrOption(ra.Interval > 0, "ipv6 nd ra-interval", fmt.Sprint(ra.Interval)), "no ipv6 nd suppress-ra")
	return frrRA(ra.Iface, lines...)
}

func (FRRRouterDriver) RARemoveInterface(iface string) [][]string {
	return frrRA(iface, "no ipv6 nd ra-interval")
}

func (d FRRRouterDriver) RouterAdverts(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRRouterAdverts(d, namespace, pod)
}

// ─── VRRPCapable ─────────────────────────────────────────────────────────────
// vrrpd runs a group once it finds a macvlan with the group's MAC on the
// interface, and makes none itself. The driver does, with the addresses on
// it, and vrrpd holds it down on a backup.

// frrVRRPVersion is the version VyOS speaks unless its whole router is told
// otherwise. FRR's own is 3, and two versions on a LAN never agree.
const frrVRRPVersion = "2"

// frrARPOnly writes, on the interface a group rides on, what keeps the
// interface itself from answering ARP for the group's addresses with its
// own MAC, which it would on a backup, and from asking with them as source.
func frrARPOnly(on bool) string {
	ignore, announce := "0", "0"
	if on {
		ignore, announce = "1", "2"
	}
	return `c=/proc/sys/net/ipv4/conf/$i; [ ! -e $c ] || { echo ` + ignore + ` > $c/arp_ignore && echo ` + announce + ` > $c/arp_announce; }`
}

// VRRPAddGroup makes the macvlan if it is not there, sets its addresses to
// the group's and writes the group's lines, new addresses before the old
// ones go: a group sent again as it was changes nothing and loses no packet.
func (FRRRouterDriver) VRRPAddGroup(g capabilities.VRRPGroup) [][]string {
	v := fmt.Sprint(g.VRID)
	lines := []string{
		"vrrp " + v + " version " + frrVRRPVersion,
		frrOption(g.Priority > 0, "vrrp "+v+" priority", fmt.Sprint(g.Priority)),
		frrOption(g.Interval > 0, "vrrp "+v+" advertisement-interval", fmt.Sprint(g.Interval*1000)),
		"vrrp " + v + " preempt",
	}
	if g.NoPreempt {
		lines[3] = "no " + lines[3]
	}
	script := "i=" + g.Iface + " n=" + capabilities.VRRPInterfaceName(g.Iface, g.VRID) + " v=" + v + ` want=" ` + strings.Join(g.Addresses, " ") + ` "; ` +
		`ip link show $n >/dev/null 2>&1 || { ip link add $n link $i type macvlan mode bridge && ip link set $n addrgenmode random && ip link set $n address ` + capabilities.VRRPVirtualMAC(g.VRID) + `; } || ` +
		`{ ip link del $n 2>/dev/null; echo "no interface for the group could be made on $i: it is a macvlan, which the worker's kernel has to offer (modprobe macvlan)"; exit 1; }; ` +
		`for a in $want; do ip addr replace $a/32 dev $n || exit 1; done; ` +
		`for a in $(ip -4 -o addr show dev $n | awk '{ print $4 }'); do case $want in *" ${a%/*} "*) ;; *) ip addr del $a dev $n;; esac; done; ` +
		`ip link set $n up || exit 1; ` + frrARPOnly(true) + ` || { echo "arp_ignore and arp_announce could not be written for $i"; exit 1; }; ` +
		`old=$(vtysh -c 'show running-config' | awk -v i=$i -v v=$v '$1 == "interface" { on = ($2 == i) } $0 == "exit" { on = 0 } on && $1 == "vrrp" && $2 == v && $3 == "ip" { print $4 }'); ` +
		`set -- vtysh -c 'configure terminal' -c "interface $i"`
	for _, l := range lines {
		script += " -c '" + l + "'"
	}
	script += `; for a in $want; do set -- "$@" -c "vrrp $v ip $a"; done; ` +
		`for a in $old; do case $want in *" $a "*) ;; *) set -- "$@" -c "no vrrp $v ip $a";; esac; done; "$@"`
	return [][]string{{"sh", "-c", script}}
}

// VRRPRemoveGroup undoes it all, and what was written on the interface when
// no other group rides on it.
func (FRRRouterDriver) VRRPRemoveGroup(iface string, vrid int) [][]string {
	return [][]string{{"sh", "-c", "i=" + iface + " n=" + capabilities.VRRPInterfaceName(iface, vrid) + "; " +
		fmt.Sprintf(`vtysh -c 'configure terminal' -c "interface $i" -c 'no vrrp %d' || exit 1; `, vrid) +
		`ip link del $n 2>/dev/null; ` +
		`ip -o link show type macvlan 2>/dev/null | awk -v p="@$i:" 'index($2, p) && /link\/ether 00:00:5e:00:01:/ { found = 1 } END { exit !found }' || { ` + frrARPOnly(false) + `; }`}}
}

func (d FRRRouterDriver) VRRPGroups(namespace, pod string) (capabilities.Rows, error) {
	return capabilities.FRRVRRPGroups(d, namespace, pod)
}

// vrrpd keeps its role through an interface that goes down and takes the
// addresses back as it returns, whatever no_preempt says. So an interface's
// groups are shut down after it and started after it is up, as backups.
func frrVRRPShut(iface, line string) []string {
	return []string{"sh", "-c", "i=" + iface + `; [ -S /var/run/frr/vrrpd.vty ] || exit 0; ` +
		`vtysh -c 'show running-config' | awk -v i=$i '$1 == "interface" { name = $2; on = ($2 == i || index($2, i ".") == 1) } $0 == "exit" { on = 0 } on && $1 == "vrrp" && !seen[name " " $2]++ { print name, $2 }' | ` +
		`while read -r name v; do vtysh -c 'configure terminal' -c "interface $name" -c "` + line + `" >/dev/null || { echo "VRRP group $v of $name did not follow its interface"; exit 1; }; done`}
}

func (d FRRRouterDriver) LinkDown(iface string) [][]string {
	return append(d.L2Base.LinkDown(iface), frrVRRPShut(iface, "vrrp $v shutdown"))
}

func (d FRRRouterDriver) LinkUp(iface string) [][]string {
	return append(d.L2Base.LinkUp(iface), frrVRRPShut(iface, "no vrrp $v shutdown"))
}

// LinkBandwidthCommands tells zebra each interface's bandwidth in one vtysh
// call. OSPF's cost follows it unless a cost is set by hand. FRR takes whole
// Mbit/s, so a serial's 1544 kbit/s is told as 2.
func (FRRRouterDriver) LinkBandwidthCommands(kbit map[string]int) [][]string {
	if len(kbit) == 0 {
		return nil
	}
	ifaces := make([]string, 0, len(kbit))
	for iface := range kbit {
		ifaces = append(ifaces, iface)
	}
	sort.Strings(ifaces)
	argv := []string{"vtysh", "-c", "configure terminal"}
	for _, iface := range ifaces {
		line := "no bandwidth"
		if kbit[iface] > 0 {
			line = fmt.Sprintf("bandwidth %d", frrBandwidthMbit(kbit[iface]))
		}
		argv = append(argv, "-c", "interface "+iface, "-c", line)
	}
	return [][]string{argv}
}

// frrBandwidthMbit rounds a speed to the whole Mbit/s zebra takes, 1 to 100000.
func frrBandwidthMbit(kbit int) int {
	return min(max((kbit+500)/1000, 1), 100000)
}

// Shells: vtysh, the FRR console.
func (FRRRouterDriver) Shells() []drivers_meta.ShellSpec {
	return []drivers_meta.ShellSpec{{Mode: "vtysh", Label: "vtysh console", Command: []string{"vtysh"}}}
}

var _ drivers_meta.KnownImagesProvider = (*FRRRouterDriver)(nil)

// KnownImages is the FRR release the driver was tried with; another one
// deploys with a warning, since vtysh syntax and daemons move between them.
func (FRRRouterDriver) KnownImages() []string {
	return []string{"quay.io/frrouting/frr:10.7.1"}
}
