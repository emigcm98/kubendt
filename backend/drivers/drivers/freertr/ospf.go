package freertr

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

// OSPF on freeRtr, for IPv4 and OSPFv3 alike: one process of each in the
// lab's vrf, and an interface joins an area with lines of its own block.
// That is how the catalogue has OSPFv3 and the by-interface side of OSPF.
// freeRtr has no network statement and no passive by default, so it leaves
// those actions out, see freertrDeclined.

var _ capabilities.OSPFCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.OSPFInspector = (*FreeRtrRouterDriver)(nil)
var _ capabilities.OSPF6Capable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.OSPF6Inspector = (*FreeRtrRouterDriver)(nil)

// freertrOSPF is one of the two processes: the line that enters it, the
// prefix of its actions in the catalogue, its show and the route sources
// by freeRtr's names. RIP and BGP are processes, numbered as this driver
// numbers every one, and freeRtr has no kernel to take routes from.
type freertrOSPF struct {
	process string
	prefix  string
	name    string
	v6      bool
	show    string
	sources map[string]string
}

var (
	freertrOSPF2 = freertrOSPF{process: "router ospf4 1", prefix: "ospf_", name: "OSPF", show: "show ipv4 ospf 1",
		sources: map[string]string{"connected": "connected", "static": "static", "rip": "rip4 1", "bgp": "bgp4 1"}}
	freertrOSPF3 = freertrOSPF{process: "router ospf6 1", prefix: "ospf6_", name: "OSPFv3", v6: true, show: "show ipv6 ospf 1",
		sources: map[string]string{"connected": "connected", "static": "static", "ripng": "rip6 1", "bgp": "bgp6 1"}}
)

// An interface joins as it does on the other routers of the catalogue: a
// broadcast network, a priority that may win the election, and packets sent
// with a hop limit of 1. freeRtr's own start is point to point, priority 0
// and a hop limit of 255, which an FRR neighbour does not take.
const (
	freertrOSPFNetwork  = "network broadcast"
	freertrOSPFPriority = "priority 1"
	freertrOSPFHops     = "ttl-security 1"
)

// freertrInProcess is a row inside a routing process of the lab's vrf, which
// it makes when it is not there. Sent again the vrf changes nothing.
func freertrInProcess(process string, lines ...string) []string {
	return freertrRow(append([]string{process, "vrf " + freertrVRF}, lines...)...)
}

// freertrLeave takes an interface out of a process, with nothing to send
// when it is not in: the router refuses that, and an interface is out of
// its processes once its address goes.
func freertrLeave(cfg freertrConfig, process, iface string) [][]string {
	block, _ := cfg.iface(iface)
	for _, l := range block {
		if l == process+" enable" {
			return freertrIn(iface, "no "+process+" enable")
		}
	}
	return nil
}

// freertrArea is an area as freeRtr takes it, a number: 5 for 0.0.0.5.
func freertrArea(area string) string {
	area = strings.TrimSpace(area)
	if a, err := netip.ParseAddr(area); err == nil && a.Is4() {
		b := a.As4()
		return strconv.FormatUint(uint64(b[0])<<24|uint64(b[1])<<16|uint64(b[2])<<8|uint64(b[3]), 10)
	}
	return area
}

// on is the process's lines inside an interface's block.
func (o freertrOSPF) on(iface string, lines ...string) [][]string {
	prefixed := make([]string, len(lines))
	for i, l := range lines {
		if rest, no := strings.CutPrefix(l, "no "); no {
			prefixed[i] = "no " + o.process + " " + rest
		} else {
			prefixed[i] = o.process + " " + l
		}
	}
	return freertrIn(iface, prefixed...)
}

// newArea is the lines that make an area. Over IPv4 it stops advertising the
// router's host name: freeRtr sends it in an opaque LSA without announcing
// that it speaks them, and an FRR neighbour never gets past the exchange.
func (o freertrOSPF) newArea(area string) []string {
	if o.v6 {
		return []string{"area " + area + " enable"}
	}
	return []string{"area " + area + " enable", "no area " + area + " hostname"}
}

// freertrIsLoopback says whether the platform's name is a loopback's.
func freertrIsLoopback(iface string) bool {
	return iface == "lo" || capabilities.IsLoopbackName(iface)
}

