package xrd

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"kubendt/actions"
	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

// XRDRouterDriver is Cisco's XRd control plane as a router node. The router
// forwards for itself: the image's entrypoint hands it the pod's interfaces
// when it starts and it keeps a configuration of its own, so every action
// is lines of that configuration, sent as one commit.
type XRDRouterDriver struct {
	drivers_meta.Meta
	executor.ExecutorMeta
}

func NewXRDRouterDriver() *XRDRouterDriver {
	return &XRDRouterDriver{
		Meta:         drivers_meta.NewMeta("XRDRouterDriver", "router"),
		ExecutorMeta: executor.NewExecutorMeta(executor.XRApplyExecutorName),
	}
}

var _ capabilities.L2Capable = (*XRDRouterDriver)(nil)
var _ capabilities.MACSetter = (*XRDRouterDriver)(nil)
var _ capabilities.L3Capable = (*XRDRouterDriver)(nil)
var _ capabilities.DefaultRoute6Remover = (*XRDRouterDriver)(nil)
var _ capabilities.InterfaceInspector = (*XRDRouterDriver)(nil)
var _ capabilities.RouteInspector = (*XRDRouterDriver)(nil)
var _ capabilities.NeighborInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.GuestDataplaneProvider = (*XRDRouterDriver)(nil)
var _ drivers_meta.GuestMTUSetter = (*XRDRouterDriver)(nil)
var _ drivers_meta.NodeReader = (*XRDRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*XRDRouterDriver)(nil)
var _ drivers_meta.InterfaceNameConstrainer = (*XRDRouterDriver)(nil)
var _ drivers_meta.KnownImagesProvider = (*XRDRouterDriver)(nil)
var _ drivers_meta.ConsoleProvider = (*XRDRouterDriver)(nil)
var _ drivers_meta.ShellProvider = (*XRDRouterDriver)(nil)
var _ capabilities.LoopbackCapable = (*XRDRouterDriver)(nil)
var _ actions.ActionDecliner = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveSingleInterfaceInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceStateInspector = (*XRDRouterDriver)(nil)

// GuestDataplane: the router reads the pod's interfaces for itself, and the
// pod's kernel holds none of its addresses.
func (XRDRouterDriver) GuestDataplane() bool { return true }

// The image is built at each site on Cisco's own, which nobody else may
// hand out, see deploy/custom_images/xrd. Its tag is the XRd release and
// the revision of what that folder adds.
func (XRDRouterDriver) KnownImages() []string {
	return []string{"localhost/xrd-router:24.4.2-4"}
}

var _ drivers_meta.ImageSourceProvider = (*XRDRouterDriver)(nil)

func (XRDRouterDriver) ImageSource() drivers_meta.ImageSource {
	return drivers_meta.ImageSource{Built: "deploy/custom_images/xrd",
		Terms: "XRd is Cisco's software under Cisco's terms. Each site gets it from Cisco under its own agreement, and its licence is the site's to settle."}
}

// Console: the pod's terminal is the router's own console line, with its
// login, as a serial port would be.
func (XRDRouterDriver) Console() bool { return true }

// Shells: the router's CLI as a session of its own, an ssh from the pod with
// the key the image gave its user. Leaving configuration mode with a change
// not committed, the router asks whether to commit it: no answers that, and
// abort leaves the mode when nothing asked.
func (XRDRouterDriver) Shells() []drivers_meta.ShellSpec {
	return []drivers_meta.ShellSpec{{Mode: "xr", Label: "XR CLI (ssh)", Command: []string{"/usr/local/bin/kubendt-cli"}, Leave: "no\nabort\n"}}
}

// ReadinessProbeCommands: the router is ready once its configuration
// answers with its first one in it, which the image's own check tells.
func (XRDRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	return drivers_meta.ReadinessProbeSpec{
		Command:             []string{"/usr/local/bin/kubendt-ready"},
		InitialDelaySeconds: 5,
		PeriodSeconds:       3,
		TimeoutSeconds:      15,
		FailureThreshold:    80,
	}
}

var xrdIfaceNameRe = regexp.MustCompile(`^Gi0-0-0-(0|[1-9]\d{0,2})$`)

