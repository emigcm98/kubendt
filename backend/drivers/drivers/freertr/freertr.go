package freertr

import (
	"fmt"
	"hash/fnv"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

// FreeRtrRouterDriver is freeRtr as a router node: a router process in a
// container that forwards for itself, with the pod's interfaces handed to it
// by the image's entrypoint and a configuration of its own. Every action is
// lines of its CLI through its HTTP API, in the vrf the entrypoint puts the
// lab in.
type FreeRtrRouterDriver struct {
	drivers_meta.Meta
	executor.ExecutorMeta
}

func NewFreeRtrRouterDriver() *FreeRtrRouterDriver {
	return &FreeRtrRouterDriver{
		Meta:         drivers_meta.NewMeta("FreeRtrRouterDriver", "router"),
		ExecutorMeta: executor.NewExecutorMeta(executor.FreeRtrConfigExecutorName),
	}
}

var _ capabilities.L2Capable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.MACSetter = (*FreeRtrRouterDriver)(nil)
var _ capabilities.L3Capable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.DefaultRoute6Remover = (*FreeRtrRouterDriver)(nil)
var _ capabilities.LoopbackCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.SubinterfaceCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.InterfaceInspector = (*FreeRtrRouterDriver)(nil)
var _ capabilities.RouteInspector = (*FreeRtrRouterDriver)(nil)
var _ capabilities.NeighborInspector = (*FreeRtrRouterDriver)(nil)
var _ actions.ActionDecliner = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.GuestDataplaneProvider = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.GuestMTUSetter = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.NodeReader = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.StaticRouteKeeper = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.InterfaceNameConstrainer = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.GuestInterfaceMapper = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.KnownImagesProvider = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.ShellProvider = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceInspector = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.EffectiveSingleInterfaceInspector = (*FreeRtrRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceStateInspector = (*FreeRtrRouterDriver)(nil)

// freertrVRF is the vrf the image's entrypoint puts every interface in.
const freertrVRF = "v1"

// GuestDataplane: the router reads the pod's interfaces for itself, and the
// pod's kernel holds none of its addresses.
func (FreeRtrRouterDriver) GuestDataplane() bool { return true }

func (FreeRtrRouterDriver) KnownImages() []string {
	return []string{"ghcr.io/emigcm98/kubendt-freertr:26.12.18-2"}
}

// ReadinessProbeCommands: the router answers its API once it has read its
// configuration, a second or two after it starts.
func (FreeRtrRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	return drivers_meta.ReadinessProbeSpec{
		Command:             []string{"sh", "-c", "wget -q -T 2 -O - " + executor.FreeRtrAPI + "exec/show+version+number | grep -q '^[0-9]'"},
		InitialDelaySeconds: 2,
		PeriodSeconds:       2,
		TimeoutSeconds:      4,
		FailureThreshold:    60,
	}
}

var freertrIfaceNameRe = regexp.MustCompile(`^ethernet[1-9]\d{0,2}$`)

// InterfaceNameConstraints: a link's interface carries the router's own name
// for it. ethernet0 is the pod's eth0, which is no link's.
func (FreeRtrRouterDriver) InterfaceNameConstraints() drivers_meta.InterfaceNameConstraints {
	return drivers_meta.InterfaceNameConstraints{
		Pattern:      freertrIfaceNameRe,
		PatternHuman: "ethernetN, as the router names it (e.g. ethernet1, ethernet12)",
		Template:     "ethernet%d",
		First:        1,
	}
}

var freertrOldLinkRe = regexp.MustCompile(`^eth([1-9]\d*(\.\d+)?)$`)

// GuestInterface passes an action's interface on as it comes, the driver
// writes the router's name itself. An ethN is refused: the router would take
// it for short of ethernetN, and what the driver reads would not find it.
// So is ethernet0, the pod's eth0 past the guard that keeps actions off it.
func (FreeRtrRouterDriver) GuestInterface(namespace, podName, podInterface string) (string, error) {
	if m := freertrOldLinkRe.FindStringSubmatch(podInterface); m != nil {
		return "", fmt.Errorf("interface %q is ethernet%s on a freeRtr node", podInterface, m[1])
	}
	if podInterface == "ethernet0" || strings.HasPrefix(podInterface, "ethernet0.") {
		return "", fmt.Errorf("interface %q is the pod's own, eth0 to the platform", podInterface)
	}
	return podInterface, nil
}

// Shells: the router's CLI on the local port the entrypoint opens for it.
func (FreeRtrRouterDriver) Shells() []drivers_meta.ShellSpec {
	return []drivers_meta.ShellSpec{{Mode: "freertr", Label: "freeRtr CLI", Command: []string{"telnet", "127.0.0.1", "2323"}, Leave: "end\n"}}
}

// freertrDeclined is what freeRtr has no way to do, and why. Its OSPF knows
// no network statement and no passive by default, which belong to a process
// that keeps rules: here an interface joins and is made passive on its own.
var freertrDeclined = func() map[string]string {
	const (
		blackhole = "freeRtr has no route that discards what it matches"
		byNetwork = "freeRtr runs OSPF by interface, with ospf_add_interface"
		passive   = "freeRtr has no passive by default, ospf_passive_interface makes one interface passive"
		mtu       = "freeRtr's OSPF always checks a neighbour's MTU"
		arange    = "freeRtr's OSPF has no area range"
		profile   = "freeRtr keeps BFD timers on the interface, with bfd_set_interface"
		ripIface  = "freeRtr runs RIP by interface, with rip_add_interface"
		ripTimers = "freeRtr keeps RIP's timers on each interface and has none for the process"
		ripRoute  = "freeRtr originates RIP's default route from an interface and has no setting for the process"
		ldpID     = "freeRtr runs LDP by interface, each speaking from its own address, with ldp_add_interface"
	)
	declined := map[string]string{
		"add_blackhole_route": blackhole, "remove_blackhole_route": blackhole,
		"ospf_add_network": byNetwork, "ospf_remove_network": byNetwork,
		"ospf_passive_default": passive, "ospf_remove_passive_default": passive, "ospf_no_passive": passive, "ospf_remove_no_passive": passive,
	}
	for _, ospf := range []string{"ospf_", "ospf6_"} {
		declined[ospf+"mtu_ignore"], declined[ospf+"remove_mtu_ignore"] = mtu, mtu
		declined[ospf+"add_area_range"], declined[ospf+"remove_area_range"] = arange, arange
	}
	declined["bfd_set_profile"], declined["bfd_remove_profile"] = profile, profile
	declined["rip_add_network"], declined["rip_remove_network"] = ripIface, ripIface
	declined["rip_set_timers"], declined["rip_remove_timers"] = ripTimers, ripTimers
	declined["rip_originate_default"], declined["rip_remove_originate_default"] = ripRoute, ripRoute
	declined["ldp_set_router"] = ldpID
	return declined
}()

func (FreeRtrRouterDriver) DeclinesAction(actionType string) string {
	return freertrDeclined[actionType]
}

// ─── Names and addresses ─────────────────────────────────────────────────────

// freertrFirstLink is the link an action is planned on without the node.
const freertrFirstLink = "ethernet1"

// freertrIface is the router's name for an interface. A link's is the same
// on both sides (ethernet1, ethernet1.10 its VLAN subinterface), the pod's
// eth0 is ethernet0, lo is loopback0 and the loopbacks an action adds go
// from loopback1, dum0 the first.
func freertrIface(name string) string {
	switch {
	case name == "lo":
		return "loopback0"
	case name == "eth0":
		return "ethernet0"
	case capabilities.IsLoopbackName(name):
		n, _ := strconv.Atoi(strings.TrimPrefix(name, "dum"))
		return "loopback" + strconv.Itoa(n+1)
	}
	return name
}

// freertrPodIface is the name the platform knows an interface of the router by.
func freertrPodIface(name string) string {
	if name == "ethernet0" {
		return "eth0"
	}
	if rest, ok := strings.CutPrefix(name, "loopback"); ok {
		n, err := strconv.Atoi(rest)
		switch {
		case err != nil:
			return name
		case n == 0:
			return "lo"
		}
		return "dum" + strconv.Itoa(n-1)
	}
	return name
}

func freertrFamily(v6 bool) string {
	if v6 {
		return "ipv6"
	}
	return "ipv4"
}

// freertrParse reads an address with or without its prefix length, a bare
// one as a host's.
func freertrParse(cidr string) (netip.Prefix, bool) {
	cidr = strings.TrimSpace(cidr)
	if p, err := netip.ParsePrefix(cidr); err == nil {
		return p, true
	}
	if a, err := netip.ParseAddr(cidr); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

// freertrMasked is an address and its mask as the router's CLI takes them
// everywhere, "10.0.0.1 255.255.255.0": its API cannot carry a "/24".
func freertrMasked(addr netip.Addr, bits int) string {
	return addr.String() + " " + net.IP(net.CIDRMask(bits, addr.BitLen())).String()
}

// freertrHeld reads back an address and mask the router's config shows. It
// writes IPv6 its own way, so held addresses are compared parsed.
func freertrHeld(text string) (netip.Prefix, bool) {
	f := strings.Fields(text)
	if len(f) < 2 {
		return netip.Prefix{}, false
	}
	addr, err := netip.ParseAddr(f[0])
	mask := net.ParseIP(f[1])
	if err != nil || mask == nil {
		return netip.Prefix{}, false
	}
	if addr.Is4() {
		mask = mask.To4()
	}
	ones, _ := net.IPMask(mask).Size()
	return netip.PrefixFrom(addr, ones), true
}

// A configuration row: the line that enters a mode and the ones inside it.
func freertrRow(lines ...string) []string {
	return []string{strings.Join(lines, executor.FreeRtrLineSep)}
}

func freertrIn(iface string, lines ...string) [][]string {
	if len(lines) == 0 {
		return nil
	}
	return [][]string{freertrRow(append([]string{"interface " + freertrIface(iface)}, lines...)...)}
}

// ─── L2 ──────────────────────────────────────────────────────────────────────

func (FreeRtrRouterDriver) LinkDown(iface string) [][]string {
	return freertrIn(iface, "shutdown")
}

func (FreeRtrRouterDriver) LinkUp(iface string) [][]string {
	return freertrIn(iface, "no shutdown")
}

// An interface that has addresses takes its MAC through CommandsFromNode.
func (FreeRtrRouterDriver) SetMAC(iface, mac string) [][]string {
	return freertrIn(iface, "macaddr "+mac)
}

// GuestMTUCommands sets the MTU the router sends with on an interface; the
// pod's own interface is set by the platform.
func (FreeRtrRouterDriver) GuestMTUCommands(iface string, mtu int) [][]string {
	return freertrIn(iface, "mtu "+strconv.Itoa(mtu))
}

// ─── L3 ──────────────────────────────────────────────────────────────────────
// What these return stands for a router that holds nothing of the kind. An
// interface has one address of its own per family and the rest hang from
// it, a route is told apart by more than its gateway and the name servers
// are one list, so the actions on those are built from the router's config
// when their turn comes, see CommandsFromNode.

func freertrAddressLine(cidr string, no bool) []string {
	p, ok := freertrParse(cidr)
	if !ok {
		return nil
	}
	line := freertrFamily(p.Addr().Is6()) + " address " + freertrMasked(p.Addr(), p.Bits())
	if no {
		line = "no " + line
	}
	return []string{line}
}

func (FreeRtrRouterDriver) SetIP(iface, cidr string) [][]string {
	return freertrIn(iface, freertrAddressLine(cidr, false)...)
}

func (FreeRtrRouterDriver) ReplaceIP(iface, cidr string) [][]string {
	return freertrIn(iface, freertrAddressLine(cidr, false)...)
}

func (FreeRtrRouterDriver) RemoveIP(iface, cidr string) [][]string {
	return freertrIn(iface, freertrAddressLine(cidr, true)...)
}

// freertrRouteLine is a static route of the lab's vrf, "" for a prefix or a
// gateway that does not parse. more is what follows the gateway.
func freertrRouteLine(dstCIDR, via string, more ...string) string {
	dst, ok := freertrParse(dstCIDR)
	gw, err := netip.ParseAddr(strings.TrimSpace(via))
	if !ok || err != nil {
		return ""
	}
	dst = dst.Masked()
	line := freertrFamily(dst.Addr().Is6()) + " route " + freertrVRF + " " + freertrMasked(dst.Addr(), dst.Bits()) + " " + gw.String()
	return strings.TrimSpace(line + " " + strings.Join(more, " "))
}

func freertrDefault(v6 bool) string {
	if v6 {
		return "::/0"
	}
	return "0.0.0.0/0"
}

// The default route has no id: it sits in one place per family, where a new
// gateway takes over from the one before, and a backup stands apart by the
// id its own gateway gives it.
func (FreeRtrRouterDriver) SetDefaultRoute(gateway string) [][]string {
	line := freertrRouteLine(freertrDefault(capabilities.IsIPv6(gateway)), gateway)
	if line == "" {
		return nil
	}
	return [][]string{{line}}
}

// The router finds the route to remove by its prefix, id and distance, and
// takes any gateway.
func (FreeRtrRouterDriver) RemoveDefaultRoute() [][]string {
	return [][]string{{"no " + freertrRouteLine("0.0.0.0/0", "0.0.0.0")}}
}

func (FreeRtrRouterDriver) RemoveDefaultRoute6() [][]string {
	return [][]string{{"no " + freertrRouteLine("::/0", "::")}}
}

// freertrRouteID tells the routes to one prefix apart by gateway and
// interface, as the catalogue does. The router keeps one per id and distance.
func freertrRouteID(via, dev string) int {
	gw := strings.TrimSpace(via)
	if a, err := netip.ParseAddr(gw); err == nil {
		gw = a.String()
	}
	h := fnv.New32a()
	h.Write([]byte(gw + " " + dev))
	if id := int(h.Sum32() & 0x7fffffff); id > 0 {
		return id
	}
	return 1
}

func freertrStaticRoute(dstCIDR, via, dev string, distance int) string {
	more := []string{"id", strconv.Itoa(freertrRouteID(via, dev))}
	if dev != "" {
		more = append(more, "interface", freertrIface(dev))
	}
	if distance > 0 {
		more = append(more, "distance", strconv.Itoa(distance))
	}
	return freertrRouteLine(dstCIDR, via, more...)
}

func (FreeRtrRouterDriver) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	line := freertrStaticRoute(dstCIDR, via, dev, distance)
	if line == "" {
		return nil
	}
	return [][]string{{line}}
}

func (FreeRtrRouterDriver) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	line := freertrStaticRoute(dstCIDR, via, dev, 0)
	if line == "" {
		return nil
	}
	return [][]string{{"no " + line}}
}

// KeepsStaticRoutes: the config holds a route whose interface is gone.
func (FreeRtrRouterDriver) KeepsStaticRoutes() bool { return true }

// Declined, see DeclinesAction: the actions never reach these.
func (FreeRtrRouterDriver) AddBlackholeRoute(dstCIDR string, distance int) [][]string { return nil }

func (FreeRtrRouterDriver) RemoveBlackholeRoute(dstCIDR string) [][]string { return nil }

func (FreeRtrRouterDriver) AddStaticNeighbor(iface, address, mac string) [][]string {
	return freertrIn(iface, freertrFamily(capabilities.IsIPv6(address))+" host-static "+address+" "+mac)
}

// The router asks for a MAC to remove the entry and compares none.
func (FreeRtrRouterDriver) RemoveStaticNeighbor(iface, address string) [][]string {
	return freertrIn(iface, "no "+freertrFamily(capabilities.IsIPv6(address))+" host-static "+address+" 0000.0000.0000")
}

func freertrNameServers(servers []string) []string {
	if len(servers) == 0 {
		return []string{"no client name-server"}
	}
	return []string{"client name-server " + strings.Join(servers, " ")}
}

func (FreeRtrRouterDriver) AddDNSNameserver(server string) [][]string {
	return [][]string{freertrNameServers([]string{server})}
}

func (FreeRtrRouterDriver) RemoveDNSNameserver(server string) [][]string {
	return [][]string{freertrNameServers(nil)}
}

func (FreeRtrRouterDriver) AddDNSSearch(domain string) [][]string {
	return [][]string{{"client domain-name " + domain}}
}

func (FreeRtrRouterDriver) RemoveDNSSearch(domain string) [][]string {
	return [][]string{{"no client domain-name"}}
}

func (FreeRtrRouterDriver) SetDNS(servers, search []string) [][]string {
	cmds := [][]string{freertrNameServers(servers)}
	if len(search) == 0 {
		return append(cmds, []string{"no client domain-name"})
	}
	return append(cmds, []string{"client domain-name " + search[0]})
}

// The router starts with no resolver.
func (FreeRtrRouterDriver) ClearDNS() [][]string {
	return [][]string{{"no client name-server"}, {"no client domain-name"}}
}

// ─── Loopbacks and subinterfaces ─────────────────────────────────────────────

// freertrNewIface makes an interface of the router's own and puts it in the
// lab's vrf, which an address needs. Sent again it changes nothing.
func freertrNewIface(iface, cidr string) [][]string {
	lines := append([]string{"vrf forwarding " + freertrVRF}, freertrAddressLine(cidr, false)...)
	return freertrIn(iface, lines...)
}

func (FreeRtrRouterDriver) AddLoopback(iface, cidr string) [][]string {
	return freertrNewIface(iface, cidr)
}

func (FreeRtrRouterDriver) RemoveLoopback(iface string) [][]string {
	return [][]string{{"no interface " + freertrIface(iface)}}
}

func (FreeRtrRouterDriver) AddVLANSubinterface(parent string, vlan int, cidr string) [][]string {
	return freertrNewIface(capabilities.SubinterfaceName(parent, vlan), cidr)
}

func (FreeRtrRouterDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	return [][]string{{"no interface " + freertrIface(capabilities.SubinterfaceName(parent, vlan))}}
}

// ─── What the router holds ───────────────────────────────────────────────────

// freertrConfig is a router's running-config as the driver reads it: the
// lines at the top, and under the one that opens it the lines of each block.
type freertrConfig struct {
	top    []string
	blocks map[string][]string
}

func parseFreertrConfig(text string) freertrConfig {
	cfg := freertrConfig{blocks: map[string][]string{}}
	current := ""
	for _, raw := range strings.Split(text, "\n") {
		raw = strings.TrimRight(raw, "\r ")
		line := strings.TrimSpace(raw)
		if line == "" || line == "!" {
			continue
		}
		if strings.HasPrefix(raw, " ") {
			if line != "exit" && current != "" {
				cfg.blocks[current] = append(cfg.blocks[current], line)
			}
			continue
		}
		current = line
		cfg.top = append(cfg.top, line)
		if _, seen := cfg.blocks[line]; !seen {
			cfg.blocks[line] = nil
		}
	}
	return cfg
}

// freertrRead runs one exec command of the router.
func freertrRead(namespace, pod, command string) (string, error) {
	exec, err := executor.Get(executor.FreeRtrExecExecutorName)
	if err != nil {
		return "", err
	}
	return exec.ExecCommandAndGet(pod, namespace, executor.NewArgsCommand(strings.Fields(command)))
}

func freertrFetchConfig(namespace, pod string) (freertrConfig, error) {
	out, err := freertrRead(namespace, pod, "show running-config")
	if err != nil {
		return freertrConfig{}, fmt.Errorf("could not read the router's configuration: %w", err)
	}
	return parseFreertrConfig(out), nil
}

// iface is the block of an interface, by the name the platform knows it by.
func (c freertrConfig) iface(name string) ([]string, bool) {
	lines, ok := c.blocks["interface "+freertrIface(name)]
	return lines, ok
}

// freertrAddrs is what an interface holds of one family, as the config
// writes it: its own address, the ones that hang from it, and the rest of
// what the family has there, static neighbours and a protocol's lines. The
// router makes the family anew on the interface when its own address is
// set, and all of that goes, as it does when the address is removed.
type freertrAddrs struct {
	family string
	own    string
	more   []string
	rest   []string
}

func freertrAddrsOf(block []string, v6 bool) freertrAddrs {
	a := freertrAddrs{family: freertrFamily(v6)}
	for _, line := range block {
		// A setting that is on by default shows only when it is off, with a "no".
		f := strings.Fields(strings.TrimPrefix(line, "no "))
		switch {
		case strings.HasPrefix(line, a.family+" address "):
			a.own = strings.TrimPrefix(line, a.family+" address ")
		case strings.HasPrefix(line, a.family+" secondary-network "):
			a.more = append(a.more, strings.TrimPrefix(line, a.family+" secondary-network "))
		case strings.HasPrefix(line, a.family+" "):
			a.rest = append(a.rest, line)
		// A protocol's lines name it with its family, "router ospf4 1 enable".
		// IS-IS holds both families of the interface: see freertrISISBack.
		case len(f) > 2 && f[0] == "router" && strings.HasSuffix(f[1], a.family[3:]) && !strings.HasPrefix(f[1], "isis"):
			a.rest = append(a.rest, line)
		}
	}
	return a
}

// rewritten sets the interface's own address and puts back after it what
// that takes away.
func (a freertrAddrs) rewritten(own string, more []string) []string {
	lines := []string{a.family + " address " + own}
	for _, m := range more {
		lines = append(lines, a.family+" secondary-network "+m)
	}
	return append(lines, a.rest...)
}

// add is the lines that give the interface one more address, none when it
// has it.
func (a freertrAddrs) add(want netip.Prefix) []string {
	text := freertrMasked(want.Addr(), want.Bits())
	own, has := freertrHeld(a.own)
	switch {
	case !has:
		return []string{a.family + " address " + text}
	case own == want:
		return nil
	case own.Addr() == want.Addr():
		return a.rewritten(text, a.more)
	}
	for _, m := range a.more {
		held, _ := freertrHeld(m)
		if held == want {
			return nil
		}
		if held.Addr() == want.Addr() {
			return []string{"no " + a.family + " secondary-network " + m, a.family + " secondary-network " + text}
		}
	}
	return []string{a.family + " secondary-network " + text}
}

// remove is the lines that take one address away. When it is the
// interface's own the next one takes its place.
func (a freertrAddrs) remove(gone netip.Prefix) []string {
	if own, has := freertrHeld(a.own); has && own == gone {
		if len(a.more) == 0 {
			return []string{"no " + a.family + " address " + a.own}
		}
		return a.rewritten(a.more[0], a.more[1:])
	}
	for _, m := range a.more {
		if held, _ := freertrHeld(m); held == gone {
			return []string{"no " + a.family + " secondary-network " + m}
		}
	}
	return nil
}

// again is the lines that make the family anew on the interface as it
// stands, none when it has no address.
func (a freertrAddrs) again() []string {
	if a.own == "" {
		return nil
	}
	return a.rewritten(a.own, a.more)
}

// only is the lines that leave the interface with that one address of the
// family.
func (a freertrAddrs) only(want netip.Prefix) []string {
	if own, has := freertrHeld(a.own); has && own == want && len(a.more) == 0 {
		return nil
	}
	return a.rewritten(freertrMasked(want.Addr(), want.Bits()), nil)
}

// none is the line that takes every address of the family away.
func (a freertrAddrs) none() []string {
	if a.own == "" {
		return nil
	}
	return []string{"no " + a.family + " address " + a.own}
}

// freertrRoute is a static route of the lab's vrf as the config holds it.
type freertrRoute struct {
	line     string
	prefix   netip.Prefix
	gateway  netip.Addr
	iface    string
	id       int
	distance int
	label    int
}

func (c freertrConfig) routes() []freertrRoute {
	var out []freertrRoute
	for _, line := range c.top {
		f := strings.Fields(line)
		if len(f) < 6 || f[1] != "route" || f[2] != freertrVRF || (f[0] != "ipv4" && f[0] != "ipv6") {
			continue
		}
		prefix, ok := freertrHeld(f[3] + " " + f[4])
		gw, err := netip.ParseAddr(f[5])
		if !ok || err != nil {
			continue
		}
		r := freertrRoute{line: line, prefix: prefix, gateway: gw, distance: 1}
		for i := 6; i+1 < len(f); i++ {
			switch f[i] {
			case "interface":
				r.iface = f[i+1]
			case "id":
				r.id, _ = strconv.Atoi(f[i+1])
			case "distance":
				r.distance, _ = strconv.Atoi(f[i+1])
			case "mplsval":
				r.label, _ = strconv.Atoi(f[i+1])
			}
		}
		out = append(out, r)
	}
	return out
}

// routesLike is the routes the config holds to a prefix through a gateway
// and an interface, whatever their id and distance.
func (c freertrConfig) routesLike(dstCIDR, via, dev string) []freertrRoute {
	dst, ok := freertrParse(dstCIDR)
	gw, err := netip.ParseAddr(strings.TrimSpace(via))
	if !ok || err != nil {
		return nil
	}
	iface := ""
	if dev != "" {
		iface = freertrIface(dev)
	}
	var out []freertrRoute
	for _, r := range c.routes() {
		if r.prefix == dst.Masked() && r.gateway == gw && r.iface == iface {
			out = append(out, r)
		}
	}
	return out
}

// after is what follows the words a line of the top level starts with, ""
// when no line does.
func (c freertrConfig) after(prefix string) string {
	for _, line := range c.top {
		if rest, ok := strings.CutPrefix(line, prefix+" "); ok {
			return rest
		}
	}
	return ""
}

func (FreeRtrRouterDriver) ReadsNode(a types.ActionEntry) bool {
	switch a.Type {
	case "set_ip", "replace_ip", "remove_ip", "set_mac", "add_static_route", "remove_static_route",
		"add_dns_nameserver", "remove_dns_nameserver", "add_dns_search", "remove_dns_search":
		return true
	case "add_loopback", "add_vlan_subinterface":
		return a.CIDR != ""
	case "set_dns":
		return len(a.DNSSearch) > 1
	}
	return freertrOSPF2.reads(a) || freertrOSPF3.reads(a) || freertrISISReads(a) || freertrVRRPReads(a) || freertrBFDReads(a) || freertrRIPReads(a) || freertrMPLSReads(a) || freertrLDPReads(a) || freertrSRReads(a)
}

// freertrRefusal is why freeRtr cannot do what an action asks whatever it
// holds, nil when it can.
func freertrRefusal(a types.ActionEntry) error {
	if a.Type == "set_dns" && len(a.DNSSearch) > 1 {
		return fmt.Errorf("freeRtr keeps one search domain and %d were given", len(a.DNSSearch))
	}
	if a.Type == "add_static_route" && len(a.Labels) > 1 {
		return fmt.Errorf("%s: freeRtr puts one label on a route and %d were given", a.Type, len(a.Labels))
	}
	if err := freertrOSPF2.refusal(a); err != nil {
		return err
	}
	if err := freertrOSPF3.refusal(a); err != nil {
		return err
	}
	if err := freertrISISRefusal(a); err != nil {
		return err
	}
	if err := freertrRIPRefusal(a); err != nil {
		return err
	}
	return freertrVRRPRefusal(a)
}

// CommandsFromNode builds, from the router's config, the actions whose lines
// depend on what it holds.
func (FreeRtrRouterDriver) CommandsFromNode(namespace, pod string, a types.ActionEntry) ([][]string, error) {
	if err := freertrRefusal(a); err != nil {
		return nil, err
	}
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows, err := freertrFromConfig(cfg, a)
	if err != nil {
		return nil, err
	}
	return freertrBFDRestart(namespace, pod, a, rows)
}

func freertrFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	for _, ospf := range []freertrOSPF{freertrOSPF2, freertrOSPF3} {
		if _, its := ospf.kind(a); its {
			return ospf.fromConfig(cfg, a)
		}
	}
	if freertrSRReads(a) {
		return freertrSRFromConfig(cfg, a)
	}
	if strings.HasPrefix(a.Type, "isis_") {
		return freertrISISFromConfig(cfg, a)
	}
	if freertrVRRPReads(a) {
		return freertrVRRPFromConfig(cfg, a)
	}
	if a.Type == "bfd_set_interface" || a.Type == "bfd_remove_interface" {
		return freertrBFDFromConfig(cfg, a)
	}
	if a.Type == "rip_add_interface" || a.Type == "rip_remove_interface" {
		return freertrRIPFromConfig(cfg, a)
	}
	if freertrMPLSReads(a) {
		return freertrMPLSFromConfig(cfg, a)
	}
	if freertrLDPReads(a) {
		return freertrLDPFromConfig(cfg, a)
	}
	switch a.Type {
	case "set_ip", "replace_ip", "remove_ip", "add_loopback":
		return freertrAddress(cfg, a.Type, a.Iface, a.CIDR)
	case "add_vlan_subinterface":
		return freertrAddress(cfg, a.Type, capabilities.SubinterfaceName(a.Iface, a.VLAN), a.CIDR)
	case "set_mac":
		// The router answers with a new MAC only on what is made after it.
		block, there := cfg.iface(a.Iface)
		if !there {
			return nil, fmt.Errorf("the router has no interface %s", a.Iface)
		}
		lines := []string{"macaddr " + a.MAC}
		lines = append(lines, freertrAddrsOf(block, false).again()...)
		lines = append(lines, freertrAddrsOf(block, true).again()...)
		lines = append(lines, freertrISISBack(block, lines)...)
		return freertrIn(a.Iface, lines...), nil
	case "add_static_route":
		label := freertrRouteLabel(a.Labels)
		want := freertrLabelledRoute(a.DstCIDR, a.Gateway, a.Device, a.Distance, label)
		var rows [][]string
		// A route with a label needs the links to take labelled packets back.
		if label != 0 {
			rows = cfg.mplsOn()
		}
		there := false
		for _, r := range cfg.routesLike(a.DstCIDR, a.Gateway, a.Device) {
			if r.id == freertrRouteID(a.Gateway, a.Device) && r.distance == max(a.Distance, 1) {
				// The line sent again changes its label, or takes it off.
				there = r.label == label
				continue
			}
			rows = append(rows, []string{"no " + r.line})
		}
		if !there {
			rows = append(rows, []string{want})
		}
		return rows, nil
	case "remove_static_route":
		var rows [][]string
		for _, r := range cfg.routesLike(a.DstCIDR, a.Gateway, a.Device) {
			rows = append(rows, []string{"no " + r.line})
		}
		return rows, nil
	case "add_dns_nameserver", "remove_dns_nameserver":
		held := strings.Fields(cfg.after("client name-server"))
		at := -1
		for i, s := range held {
			if sameAddr(s, a.DNSServer) {
				at = i
			}
		}
		switch {
		case a.Type == "add_dns_nameserver" && at < 0:
			return [][]string{freertrNameServers(append(held, a.DNSServer))}, nil
		case a.Type == "remove_dns_nameserver" && at >= 0:
			return [][]string{freertrNameServers(append(held[:at:at], held[at+1:]...))}, nil
		}
		return nil, nil
	case "add_dns_search":
		switch held := cfg.after("client domain-name"); held {
		case a.DNSDomain:
			return nil, nil
		case "":
			return [][]string{{"client domain-name " + a.DNSDomain}}, nil
		default:
			return nil, fmt.Errorf("freeRtr keeps one search domain and has %s, remove it first", held)
		}
	case "remove_dns_search":
		if cfg.after("client domain-name") == a.DNSDomain {
			return [][]string{{"no client domain-name"}}, nil
		}
		return nil, nil
	}
	return nil, fmt.Errorf("freeRtr does not read its configuration for %s", a.Type)
}