// A loopback joins as freeRtr has it, point to point: as a broadcast
// network it is advertised as a transit one with nobody on it, which an FRR
// neighbour makes no route of.
func (o freertrOSPF) join(iface, area string) []string {
	if freertrIsLoopback(iface) {
		return o.on(iface, "enable", "area "+area)[0]
	}
	return o.on(iface, "enable", "area "+area, freertrOSPFNetwork, freertrOSPFPriority, freertrOSPFHops)[0]
}

// freertrResetNetworkType is the type an interface joined with.
func freertrResetNetworkType(iface string) string {
	if freertrIsLoopback(iface) {
		return "network point2point"
	}
	return freertrOSPFNetwork
}

func (o freertrOSPF) setRouterID(routerID string) [][]string {
	return [][]string{freertrInProcess(o.process, "router-id "+routerID)}
}

// freeRtr has no "no router-id": none is 0.0.0.0, with which it forms no
// adjacency, so a router that holds an address goes back to the id the
// driver picks for it, see freertrRouterID.
func (o freertrOSPF) removeRouterID() [][]string {
	return [][]string{freertrInProcess(o.process, "router-id 0.0.0.0")}
}

func (o freertrOSPF) addInterface(iface, area string) [][]string {
	n := freertrArea(area)
	return [][]string{freertrInProcess(o.process, o.newArea(n)...), o.join(iface, n)}
}

func (o freertrOSPF) redistribute(r capabilities.Redistribution) [][]string {
	return freertrRedistribution(o.process, "", o.sources[r.Source], r.Metric)
}

// freertrLabMap is the route-map a redistribution of connected or static
// routes goes through. The pod's own interface is in the lab's vrf, so its
// network and the default route the image gives the router count as
// connected and static: the map leaves out what leaves by that interface.
const freertrLabMap = "kubendt-lab"

var freertrLabMapRow = freertrRow("route-map "+freertrLabMap, "sequence 10 action deny", "sequence 10 match interface ethernet0", "sequence 20 action permit")

// freertrRedistribution is the rows that put a source's routes into a
// process, the source by freeRtr's name and afi what IS-IS says ahead of the
// line for its other family. The map goes first each time, a line that
// names one not there is refused, and the metric last, as the router reads
// the line.
func freertrRedistribution(process, afi, source string, metric *int) [][]string {
	var rows [][]string
	line := afi + "redistribute " + source
	if source == "connected" || source == "static" {
		rows = append(rows, freertrLabMapRow)
		line += " route-map " + freertrLabMap
	}
	if metric != nil {
		line += " metric " + strconv.Itoa(*metric)
	}
	return append(rows, freertrInProcess(process, line))
}

// freertrOSPFTimers is hello and dead in the router's milliseconds.
func freertrOSPFTimers(hello, dead int) []string {
	return []string{"hello-time " + strconv.Itoa(hello*1000), "dead-time " + strconv.Itoa(dead*1000)}
}

var freertrNetworkTypes = map[string]string{"broadcast": "broadcast", "point-to-point": "point2point", "point-to-multipoint": "point2multipoint", "non-broadcast": "nonbroadcast"}

func freertrOSPFNetworkType(networkType string) string {
	return "network " + freertrNetworkTypes[networkType]
}

// freertrAreaKind is the area type freeRtr has for one of the catalogue's.
// Its stub and nssa areas take the default route alone from their border
// router, which the catalogue calls totally-stub and totally-nssa, and it
// has no area that keeps the other areas' summaries: "" for those.
func freertrAreaKind(areaType string) string {
	if kind, totally := strings.CutPrefix(areaType, "totally-"); totally {
		return kind
	}
	return ""
}

func (o freertrOSPF) setAreaType(area, areaType string) [][]string {
	n := freertrArea(area)
	return [][]string{freertrInProcess(o.process, append(o.newArea(n), "area "+n+" "+strings.TrimPrefix(areaType, "totally-"))...)}
}

func (o freertrOSPF) removeAreaType(area, areaType string) [][]string {
	return [][]string{freertrInProcess(o.process, "no area "+freertrArea(area)+" "+strings.TrimPrefix(areaType, "totally-"))}
}

// ─── OSPF for IPv4 ───────────────────────────────────────────────────────────