// InterfaceNameConstraints: a link's interface is named the router's way,
// Gi0-0-0-1 for its GigabitEthernet0/0/0/1, dashes where the router has
// slashes since a Linux interface takes none. XRd has no other kind of
// interface to give a link.
func (XRDRouterDriver) InterfaceNameConstraints() drivers_meta.InterfaceNameConstraints {
	return drivers_meta.InterfaceNameConstraints{
		Pattern:      xrdIfaceNameRe,
		PatternHuman: "Gi0-0-0-N, the router's GigabitEthernet0/0/0/N (e.g. Gi0-0-0-0, Gi0-0-0-12)",
		Template:     "Gi0-0-0-%d",
	}
}

// ─── Names and addresses ─────────────────────────────────────────────────────

const (
	xrdLinkPrefix   = "Gi0-0-0-"
	xrdRouterPrefix = "GigabitEthernet0/0/0/"
	// The pod's eth0 in the router: the image hands it over as its
	// management interface, with the pod's address and gateway.
	xrdMgmt = "MgmtEth0/RP0/CPU0/0"
)

// xrdIface is the router's name for an interface: GigabitEthernet0/0/0/1
// for Gi0-0-0-1 and Loopback0 for lo.
func xrdIface(name string) string {
	switch name {
	case "lo":
		return "Loopback0"
	case "eth0":
		return xrdMgmt
	}
	// A loopback an action adds: dum0 is the first after the router's own.
	if capabilities.IsLoopbackName(name) {
		n, _ := strconv.Atoi(strings.TrimPrefix(name, "dum"))
		return "Loopback" + strconv.Itoa(n+1)
	}
	if xrdIfaceNameRe.MatchString(name) {
		return xrdRouterPrefix + strings.TrimPrefix(name, xrdLinkPrefix)
	}
	return name
}

// xrdPodIface is the name the platform knows an interface of the router by.
// Some of the router's tables shorten GigabitEthernet to Gi.
func xrdPodIface(name string) string {
	switch name {
	case "Loopback0", "Lo0":
		return "lo"
	case xrdMgmt, "Mg0/RP0/CPU0/0":
		return "eth0"
	}
	for _, prefix := range []string{"Loopback", "Lo"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > 0 {
				return "dum" + strconv.Itoa(n-1)
			}
		}
	}
	for _, prefix := range []string{xrdRouterPrefix, "Gi0/0/0/"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok && xrdIfaceNameRe.MatchString(xrdLinkPrefix+rest) {
			return xrdLinkPrefix + rest
		}
	}
	return name
}

func xrdFamily(v6 bool) string {
	if v6 {
		return "ipv6"
	}
	return "ipv4"
}