func sameAddr(a, b string) bool {
	x, errX := netip.ParseAddr(strings.TrimSpace(a))
	y, errY := netip.ParseAddr(strings.TrimSpace(b))
	return errX == nil && errY == nil && x == y
}

// freertrAddress is the address actions against what the interface holds.
// An action that makes the interface, a loopback or a subinterface, puts it
// in the vrf first.
func freertrAddress(cfg freertrConfig, action, iface, cidr string) ([][]string, error) {
	want, ok := freertrParse(cidr)
	if !ok {
		return nil, fmt.Errorf("%s: %q is not an address", action, cidr)
	}
	makes := action == "add_loopback" || action == "add_vlan_subinterface"
	block, there := cfg.iface(iface)
	if !there && !makes {
		if action == "remove_ip" {
			return nil, nil
		}
		return nil, fmt.Errorf("the router has no interface %s", iface)
	}
	v6 := want.Addr().Is6()
	same, other := freertrAddrsOf(block, v6), freertrAddrsOf(block, !v6)
	var lines []string
	if makes {
		lines = append(lines, "vrf forwarding "+freertrVRF)
	}
	switch action {
	case "remove_ip":
		lines = append(lines, same.remove(want)...)
	case "replace_ip":
		lines = append(lines, same.only(want)...)
		lines = append(lines, other.none()...)
	default:
		lines = append(lines, same.add(want)...)
	}
	lines = append(lines, freertrISISBack(block, lines)...)
	return freertrIn(iface, lines...), nil
}