func (FreeRtrRouterDriver) OSPFSetRouterID(routerID string) [][]string {
	return freertrOSPF2.setRouterID(routerID)
}
func (FreeRtrRouterDriver) OSPFRemoveRouterID() [][]string { return freertrOSPF2.removeRouterID() }
func (FreeRtrRouterDriver) OSPFAddInterface(iface, area string) [][]string {
	return freertrOSPF2.addInterface(iface, area)
}

// Leaving takes the interface's OSPF settings with it.
func (FreeRtrRouterDriver) OSPFRemoveInterface(iface, area string) [][]string {
	return freertrOSPF2.on(iface, "no enable")
}
func (FreeRtrRouterDriver) OSPFPassiveInterface(iface string) [][]string {
	return freertrOSPF2.on(iface, "passive")
}
func (FreeRtrRouterDriver) OSPFRemovePassiveInterface(iface string) [][]string {
	return freertrOSPF2.on(iface, "no passive")
}
func (FreeRtrRouterDriver) OSPFRedistribute(r capabilities.Redistribution) [][]string {
	return freertrOSPF2.redistribute(r)
}
func (FreeRtrRouterDriver) OSPFRemoveRedistribute(source string) [][]string {
	return [][]string{freertrInProcess(freertrOSPF2.process, "no redistribute "+freertrOSPF2.sources[source])}
}

// freeRtr originates a default route area by area: these stand for a
// process that has the backbone alone.
func (FreeRtrRouterDriver) OSPFOriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF2.process, "area 0 default-originate")}
}
func (FreeRtrRouterDriver) OSPFRemoveOriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF2.process, "no area 0 default-originate")}
}
func (FreeRtrRouterDriver) OSPFSetCost(iface string, cost int) [][]string {
	return freertrOSPF2.on(iface, "cost "+strconv.Itoa(cost))
}
func (FreeRtrRouterDriver) OSPFRemoveCost(iface string) [][]string {
	return freertrOSPF2.on(iface, "no cost")
}
func (FreeRtrRouterDriver) OSPFSetPriority(iface string, priority int) [][]string {
	return freertrOSPF2.on(iface, "priority "+strconv.Itoa(priority))
}

// Priority, timers and network type have no "no" on freeRtr: resetting one
// sets the value an interface joined with.
func (FreeRtrRouterDriver) OSPFRemovePriority(iface string) [][]string {
	return freertrOSPF2.on(iface, freertrOSPFPriority)
}
func (FreeRtrRouterDriver) OSPFSetTimers(iface string, hello, dead int) [][]string {
	return freertrOSPF2.on(iface, freertrOSPFTimers(hello, dead)...)
}
func (FreeRtrRouterDriver) OSPFRemoveTimers(iface string) [][]string {
	return freertrOSPF2.on(iface, freertrOSPFTimers(10, 40)...)
}
func (FreeRtrRouterDriver) OSPFSetNetworkType(iface, networkType string) [][]string {
	return freertrOSPF2.on(iface, freertrOSPFNetworkType(networkType))
}
func (FreeRtrRouterDriver) OSPFRemoveNetworkType(iface string) [][]string {
	return freertrOSPF2.on(iface, freertrResetNetworkType(iface))
}
func (FreeRtrRouterDriver) OSPFSetAreaType(area, areaType string) [][]string {
	return freertrOSPF2.setAreaType(area, areaType)
}
func (FreeRtrRouterDriver) OSPFRemoveAreaType(area, areaType string) [][]string {
	return freertrOSPF2.removeAreaType(area, areaType)
}

// A plain key is freeRtr's "clear", its type when none is named.
func (FreeRtrRouterDriver) OSPFSetAuthentication(iface, authType, key string, keyID int) [][]string {
	if authType == "md5" {
		return freertrOSPF2.on(iface, "authen-type md5", "authen-id "+strconv.Itoa(keyID), "password "+key)
	}
	return freertrOSPF2.on(iface, "authen-type clear", "no authen-id", "password "+key)
}
func (FreeRtrRouterDriver) OSPFRemoveAuthentication(iface, authType string, keyID int) [][]string {
	return freertrOSPF2.on(iface, "no authen-type", "no authen-id", "no password")
}

func (FreeRtrRouterDriver) OSPFSetBFD(iface string) [][]string {
	return freertrBFDAsk(iface, freertrOSPF2.process, false)
}

func (FreeRtrRouterDriver) OSPFRemoveBFD(iface string) [][]string {
	return freertrOSPF2.on(iface, "no bfd")
}