// xrdParse reads an address with or without its prefix length, a bare one
// as a host's.
func xrdParse(cidr string) (netip.Prefix, bool) {
	cidr = strings.TrimSpace(cidr)
	if p, err := netip.ParsePrefix(cidr); err == nil {
		return p, true
	}
	if a, err := netip.ParseAddr(cidr); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

// xrdAddress is an interface address as the router writes it: IPv4 with
// its mask, IPv6 with its length.
func xrdAddress(p netip.Prefix) string {
	if p.Addr().Is6() {
		return "ipv6 address " + p.String()
	}
	return "ipv4 address " + p.Addr().String() + " " + net.IP(net.CIDRMask(p.Bits(), 32)).String()
}

// xrdMAC writes a MAC the router's way, 0292.0102.0001.
func xrdMAC(mac string) string {
	hex := strings.ToLower(strings.NewReplacer(":", "", "-", "", ".", "").Replace(mac))
	if len(hex) != 12 {
		return mac
	}
	return hex[0:4] + "." + hex[4:8] + "." + hex[8:12]
}

// xrdPodMAC writes one of the router's MACs the platform's way.
func xrdPodMAC(mac string) string {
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

// Every row is one line of the configuration written whole, from the top.
// A line that could not be written leaves no row, and none at all is nil.
func xrdRows(lines ...string) [][]string {
	var rows [][]string
	for _, line := range lines {
		if line != "" {
			rows = append(rows, []string{line})
		}
	}
	return rows
}

func xrdIn(iface, line string) string {
	return "interface " + xrdIface(iface) + " " + line
}

// ─── Loopbacks ───────────────────────────────────────────────────────────────

// A loopback an action adds is LoopbackN in the router, Loopback0 being lo.
func (XRDRouterDriver) AddLoopback(iface, cidr string) [][]string {
	lines := []string{"interface " + xrdIface(iface)}
	if p, ok := xrdParse(cidr); ok {
		lines = append(lines, xrdAddressLines(xrdAddrs{}, "set_ip", iface, p)...)
	}
	return xrdRows(lines...)
}

func (XRDRouterDriver) RemoveLoopback(iface string) [][]string {
	return xrdRows("no interface " + xrdIface(iface))
}

// ─── L2 ──────────────────────────────────────────────────────────────────────

func (XRDRouterDriver) LinkDown(iface string) [][]string {
	return xrdRows(xrdIn(iface, "shutdown"))
}

func (XRDRouterDriver) LinkUp(iface string) [][]string {
	return xrdRows("no " + xrdIn(iface, "shutdown"))
}

func (XRDRouterDriver) SetMAC(iface, mac string) [][]string {
	return xrdRows(xrdIn(iface, "mac-address "+xrdMAC(mac)))
}

// xrdFrame is what the router's MTU counts and a link's does not: the
// Ethernet header.
const xrdFrame = 14

// GuestMTUCommands sets the MTU the router sends with on an interface. It
// takes 1500 for every one whatever the pod's own says.
func (XRDRouterDriver) GuestMTUCommands(iface string, mtu int) [][]string {
	return xrdRows(xrdIn(iface, "mtu "+strconv.Itoa(mtu+xrdFrame)))
}

// ─── L3 ──────────────────────────────────────────────────────────────────────
// What these return stands for a router that holds nothing of the kind. An
// interface has one IPv4 address of its own and the rest are secondary to
// it, the default route and the name servers are replaced whole, so the
// actions on those are built from the router's configuration when their
// turn comes, see CommandsFromNode.

func xrdAddressLine(iface, cidr string) string {
	p, ok := xrdParse(cidr)
	if !ok {
		return ""
	}
	return xrdIn(iface, xrdAddress(p))
}

func (XRDRouterDriver) SetIP(iface, cidr string) [][]string {
	return xrdRows(xrdAddressLine(iface, cidr))
}

func (XRDRouterDriver) ReplaceIP(iface, cidr string) [][]string {
	return xrdRows(xrdAddressLine(iface, cidr))
}

func (XRDRouterDriver) RemoveIP(iface, cidr string) [][]string {
	if line := xrdAddressLine(iface, cidr); line != "" {
		return xrdRows("no " + line)
	}
	return nil
}

func xrdStatic(v6 bool) string {
	return "router static address-family " + xrdFamily(v6) + " unicast "
}

func xrdDefault(v6 bool) string {
	if v6 {
		return "::/0"
	}
	return "0.0.0.0/0"
}

// xrdRoute is a static route's line, "" for a prefix or a gateway that does
// not parse. The router tells the routes to one prefix apart by interface
// and next hop, and the distance is a value of the route.
func xrdRoute(dstCIDR, via, dev string, distance int) string {
	dst, ok := xrdParse(dstCIDR)
	if !ok {
		return ""
	}
	dst = dst.Masked()
	line := xrdStatic(dst.Addr().Is6()) + dst.String()
	if dev != "" {
		line += " " + xrdIface(dev)
	}
	if via != "" {
		gw, err := netip.ParseAddr(strings.TrimSpace(via))
		if err != nil {
			return ""
		}
		line += " " + gw.String()
	}
	if distance > 0 {
		line += " " + strconv.Itoa(distance)
	}
	return line
}

func (XRDRouterDriver) SetDefaultRoute(gateway string) [][]string {
	return xrdRows(xrdRoute(xrdDefault(capabilities.IsIPv6(gateway)), gateway, "", 0))
}

func (XRDRouterDriver) RemoveDefaultRoute() [][]string {
	return xrdRows("no " + xrdStatic(false) + xrdDefault(false))
}

func (XRDRouterDriver) RemoveDefaultRoute6() [][]string {
	return xrdRows("no " + xrdStatic(true) + xrdDefault(true))
}

func (XRDRouterDriver) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	return xrdRows(xrdRoute(dstCIDR, via, dev, distance))
}

func (XRDRouterDriver) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	if line := xrdRoute(dstCIDR, via, dev, 0); line != "" {
		return xrdRows("no " + line)
	}
	return nil
}

// The route to nowhere is one to the router's Null0.
func (XRDRouterDriver) AddBlackholeRoute(dstCIDR string, distance int) [][]string {
	return xrdRows(xrdRoute(dstCIDR, "", "Null0", distance))
}