// ─── Inspections ─────────────────────────────────────────────────────────────

// freertrTable reads a table the API prints with ";" between its columns,
// the first line their names.
func freertrTable(text string) []map[string]string {
	var header []string
	var rows []map[string]string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cells := strings.Split(line, ";")
		if header == nil {
			header = cells
			continue
		}
		row := map[string]string{}
		for i, name := range header {
			if i < len(cells) {
				row[name] = strings.TrimSpace(cells[i])
			}
		}
		rows = append(rows, row)
	}
	return rows
}

var freertrProtocols = map[string]string{"C": "connected", "S": "static", "LOC": "local", "R": "rip", "O": "ospf", "I": "isis", "B": "bgp"}

func (FreeRtrRouterDriver) Routes(namespace, pod string) (capabilities.Rows, error) {
	var rows capabilities.Rows
	for _, family := range []string{"4", "6"} {
		out, err := freertrRead(namespace, pod, "show ipv"+family+" route "+freertrVRF)
		if err != nil {
			return nil, err
		}
		rows = append(rows, freertrRouteRows(out, family)...)
	}
	return rows, nil
}

// freertrRouteRows reads the routing table: a type, the prefix, distance and
// metric as "1/0", the interface and the next hop, "null" for none.
func freertrRouteRows(text, family string) capabilities.Rows {
	var rows capabilities.Rows
	for _, r := range freertrTable(text) {
		code, _, _ := strings.Cut(r["typ"], " ")
		protocol, known := freertrProtocols[code]
		if !known {
			protocol = strings.ToLower(r["typ"])
		}
		distance, metric, _ := strings.Cut(r["metric"], "/")
		gateway := r["hop"]
		if gateway == "null" {
			gateway = ""
		}
		iface := r["iface"]
		if iface == "null" {
			iface = ""
		}
		rows = append(rows, map[string]string{
			"destination": r["prefix"], "family": family, "protocol": protocol, "gateway": gateway,
			"interface": freertrPodIface(iface), "distance": distance, "metric": metric, "status": "",
		})
	}
	return rows
}