// Declined, see freertrDeclined: the actions never reach these.
func (FreeRtrRouterDriver) OSPFAddNetwork(network, area string) [][]string    { return nil }
func (FreeRtrRouterDriver) OSPFRemoveNetwork(network, area string) [][]string { return nil }
func (FreeRtrRouterDriver) OSPFPassiveDefault() [][]string                    { return nil }
func (FreeRtrRouterDriver) OSPFRemovePassiveDefault() [][]string              { return nil }
func (FreeRtrRouterDriver) OSPFNoPassive(iface string) [][]string             { return nil }
func (FreeRtrRouterDriver) OSPFRemoveNoPassive(iface string) [][]string       { return nil }
func (FreeRtrRouterDriver) OSPFMTUIgnore(iface string) [][]string             { return nil }
func (FreeRtrRouterDriver) OSPFRemoveMTUIgnore(iface string) [][]string       { return nil }
func (FreeRtrRouterDriver) OSPFAddAreaRange(area, cidr string) [][]string     { return nil }
func (FreeRtrRouterDriver) OSPFRemoveAreaRange(area, cidr string) [][]string  { return nil }

// ─── OSPFv3 ──────────────────────────────────────────────────────────────────

func (FreeRtrRouterDriver) OSPF6SetRouterID(routerID string) [][]string {
	return freertrOSPF3.setRouterID(routerID)
}
func (FreeRtrRouterDriver) OSPF6RemoveRouterID() [][]string { return freertrOSPF3.removeRouterID() }
func (FreeRtrRouterDriver) OSPF6AddInterface(iface, area string) [][]string {
	return freertrOSPF3.addInterface(iface, area)
}
func (FreeRtrRouterDriver) OSPF6RemoveInterface(iface, area string) [][]string {
	return freertrOSPF3.on(iface, "no enable")
}
func (FreeRtrRouterDriver) OSPF6PassiveInterface(iface string) [][]string {
	return freertrOSPF3.on(iface, "passive")
}
func (FreeRtrRouterDriver) OSPF6RemovePassiveInterface(iface string) [][]string {
	return freertrOSPF3.on(iface, "no passive")
}
func (FreeRtrRouterDriver) OSPF6Redistribute(r capabilities.Redistribution) [][]string {
	return freertrOSPF3.redistribute(r)
}
func (FreeRtrRouterDriver) OSPF6RemoveRedistribute(source string) [][]string {
	return [][]string{freertrInProcess(freertrOSPF3.process, "no redistribute "+freertrOSPF3.sources[source])}
}
func (FreeRtrRouterDriver) OSPF6OriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF3.process, "area 0 default-originate")}
}
func (FreeRtrRouterDriver) OSPF6RemoveOriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF3.process, "no area 0 default-originate")}
}
func (FreeRtrRouterDriver) OSPF6SetCost(iface string, cost int) [][]string {
	return freertrOSPF3.on(iface, "cost "+strconv.Itoa(cost))
}
func (FreeRtrRouterDriver) OSPF6RemoveCost(iface string) [][]string {
	return freertrOSPF3.on(iface, "no cost")
}
func (FreeRtrRouterDriver) OSPF6SetPriority(iface string, priority int) [][]string {
	return freertrOSPF3.on(iface, "priority "+strconv.Itoa(priority))
}
func (FreeRtrRouterDriver) OSPF6RemovePriority(iface string) [][]string {
	return freertrOSPF3.on(iface, freertrOSPFPriority)
}
func (FreeRtrRouterDriver) OSPF6SetTimers(iface string, hello, dead int) [][]string {
	return freertrOSPF3.on(iface, freertrOSPFTimers(hello, dead)...)
}
func (FreeRtrRouterDriver) OSPF6RemoveTimers(iface string) [][]string {
	return freertrOSPF3.on(iface, freertrOSPFTimers(10, 40)...)
}
func (FreeRtrRouterDriver) OSPF6SetNetworkType(iface, networkType string) [][]string {
	return freertrOSPF3.on(iface, freertrOSPFNetworkType(networkType))
}
func (FreeRtrRouterDriver) OSPF6RemoveNetworkType(iface string) [][]string {
	return freertrOSPF3.on(iface, freertrResetNetworkType(iface))
}
func (FreeRtrRouterDriver) OSPF6SetAreaType(area, areaType string) [][]string {
	return freertrOSPF3.setAreaType(area, areaType)
}
func (FreeRtrRouterDriver) OSPF6RemoveAreaType(area, areaType string) [][]string {
	return freertrOSPF3.removeAreaType(area, areaType)
}