func (XRDRouterDriver) RemoveBlackholeRoute(dstCIDR string) [][]string {
	if line := xrdRoute(dstCIDR, "", "Null0", 0); line != "" {
		return xrdRows("no " + line)
	}
	return nil
}

// A static neighbour is the router's, not an interface's: it finds the
// interface by the address. IPv6 ones are refused in CommandsFromNode.
func (XRDRouterDriver) AddStaticNeighbor(iface, address, mac string) [][]string {
	return xrdRows("arp " + address + " " + xrdMAC(mac) + " ARPA")
}

// The router asks for a MAC to remove the entry and compares none.
func (XRDRouterDriver) RemoveStaticNeighbor(iface, address string) [][]string {
	return xrdRows("no arp " + address + " 0000.0000.0000 ARPA")
}

func (XRDRouterDriver) AddDNSNameserver(server string) [][]string {
	return xrdRows("domain name-server " + server)
}

func (XRDRouterDriver) RemoveDNSNameserver(server string) [][]string {
	return xrdRows("no domain name-server " + server)
}

func (XRDRouterDriver) AddDNSSearch(domain string) [][]string {
	return xrdRows("domain list " + domain)
}

func (XRDRouterDriver) RemoveDNSSearch(domain string) [][]string {
	return xrdRows("no domain list " + domain)
}

func (XRDRouterDriver) SetDNS(servers, search []string) [][]string {
	var lines []string
	for _, s := range servers {
		lines = append(lines, "domain name-server "+s)
	}
	for _, d := range search {
		lines = append(lines, "domain list "+d)
	}
	return xrdRows(lines...)
}

// The router removes its servers and domains by name, one by one, so there
// is nothing to send to one that holds none.
func (XRDRouterDriver) ClearDNS() [][]string { return [][]string{} }

// ─── What the router holds ───────────────────────────────────────────────────

// xrdConfig is a router's running-config as the driver reads it: every line
// written whole from the top, the way a line is sent.
type xrdConfig struct {
	lines []string
}

func parseXRDConfig(text string) xrdConfig {
	var cfg xrdConfig
	var stack []string
	for _, raw := range strings.Split(text, "\n") {
		raw = strings.TrimRight(raw, "\r ")
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "!") || line == "end" || strings.HasPrefix(line, "---") {
			continue
		}
		depth := min(len(raw)-len(strings.TrimLeft(raw, " ")), len(stack))
		stack = append(stack[:depth], line)
		cfg.lines = append(cfg.lines, strings.Join(stack, " "))
	}
	return cfg
}

// under is what the configuration holds below a line, each without it.
// has says whether the configuration holds this very line.
func (c xrdConfig) has(line string) bool {
	return slices.Contains(c.lines, line)
}