// freertrMAC is a MAC as the rest of the platform writes it, from the
// router's "0200.0000.0102".
func freertrMAC(mac string) string {
	hex := strings.ReplaceAll(mac, ".", "")
	if len(hex) != 12 {
		return mac
	}
	parts := make([]string, 6)
	for i := range parts {
		parts[i] = hex[2*i : 2*i+2]
	}
	return strings.Join(parts, ":")
}

// Neighbors asks each interface of the lab for its ARP and NDP tables, which
// the router keeps by interface. The cluster's own is left out, as on Linux.
func (FreeRtrRouterDriver) Neighbors(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	var rows capabilities.Rows
	for _, name := range cfg.ifaceNames() {
		if name == "ethernet0" || !strings.HasPrefix(name, "ethernet") {
			continue
		}
		block := cfg.blocks["interface "+name]
		for _, q := range []struct {
			v6    bool
			table string
		}{{false, "show ipv4 arp " + name}, {true, "show ipv6 neighbors " + name}} {
			if freertrAddrsOf(block, q.v6).own == "" {
				continue
			}
			out, err := freertrRead(namespace, pod, q.table)
			if err != nil {
				return nil, err
			}
			for _, r := range freertrTable(out) {
				state := "REACHABLE"
				if r["static"] == "true" {
					state = "PERMANENT"
				}
				rows = append(rows, map[string]string{"address": r["address"], "interface": freertrPodIface(name), "mac": freertrMAC(r["mac"]), "state": state})
			}
		}
	}
	return rows, nil
}