func (FreeRtrRouterDriver) OSPF6SetBFD(iface string) [][]string {
	return freertrBFDAsk(iface, freertrOSPF3.process, true)
}

func (FreeRtrRouterDriver) OSPF6RemoveBFD(iface string) [][]string {
	return freertrOSPF3.on(iface, "no bfd")
}

// Declined, see freertrDeclined: the actions never reach these.
func (FreeRtrRouterDriver) OSPF6MTUIgnore(iface string) [][]string            { return nil }
func (FreeRtrRouterDriver) OSPF6RemoveMTUIgnore(iface string) [][]string      { return nil }
func (FreeRtrRouterDriver) OSPF6AddAreaRange(area, cidr string) [][]string    { return nil }
func (FreeRtrRouterDriver) OSPF6RemoveAreaRange(area, cidr string) [][]string { return nil }

// ─── What the router holds ───────────────────────────────────────────────────

// freertrRouterID is the id a process gets when none was set, since freeRtr
// picks none on its own: the highest IPv4 address of a loopback, as other
// routers choose theirs. With none it is made from the first interface's
// MAC and not from an interface's address, which other routers fall back
// to: freeRtr computes no route over IPv4 when its id is also the address
// it is the designated router with. 0.0.0.0 when it has no interface.
func freertrRouterID(cfg freertrConfig) string {
	var loopback, mac netip.Addr
	for _, name := range cfg.ifaceNames() {
		if name == "ethernet0" {
			continue
		}
		block := cfg.blocks["interface "+name]
		a := freertrAddrsOf(block, false)
		for _, held := range append([]string{a.own}, a.more...) {
			p, ok := freertrHeld(held)
			if ok && strings.HasPrefix(name, "loopback") && (!loopback.IsValid() || loopback.Less(p.Addr())) {
				loopback = p.Addr()
			}
		}
		for _, line := range block {
			if rest, found := strings.CutPrefix(line, "macaddr "); found && !mac.IsValid() {
				if hex := strings.ReplaceAll(rest, ".", ""); len(hex) == 12 {
					if n, err := strconv.ParseUint(hex[4:], 16, 32); err == nil {
						mac = netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
					}
				}
			}
		}
	}
	for _, id := range []netip.Addr{loopback, mac} {
		if id.IsValid() {
			return id.String()
		}
	}
	return "0.0.0.0"
}

// routerID is the id a process holds, "" for none.
func (c freertrConfig) routerID(process string) string {
	for _, l := range c.blocks[process] {
		if id, ok := strings.CutPrefix(l, "router-id "); ok && id != "0.0.0.0" {
			return id
		}
	}
	return ""
}

// areas lists the areas a process has, as their numbers.
func (c freertrConfig) areas(process string) []string {
	var out []string
	for _, line := range c.blocks[process] {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "area" && f[2] == "enable" {
			out = append(out, f[1])
		}
	}
	return out
}

func (c freertrConfig) processHas(process, line string) bool {
	for _, l := range c.blocks[process] {
		if l == line {
			return true
		}
	}
	return false
}

// kind is the action without its protocol, "add_interface" for both
// ospf_add_interface and ospf6_add_interface, false for another's action.
func (o freertrOSPF) kind(a types.ActionEntry) (string, bool) {
	return strings.CutPrefix(a.Type, o.prefix)
}

// reads says which of the process's actions are built from the router's
// config, or refused for what they ask, when their turn comes.
func (o freertrOSPF) reads(a types.ActionEntry) bool {
	kind, mine := o.kind(a)
	if !mine {
		return false
	}
	switch kind {
	case "add_interface", "remove_interface", "remove_router_id", "originate_default", "remove_originate_default",
		"set_network_type", "remove_network_type", "set_area_type", "set_bfd", "remove_bfd":
		return true
	case "remove_timers":
		// Only OSPF for IPv4 has the network types that start on other timers.
		return !o.v6
	}
	return o.refusal(a) != nil
}