func (c xrdConfig) under(parent string) []string {
	var out []string
	for _, line := range c.lines {
		if rest, ok := strings.CutPrefix(line, parent+" "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// xrdAddrs is what an interface holds: its IPv4 address, the ones secondary
// to it and its IPv6 ones.
type xrdAddrs struct {
	primary   string
	secondary []string
	v6        []string
}

func (c xrdConfig) addrs(iface string) xrdAddrs {
	var a xrdAddrs
	for _, line := range c.under("interface " + xrdIface(iface)) {
		f := strings.Fields(line)
		switch {
		case len(f) >= 4 && f[0] == "ipv4" && f[1] == "address":
			mask := net.ParseIP(f[3]).To4()
			addr, err := netip.ParseAddr(f[2])
			if mask == nil || err != nil {
				continue
			}
			ones, _ := net.IPMask(mask).Size()
			held := netip.PrefixFrom(addr, ones).String()
			if len(f) == 5 && f[4] == "secondary" {
				a.secondary = append(a.secondary, held)
			} else {
				a.primary = held
			}
		case len(f) == 3 && f[0] == "ipv6" && f[1] == "address":
			if p, err := netip.ParsePrefix(f[2]); err == nil {
				a.v6 = append(a.v6, p.String())
			}
		}
	}
	return a
}

func (a xrdAddrs) all() []string {
	var out []string
	if a.primary != "" {
		out = append(out, a.primary)
	}
	return append(append(out, a.secondary...), a.v6...)
}

// xrdHeldRoute is a static route as the configuration shows it under its
// family: what tells it apart, and its distance when it has one.
type xrdHeldRoute struct {
	key      string
	distance string
}

func (c xrdConfig) routes(v6 bool, prefix string) []xrdHeldRoute {
	var out []xrdHeldRoute
	for _, line := range c.under(strings.TrimSpace(xrdStatic(v6))) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != prefix {
			continue
		}
		r := xrdHeldRoute{key: line}
		if last := f[len(f)-1]; len(f) > 2 && strings.Trim(last, "0123456789") == "" {
			r.key, r.distance = strings.Join(f[:len(f)-1], " "), last
		}
		out = append(out, r)
	}
	return out
}

func xrdRead(namespace, pod, command string) (string, error) {
	exec, err := executor.Get(executor.XRCLIExecutorName)
	if err != nil {
		return "", err
	}
	return exec.ExecCommandAndGet(pod, namespace, executor.NewLineCommand(command))
}

func xrdFetchConfig(namespace, pod string) (xrdConfig, error) {
	out, err := xrdRead(namespace, pod, "show running-config")
	if err != nil {
		return xrdConfig{}, fmt.Errorf("could not read the router's configuration: %w", err)
	}
	return parseXRDConfig(out), nil
}

func (XRDRouterDriver) ReadsNode(a types.ActionEntry) bool {
	switch a.Type {
	case "set_ip", "replace_ip", "remove_ip", "set_default_route", "remove_default_route", "set_dns", "clear_dns":
		return true
	case "add_static_neighbor", "remove_static_neighbor":
		return capabilities.IsIPv6(a.Neighbor)
	case "add_loopback":
		// An address more on a loopback that has one is secondary to it.
		return a.CIDR != ""
	case "isis_set_router", "isis_remove_router", "isis_set_metric", "isis_remove_metric", "isis_redistribute", "isis_remove_redistribute",
		"isis_originate_default", "isis_remove_originate_default":
		return true
	case "add_static_route":
		// Only to be refused, see xrdRefusal.
		return len(a.Labels) > 0
	}
	if xrdMPLSReads(a) || xrdSRReads(a) || xrdTEReads(a) || xrdPCEReads(a) || xrdSRTEReads(a) {
		return true
	}
	// Every line of BGP starts with the AS the router runs in.
	return strings.HasPrefix(a.Type, "bgp_")
}

// xrdNoBFD is why nothing on XRd is watched with BFD: the control plane
// image takes the lines and brings no session up, between two of its own
// routers either.
const xrdNoBFD = "this XRd image brings no BFD session up"

var xrdDeclined = map[string]string{"isis_set_bfd": xrdNoBFD}

// DeclinesAction: what the catalogue has and this router cannot do.
func (XRDRouterDriver) DeclinesAction(actionType string) string {
	return xrdDeclined[actionType]
}

// xrdRefusal is why XRd cannot do what an action asks whatever it holds,
// nil when it can.
func xrdRefusal(a types.ActionEntry) error {
	if (a.Type == "add_static_neighbor" || a.Type == "remove_static_neighbor") && capabilities.IsIPv6(a.Neighbor) {
		return fmt.Errorf("%s: this XRd image has no static IPv6 neighbours", a.Type)
	}
	if a.Type == "add_static_route" && len(a.Labels) > 0 {
		return fmt.Errorf("%s: XRd puts no label on a static route", a.Type)
	}
	if a.Type == "bgp_add_neighbor" && a.BFD {
		return fmt.Errorf("%s: %s, leave bfd out", a.Type, xrdNoBFD)
	}
	return nil
}

// CommandsFromNode builds, from the router's configuration, the actions
// whose lines depend on what it holds.
func (XRDRouterDriver) CommandsFromNode(namespace, pod string, a types.ActionEntry) ([][]string, error) {
	if err := xrdRefusal(a); err != nil {
		return nil, err
	}
	cfg, err := xrdFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	return xrdFromConfig(cfg, a)
}

func xrdFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	switch a.Type {
	case "set_ip", "replace_ip", "remove_ip":
		p, ok := xrdParse(a.CIDR)
		if !ok {
			return nil, fmt.Errorf("%s: %q is no address", a.Type, a.CIDR)
		}
		return xrdRows(xrdAddressLines(cfg.addrs(a.Iface), a.Type, a.Iface, p)...), nil
	case "add_loopback":
		p, ok := xrdParse(a.CIDR)
		if !ok {
			return nil, fmt.Errorf("%s: %q is no address", a.Type, a.CIDR)
		}
		return xrdRows(append([]string{"interface " + xrdIface(a.Iface)}, xrdAddressLines(cfg.addrs(a.Iface), "set_ip", a.Iface, p)...)...), nil
	case "set_default_route":
		gw, err := netip.ParseAddr(strings.TrimSpace(a.Gateway))
		if err != nil {
			return nil, fmt.Errorf("%s: %q is no gateway", a.Type, a.Gateway)
		}
		return xrdRows(xrdDefaultLines(cfg, gw.Is6(), gw.String())...), nil
	case "remove_default_route":
		return xrdRows(xrdDefaultLines(cfg, a.Family == "6", "")...), nil
	case "set_dns":
		return xrdRows(xrdDNSLines(cfg, a.DNSServers, a.DNSSearch)...), nil
	case "clear_dns":
		return xrdRows(xrdDNSLines(cfg, nil, nil)...), nil
	}
	switch {
	case xrdMPLSReads(a):
		return xrdMPLSFromConfig(cfg, a)
	case xrdSRReads(a):
		return xrdSRFromConfig(cfg, a)
	case xrdTEReads(a):
		return xrdTEFromConfig(cfg, a)
	case xrdPCEReads(a):
		return xrdPCEFromConfig(cfg, a)
	case xrdSRTEReads(a):
		return xrdSRTEFromConfig(cfg, a)
	case strings.HasPrefix(a.Type, "isis_"):
		return xrdISISFromConfig(cfg, a)
	case strings.HasPrefix(a.Type, "bgp_"):
		return xrdBGPFromConfig(XRDRouterDriver{}, cfg, a)
	}
	return nil, fmt.Errorf("%s does not read the router", a.Type)
}

// xrdAddressLines is an address action against what the interface holds.
// The first IPv4 address is the interface's own and the next are secondary
// to it; the one that leaves hands its place to a secondary, since the
// router keeps secondaries with no address of its own and routes none.
func xrdAddressLines(held xrdAddrs, action, iface string, p netip.Prefix) []string {
	in := func(line string) string { return xrdIn(iface, line) }
	secondary := func(cidr string) string {
		q, _ := netip.ParsePrefix(cidr)
		return in(xrdAddress(q) + " secondary")
	}
	own := func(cidr string) string {
		q, _ := netip.ParsePrefix(cidr)
		return in(xrdAddress(q))
	}
	want := p.String()
	var lines []string
	switch action {
	case "set_ip":
		switch {
		case p.Addr().Is6():
			lines = append(lines, in(xrdAddress(p)))
		case held.primary == "":
			lines = append(lines, in(xrdAddress(p)))
		case held.primary != want && !slices.Contains(held.secondary, want):
			lines = append(lines, in(xrdAddress(p)+" secondary"))
		}
	case "replace_ip":
		for _, s := range held.secondary {
			if s != want || !p.Addr().Is6() {
				lines = append(lines, "no "+secondary(s))
			}
		}
		for _, s := range held.v6 {
			if s != want {
				lines = append(lines, "no "+own(s))
			}
		}
		if p.Addr().Is6() && held.primary != "" {
			lines = append(lines, "no "+own(held.primary))
		}
		if (p.Addr().Is6() && !slices.Contains(held.v6, want)) || (!p.Addr().Is6() && held.primary != want) {
			lines = append(lines, in(xrdAddress(p)))
		}
	case "remove_ip":
		switch {
		case p.Addr().Is6():
			if slices.Contains(held.v6, want) {
				lines = append(lines, "no "+own(want))
			}
		case slices.Contains(held.secondary, want):
			lines = append(lines, "no "+secondary(want))
		case held.primary == want && len(held.secondary) > 0:
			lines = append(lines, "no "+secondary(held.secondary[0]), own(held.secondary[0]))
		case held.primary == want:
			lines = append(lines, "no "+own(want))
		}
	}
	return lines
}

// xrdDefaultLines leaves the family's default route through one gateway,
// or with none. A default with a distance is a backup a static route put
// there and stays.
func xrdDefaultLines(cfg xrdConfig, v6 bool, gateway string) []string {
	var lines []string
	wanted := xrdDefault(v6) + " " + gateway
	held := false
	for _, r := range cfg.routes(v6, xrdDefault(v6)) {
		switch {
		case r.distance != "":
		case gateway != "" && r.key == wanted:
			held = true
		default:
			lines = append(lines, "no "+xrdStatic(v6)+r.key)
		}
	}
	if gateway != "" && !held {
		lines = append(lines, xrdStatic(v6)+wanted)
	}
	return lines
}

// xrdDNSLines leaves the resolver with these servers and search domains.
func xrdDNSLines(cfg xrdConfig, servers, search []string) []string {
	var lines []string
	for _, kind := range []struct {
		line string
		want []string
	}{{"domain name-server", servers}, {"domain list", search}} {
		held := cfg.under(kind.line)
		for _, h := range held {
			if !slices.Contains(kind.want, h) {
				lines = append(lines, "no "+kind.line+" "+h)
			}
		}
		for _, w := range kind.want {
			if !slices.Contains(held, w) {
				lines = append(lines, kind.line+" "+w)
			}
		}
	}
	return lines
}

// ─── Reads ───────────────────────────────────────────────────────────────────

var (
	xrdIfaceHeadRe = regexp.MustCompile(`^(\S+) is (administratively down|up|down), line protocol is (\S+)`)
	xrdHardwareRe  = regexp.MustCompile(`address is ([0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4})`)
	xrdMACRe       = regexp.MustCompile(`^[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}$`)
	xrdMTURe       = regexp.MustCompile(`^\s*MTU (\d+) bytes`)
)

// xrdIfaceEntries reads the router's own interfaces out of "show
// interfaces", with the addresses its configuration gives each.
func xrdIfaceEntries(shown string, cfg xrdConfig) []map[string]string {
	var out []map[string]string
	var entry map[string]string
	for _, line := range strings.Split(shown, "\n") {
		if m := xrdIfaceHeadRe.FindStringSubmatch(line); m != nil {
			entry = nil
			pod := xrdPodIface(m[1])
			if pod == m[1] {
				continue
			}
			state := "down"
			if m[3] == "up" {
				state = "up"
			}
			entry = map[string]string{"interface": pod, "guestInterface": m[1], "state": state}
			if addrs := cfg.addrs(pod).all(); len(addrs) > 0 {
				entry["addresses"] = strings.Join(addrs, ",")
			}
			out = append(out, entry)
			continue
		}
		if entry == nil {
			continue
		}
		if m := xrdHardwareRe.FindStringSubmatch(line); m != nil {
			entry["mac"] = xrdPodMAC(m[1])
		}
		if m := xrdMTURe.FindStringSubmatch(line); m != nil {
			mtu, _ := strconv.Atoi(m[1])
			if entry["interface"] != "lo" {
				mtu -= xrdFrame
			}
			entry["mtu"] = strconv.Itoa(mtu)
		}
	}
	// The loopback, the pod's own and the links by number, as the Linux read
	// lists them.
	rank := func(name string) int {
		switch {
		case name == "lo":
			return -3000
		case capabilities.IsLoopbackName(name):
			n, _ := strconv.Atoi(strings.TrimPrefix(name, "dum"))
			return -2000 + n
		case name == "eth0":
			return -1
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(name, xrdLinkPrefix))
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]["interface"]) < rank(out[j]["interface"]) })
	return out
}