// ifaceNames lists the router's interfaces, in the config's order.
func (c freertrConfig) ifaceNames() []string {
	var names []string
	for _, line := range c.top {
		if name, ok := strings.CutPrefix(line, "interface "); ok {
			names = append(names, name)
		}
	}
	return names
}

// freertrIfaceEntry is an interface as the config holds it, by the names the
// node panel reads. The state is the one its actions set: the router's
// carrier is the pod interface's, which is always up.
func freertrIfaceEntry(name string, block []string) map[string]string {
	pod := freertrPodIface(name)
	entry := map[string]string{"interface": pod, "guestInterface": name, "state": "up"}
	var addrs []string
	for _, line := range block {
		f := strings.Fields(line)
		switch {
		case line == "shutdown":
			entry["state"] = "down"
		case len(f) == 2 && f[0] == "mtu":
			entry["mtu"] = f[1]
		case len(f) == 2 && f[0] == "macaddr":
			entry["mac"] = freertrMAC(f[1])
		case len(f) == 4 && (f[1] == "address" || f[1] == "secondary-network") && (f[0] == "ipv4" || f[0] == "ipv6"):
			held, ok := freertrHeld(f[2] + " " + f[3])
			if !ok {
				continue
			}
			if _, seen := entry[f[0]]; !seen {
				entry[f[0]] = held.String()
			}
			addrs = append(addrs, held.String())
		}
	}
	if len(addrs) > 0 {
		entry["addresses"] = strings.Join(addrs, ",")
	}
	return entry
}