// refusal is why freeRtr cannot do what an action asks whatever it holds,
// nil when it can.
func (o freertrOSPF) refusal(a types.ActionEntry) error {
	kind, mine := o.kind(a)
	if !mine {
		return nil
	}
	switch kind {
	case "redistribute", "remove_redistribute":
		if a.Redistribute == "kernel" {
			return fmt.Errorf("%s: freeRtr forwards outside the kernel and has no kernel routes to redistribute", a.Type)
		}
		if a.MetricType == 2 {
			return fmt.Errorf("%s: freeRtr redistributes as external type 1", a.Type)
		}
	case "set_area_type":
		if freertrAreaKind(a.AreaType) == "" {
			return fmt.Errorf("%s: a stub or nssa area of freeRtr takes the default route alone, which is totally-%s", a.Type, a.AreaType)
		}
	}
	return nil
}

// fromConfig builds the process's actions that depend on what the router
// holds.
func (o freertrOSPF) fromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	kind, _ := o.kind(a)
	switch kind {
	case "remove_router_id":
		return o.setRouterID(freertrRouterID(cfg)), nil
	case "add_interface":
		block, there := cfg.iface(a.Iface)
		if !there {
			return nil, fmt.Errorf("the router has no interface %s", a.Iface)
		}
		if freertrAddrsOf(block, o.v6).own == "" {
			return nil, fmt.Errorf("%s: %s has no %s address, which %s runs on in freeRtr", a.Type, a.Iface, map[bool]string{false: "IPv4", true: "IPv6"}[o.v6], o.name)
		}
		area := freertrArea(a.OSPFArea)
		var process []string
		if cfg.routerID(o.process) == "" {
			process = append(process, "router-id "+freertrRouterID(cfg))
		}
		// An area that is there refuses to be made again.
		if !cfg.processHas(o.process, "area "+area+" enable") {
			process = append(process, o.newArea(area)...)
		}
		var rows [][]string
		if len(process) > 0 {
			rows = append(rows, freertrInProcess(o.process, process...))
		}
		joined, inArea := false, false
		for _, l := range block {
			joined = joined || l == o.process+" enable"
			inArea = inArea || l == o.process+" area "+area
		}
		switch {
		case !joined:
			rows = append(rows, o.join(a.Iface, area))
		case !inArea:
			// It moves with what it was told since it joined.
			rows = append(rows, o.on(a.Iface, "area "+area)...)
		}
		return rows, nil
	case "remove_interface":
		return freertrLeave(cfg, o.process, a.Iface), nil
	case "set_bfd", "remove_bfd":
		return freertrBFDFromConfig(cfg, a)
	case "originate_default", "remove_originate_default":
		set := kind == "originate_default"
		areas := cfg.areas(o.process)
		if set && len(areas) == 0 {
			return nil, fmt.Errorf("%s: the router has no %s area yet, and freeRtr originates the default route area by area", a.Type, o.name)
		}
		var lines []string
		for _, n := range areas {
			switch has := cfg.processHas(o.process, "area "+n+" default-originate"); {
			case set && !has:
				lines = append(lines, "area "+n+" default-originate")
			case !set && has:
				lines = append(lines, "no area "+n+" default-originate")
			}
		}
		if len(lines) == 0 {
			return nil, nil
		}
		return [][]string{freertrInProcess(o.process, lines...)}, nil
	case "set_network_type", "remove_network_type":
		line := freertrResetNetworkType(a.Iface)
		if kind == "set_network_type" {
			line = freertrOSPFNetworkType(a.NetworkType)
		}
		// A change of type puts the timers back to its own, so they follow it.
		lines := []string{line}
		block, _ := cfg.iface(a.Iface)
		for _, l := range block {
			if rest, ok := strings.CutPrefix(l, o.process+" "); ok && (strings.HasPrefix(rest, "hello-time ") || strings.HasPrefix(rest, "dead-time ")) {
				lines = append(lines, rest)
			}
		}
		return o.on(a.Iface, lines...), nil
	case "remove_timers":
		// The types with no broadcast start at 30 s and 120 s, the others at 10 and 40.
		hello, dead := 10, 40
		block, _ := cfg.iface(a.Iface)
		for _, l := range block {
			if l == o.process+" network nonbroadcast" || l == o.process+" network point2multipoint" {
				hello, dead = 30, 120
			}
		}
		return o.on(a.Iface, freertrOSPFTimers(hello, dead)...), nil
	case "set_area_type":
		area := freertrArea(a.OSPFArea)
		var lines []string
		if !cfg.processHas(o.process, "area "+area+" enable") {
			lines = o.newArea(area)
		}
		return [][]string{freertrInProcess(o.process, append(lines, "area "+area+" "+freertrAreaKind(a.AreaType))...)}, nil
	}
	return nil, fmt.Errorf("freeRtr does not read its configuration for %s", a.Type)
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// freertrProcessRead runs a show of a routing process. One that was never
// made has nothing to show, which is no error.
func freertrProcessRead(namespace, pod, command string) ([]map[string]string, error) {
	out, err := freertrRead(namespace, pod, command)
	if err != nil {
		if strings.Contains(err.Error(), "no such process") {
			return nil, nil
		}
		return nil, err
	}
	return freertrTable(out), nil
}