func (XRDRouterDriver) GetEffectiveInterfaces(namespace, pod string) ([]map[string]string, error) {
	cfg, err := xrdFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	shown, err := xrdRead(namespace, pod, "show interfaces")
	if err != nil {
		return nil, err
	}
	return xrdIfaceEntries(shown, cfg), nil
}

func (d XRDRouterDriver) GetEffectiveInterface(namespace, pod, podInterface string) (map[string]string, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e["interface"] == podInterface {
			return e, nil
		}
	}
	return map[string]string{"interface": podInterface, "guestInterface": xrdIface(podInterface)}, nil
}

func (d XRDRouterDriver) GetEffectiveInterfaceStates(namespace, pod string) (map[string]bool, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	states := make(map[string]bool, len(entries))
	for _, e := range entries {
		states[e["interface"]] = e["state"] == "up"
	}
	return states, nil
}

// Interfaces is the same read as the node panel's, in the inspection's columns.
func (d XRDRouterDriver) Interfaces(namespace, pod string) (capabilities.Rows, error) {
	entries, err := d.GetEffectiveInterfaces(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := make(capabilities.Rows, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, map[string]string{
			"interface": e["interface"], "state": strings.ToUpper(e["state"]), "mtu": e["mtu"], "mac": e["mac"],
			"addresses": strings.ReplaceAll(e["addresses"], ",", ", "), "master": "", "parent": "",
		})
	}
	return rows, nil
}