// freertrIfaceEntries lists the interfaces but the cluster's own, by name.
func freertrIfaceEntries(cfg freertrConfig) []map[string]string {
	var out []map[string]string
	for _, name := range cfg.ifaceNames() {
		if name == "ethernet0" {
			continue
		}
		out = append(out, freertrIfaceEntry(name, cfg.blocks["interface "+name]))
	}
	// By name, the loopback first, as the Linux read lists them.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i]["interface"], out[j]["interface"]
		if (a == "lo") != (b == "lo") {
			return a == "lo"
		}
		return a < b
	})
	return out
}

// The address of a VRRP group is among an interface's while the router
// holds it, as a host's, the way the group's own interface has it on Linux.
func (FreeRtrRouterDriver) GetEffectiveInterfaces(namespace, pod string) ([]map[string]string, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	entries := freertrIfaceEntries(cfg)
	for _, e := range entries {
		_, shared := freertrVRRPHeld(cfg.blocks["interface "+e["guestInterface"]])
		if shared == "" {
			continue
		}
		shown, err := freertrRead(namespace, pod, "show ipv4 interface "+e["guestInterface"])
		if err != nil || freertrVRRPState(shown, shared) != "Master" {
			continue
		}
		e["addresses"] = strings.TrimPrefix(e["addresses"]+","+shared+"/32", ",")
	}
	return entries, nil
}