func freertrTitle(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// neighbors lists the neighbours by router id. freeRtr tells their state
// and not their role, priority or dead time.
func (o freertrOSPF) neighbors(namespace, pod string) (capabilities.Rows, error) {
	table, err := freertrProcessRead(namespace, pod, o.show+" neighbor")
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range table {
		row := map[string]string{"neighbor": r["routerid"], "interface": freertrPodIface(r["interface"]), "state": freertrTitle(r["state"]), "role": "", "priority": "", "dead_time": ""}
		if !o.v6 {
			row["address"] = r["address"]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// ifaces reads the interfaces of the process from the config, with freeRtr's
// own values for what it does not write: point to point, a cost of 10, a
// priority of 0, hello every 10 s and dead after 40.
func (o freertrOSPF) ifaces(cfg freertrConfig) []map[string]string {
	var out []map[string]string
	for _, name := range cfg.ifaceNames() {
		block := cfg.blocks["interface "+name]
		row := map[string]string{"interface": freertrPodIface(name), "area": "", "state": "", "cost": "10", "priority": "0", "hello": "10", "dead": "40", "passive": "", "network_type": "point-to-point", "address": ""}
		if own, ok := freertrHeld(freertrAddrsOf(block, o.v6).own); ok {
			row["address"] = own.String()
		}
		joined := false
		for _, line := range block {
			rest, ok := strings.CutPrefix(line, o.process+" ")
			if !ok {
				continue
			}
			f := strings.Fields(rest)
			switch {
			case rest == "enable":
				joined = true
			case rest == "passive":
				row["passive"] = "yes"
			case len(f) == 2 && (f[0] == "area" || f[0] == "cost" || f[0] == "priority"):
				row[f[0]] = f[1]
			case len(f) == 2 && (f[0] == "hello-time" || f[0] == "dead-time"):
				if ms, err := strconv.Atoi(f[1]); err == nil {
					row[strings.TrimSuffix(f[0], "-time")] = strconv.Itoa(ms / 1000)
				}
			case len(f) == 2 && f[0] == "network":
				for ours, theirs := range freertrNetworkTypes {
					if theirs == f[1] {
						row["network_type"] = ours
					}
				}
			}
		}
		if joined {
			out = append(out, row)
		}
	}
	return out
}

func (FreeRtrRouterDriver) OSPFNeighbors(namespace, pod string) (capabilities.Rows, error) {
	return freertrOSPF2.neighbors(namespace, pod)
}

func (FreeRtrRouterDriver) OSPF6Neighbors(namespace, pod string) (capabilities.Rows, error) {
	return freertrOSPF3.neighbors(namespace, pod)
}

// OSPFInterfaces adds to the config's view how many neighbours each
// interface has, which the router counts.
func (FreeRtrRouterDriver) OSPFInterfaces(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	counted, err := freertrProcessRead(namespace, pod, freertrOSPF2.show+" interface")
	if err != nil {
		return nil, err
	}
	neighbors := map[string]string{}
	for _, r := range counted {
		neighbors[freertrPodIface(r["interface"])] = r["neighbors"]
	}
	rows := capabilities.Rows{}
	for _, r := range freertrOSPF2.ifaces(cfg) {
		delete(r, "hello")
		delete(r, "dead")
		r["bandwidth"], r["neighbors"] = "", neighbors[r["interface"]]
		rows = append(rows, r)
	}
	return rows, nil
}

func (FreeRtrRouterDriver) OSPF6Interfaces(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range freertrOSPF3.ifaces(cfg) {
		delete(r, "network_type")
		delete(r, "address")
		rows = append(rows, r)
	}
	return rows, nil
}