var xrdProtocols = map[string]string{"C": "connected", "L": "local", "S": "static", "R": "rip", "O": "ospf", "i": "isis", "B": "bgp"}

var xrdViaRe = regexp.MustCompile(`\[(\d+)/(\d+)\] via (\S+?),`)

// xrdRouteRows reads "show route". A prefix opens a row at the margin with
// its code, and a line under it is the rest of the same path when the
// router wraps it, or one more path to the prefix.
func xrdRouteRows(text, family string) capabilities.Rows {
	var rows capabilities.Rows
	code, prefix := "", ""
	var pending string
	flush := func() {
		path := strings.TrimSpace(pending)
		pending = ""
		if prefix == "" || path == "" {
			return
		}
		protocol, known := xrdProtocols[strings.TrimRight(strings.Fields(code)[0], "*")]
		if !known {
			protocol = strings.ToLower(code)
		}
		row := map[string]string{"destination": prefix, "family": family, "protocol": protocol, "gateway": "", "interface": "", "distance": "", "metric": "", "status": ""}
		if m := xrdViaRe.FindStringSubmatch(path); m != nil {
			row["distance"], row["metric"], row["gateway"] = m[1], m[2], m[3]
		}
		// The interface closes the path when it has one, after the route's age.
		if last := strings.TrimSpace(path[strings.LastIndex(path, ",")+1:]); last != "" && unicode.IsUpper(rune(last[0])) && !strings.Contains(last, " ") {
			row["interface"] = xrdPodIface(last)
		}
		rows = append(rows, row)
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r ")
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if !strings.HasPrefix(line, " ") {
			flush()
			code, prefix = "", ""
			for i, field := range f {
				if _, err := netip.ParsePrefix(field); err == nil {
					code, prefix = strings.Join(f[:i], " "), field
					pending = strings.Join(f[i+1:], " ")
					break
				}
			}
			continue
		}
		if prefix == "" {
			continue
		}
		// One more path starts with its distance when the row has one already.
		if strings.HasPrefix(f[0], "[") && strings.Contains(pending, "] via ") {
			flush()
		}
		pending += " " + strings.Join(f, " ")
	}
	flush()
	return rows
}