func (d FreeRtrRouterDriver) GetEffectiveInterface(namespace, pod, podInterface string) (map[string]string, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e["interface"] == podInterface {
			return e, nil
		}
	}
	return map[string]string{"interface": podInterface, "guestInterface": freertrIface(podInterface)}, nil
}

func (d FreeRtrRouterDriver) GetEffectiveInterfaceStates(namespace, pod string) (map[string]bool, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	states := make(map[string]bool, len(entries))
	for _, e := range entries {
		states[e["interface"]] = e["state"] == "up"
	}
	// A subinterface is down with the interface it rides on.
	for name := range states {
		if parent, _, ok := strings.Cut(name, "."); ok && !states[parent] {
			states[name] = false
		}
	}
	return states, nil
}

// Interfaces is the same read as the node panel's, in the inspection's columns.
func (d FreeRtrRouterDriver) Interfaces(namespace, pod string) (capabilities.Rows, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := make(capabilities.Rows, 0, len(entries))
	for _, e := range entries {
		parent, _, sub := strings.Cut(e["interface"], ".")
		if !sub {
			parent = ""
		}
		rows = append(rows, map[string]string{
			"interface": e["interface"], "state": strings.ToUpper(e["state"]), "mtu": e["mtu"], "mac": e["mac"],
			"addresses": strings.ReplaceAll(e["addresses"], ",", ", "), "master": "", "parent": parent,
		})
	}
	return rows, nil
}