func (XRDRouterDriver) Routes(namespace, pod string) (capabilities.Rows, error) {
	var rows capabilities.Rows
	for _, family := range []string{"4", "6"} {
		out, err := xrdRead(namespace, pod, "show route ipv"+family)
		if err != nil {
			return nil, err
		}
		rows = append(rows, xrdRouteRows(out, family)...)
	}
	return rows, nil
}

// xrdNeighborRows reads "show arp" and "show ipv6 neighbors": the address
// first, a MAC of three groups somewhere after it, the interface near the
// end. The router's own addresses are in the ARP table too and are left out.
func xrdNeighborRows(text string) capabilities.Rows {
	var rows capabilities.Rows
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		if _, err := netip.ParseAddr(f[0]); err != nil {
			continue
		}
		mac, state, iface := "", "", ""
		for i, field := range f[1:] {
			switch {
			case xrdMACRe.MatchString(field):
				mac = field
				if i+2 < len(f) {
					state = f[i+2]
				}
			case xrdPodIface(field) != field:
				iface = xrdPodIface(field)
			}
		}
		if mac == "" || iface == "" || state == "Interface" {
			continue
		}
		shown := "REACHABLE"
		if state == "Static" {
			shown = "PERMANENT"
		}
		rows = append(rows, map[string]string{"address": f[0], "interface": iface, "mac": xrdPodMAC(mac), "state": shown})
	}
	return rows
}

func (XRDRouterDriver) Neighbors(namespace, pod string) (capabilities.Rows, error) {
	var rows capabilities.Rows
	for _, command := range []string{"show arp", "show ipv6 neighbors"} {
		out, err := xrdRead(namespace, pod, command)
		if err != nil {
			return nil, err
		}
		rows = append(rows, xrdNeighborRows(out)...)
	}
	return rows, nil
}
