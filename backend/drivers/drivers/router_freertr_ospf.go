package drivers

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

// OSPFv3 on freeRtr: one process in the lab's vrf, and an interface joins an
// area with lines of its own block, which is how the catalogue has OSPFv3.
// What freeRtr does its own way is in the reads of freertrOSPF6FromConfig.

var _ capabilities.OSPF6Capable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.OSPF6Inspector = (*FreeRtrRouterDriver)(nil)

const freertrOSPF6 = "router ospf6 1"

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

// freertrArea is an area as freeRtr takes it, a number: 5 for 0.0.0.5.
func freertrArea(area string) string {
	area = strings.TrimSpace(area)
	if a, err := netip.ParseAddr(area); err == nil && a.Is4() {
		b := a.As4()
		return strconv.FormatUint(uint64(b[0])<<24|uint64(b[1])<<16|uint64(b[2])<<8|uint64(b[3]), 10)
	}
	return area
}

func (FreeRtrRouterDriver) OSPF6SetRouterID(routerID string) [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "router-id "+routerID)}
}

// freeRtr has no "no router-id": none is 0.0.0.0, with which it forms no
// adjacency, so a router that holds an address goes back to the id the
// driver picks for it, see freertrRouterID.
func (FreeRtrRouterDriver) OSPF6RemoveRouterID() [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "router-id 0.0.0.0")}
}

// freertrRouterID is the id a process gets when none was set, since freeRtr
// picks none on its own: the highest IPv4 address of a loopback, of any
// interface when no loopback has one, as other routers choose theirs. With
// no IPv4 address it is made from the first interface's MAC, 0.0.0.0 when
// the router has no interface either.
func freertrRouterID(cfg freertrConfig) string {
	var loopback, other, mac netip.Addr
	for _, name := range cfg.ifaceNames() {
		if name == "ethernet0" {
			continue
		}
		block := cfg.blocks["interface "+name]
		a := freertrAddrsOf(block, false)
		for _, held := range append([]string{a.own}, a.more...) {
			p, ok := freertrHeld(held)
			switch {
			case !ok:
			case strings.HasPrefix(name, "loopback"):
				if !loopback.IsValid() || loopback.Less(p.Addr()) {
					loopback = p.Addr()
				}
			case !other.IsValid() || other.Less(p.Addr()):
				other = p.Addr()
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
	for _, id := range []netip.Addr{loopback, other, mac} {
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

func freertrOSPF6Join(iface, area string) []string {
	return freertrIn(iface, freertrOSPF6+" enable", freertrOSPF6+" area "+area, freertrOSPF6+" "+freertrOSPFNetwork, freertrOSPF6+" "+freertrOSPFPriority, freertrOSPF6+" "+freertrOSPFHops)[0]
}

func (FreeRtrRouterDriver) OSPF6AddInterface(iface, area string) [][]string {
	n := freertrArea(area)
	return [][]string{freertrInProcess(freertrOSPF6, "area "+n+" enable"), freertrOSPF6Join(iface, n)}
}

// Leaving takes the interface's OSPFv3 settings with it.
func (FreeRtrRouterDriver) OSPF6RemoveInterface(iface, area string) [][]string {
	return freertrIn(iface, "no "+freertrOSPF6+" enable")
}

func (FreeRtrRouterDriver) OSPF6PassiveInterface(iface string) [][]string {
	return freertrIn(iface, freertrOSPF6+" passive")
}

func (FreeRtrRouterDriver) OSPF6RemovePassiveInterface(iface string) [][]string {
	return freertrIn(iface, "no "+freertrOSPF6+" passive")
}

// freertrSources6 are the route sources by freeRtr's names. RIPng and BGP
// are processes, numbered as this driver numbers every one. It has no kernel.
var freertrSources6 = map[string]string{"connected": "connected", "static": "static", "ripng": "rip6 1", "bgp": "bgp6 1"}

func (FreeRtrRouterDriver) OSPF6Redistribute(r capabilities.Redistribution) [][]string {
	line := "redistribute " + freertrSources6[r.Source]
	if r.Metric != nil {
		line += " metric " + strconv.Itoa(*r.Metric)
	}
	return [][]string{freertrInProcess(freertrOSPF6, line)}
}

func (FreeRtrRouterDriver) OSPF6RemoveRedistribute(source string) [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "no redistribute "+freertrSources6[source])}
}

// freeRtr originates a default route area by area: these stand for a
// process that has the backbone alone.
func (FreeRtrRouterDriver) OSPF6OriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "area 0 default-originate")}
}

func (FreeRtrRouterDriver) OSPF6RemoveOriginateDefault() [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "no area 0 default-originate")}
}

// Declined, see DeclinesAction: the actions never reach these.
func (FreeRtrRouterDriver) OSPF6MTUIgnore(iface string) [][]string            { return nil }
func (FreeRtrRouterDriver) OSPF6RemoveMTUIgnore(iface string) [][]string      { return nil }
func (FreeRtrRouterDriver) OSPF6SetBFD(iface, profile string) [][]string      { return nil }
func (FreeRtrRouterDriver) OSPF6RemoveBFD(iface string) [][]string            { return nil }
func (FreeRtrRouterDriver) OSPF6AddAreaRange(area, cidr string) [][]string    { return nil }
func (FreeRtrRouterDriver) OSPF6RemoveAreaRange(area, cidr string) [][]string { return nil }

func (FreeRtrRouterDriver) OSPF6SetCost(iface string, cost int) [][]string {
	return freertrIn(iface, freertrOSPF6+" cost "+strconv.Itoa(cost))
}

func (FreeRtrRouterDriver) OSPF6RemoveCost(iface string) [][]string {
	return freertrIn(iface, "no "+freertrOSPF6+" cost")
}

func (FreeRtrRouterDriver) OSPF6SetPriority(iface string, priority int) [][]string {
	return freertrIn(iface, freertrOSPF6+" priority "+strconv.Itoa(priority))
}

// Priority, timers and network type have no "no" on freeRtr: resetting one
// sets the value an interface joined with.
func (FreeRtrRouterDriver) OSPF6RemovePriority(iface string) [][]string {
	return freertrIn(iface, freertrOSPF6+" "+freertrOSPFPriority)
}

// freertrOSPFTimers is hello and dead in the router's milliseconds.
func freertrOSPFTimers(process string, hello, dead int) []string {
	return []string{process + " hello-time " + strconv.Itoa(hello*1000), process + " dead-time " + strconv.Itoa(dead*1000)}
}

func (FreeRtrRouterDriver) OSPF6SetTimers(iface string, hello, dead int) [][]string {
	return freertrIn(iface, freertrOSPFTimers(freertrOSPF6, hello, dead)...)
}

func (FreeRtrRouterDriver) OSPF6RemoveTimers(iface string) [][]string {
	return freertrIn(iface, freertrOSPFTimers(freertrOSPF6, 10, 40)...)
}

func freertrOSPFNetworkType(networkType string) string {
	if networkType == "point-to-point" {
		return "network point2point"
	}
	return "network " + networkType
}

func (FreeRtrRouterDriver) OSPF6SetNetworkType(iface, networkType string) [][]string {
	return freertrIn(iface, freertrOSPF6+" "+freertrOSPFNetworkType(networkType))
}

func (FreeRtrRouterDriver) OSPF6RemoveNetworkType(iface string) [][]string {
	return freertrIn(iface, freertrOSPF6+" "+freertrOSPFNetwork)
}

// freertrAreaKind is the area type freeRtr has for one of the catalogue's,
// "" for the totally stubby ones: it has no way to keep the summaries out.
func freertrAreaKind(areaType string) string {
	if areaType == "stub" || areaType == "nssa" {
		return areaType
	}
	return ""
}

func (FreeRtrRouterDriver) OSPF6SetAreaType(area, areaType string) [][]string {
	n := freertrArea(area)
	return [][]string{freertrInProcess(freertrOSPF6, "area "+n+" enable", "area "+n+" "+strings.TrimPrefix(areaType, "totally-"))}
}

func (FreeRtrRouterDriver) OSPF6RemoveAreaType(area, areaType string) [][]string {
	return [][]string{freertrInProcess(freertrOSPF6, "no area "+freertrArea(area)+" "+strings.TrimPrefix(areaType, "totally-"))}
}

// freertrOSPF6Reads says which OSPFv3 actions are built from the router's
// config, or refused for what they ask, when their turn comes.
func freertrOSPF6Reads(a types.ActionEntry) bool {
	switch a.Type {
	case "ospf6_add_interface", "ospf6_remove_router_id", "ospf6_originate_default", "ospf6_remove_originate_default",
		"ospf6_set_network_type", "ospf6_remove_network_type", "ospf6_set_area_type":
		return true
	case "ospf6_redistribute":
		return a.Redistribute == "kernel" || a.MetricType == 2
	case "ospf6_remove_redistribute":
		return a.Redistribute == "kernel"
	}
	return false
}

// freertrOSPF6Refusal is why freeRtr cannot do what an OSPFv3 action asks
// whatever it holds, nil when it can.
func freertrOSPF6Refusal(a types.ActionEntry) error {
	switch a.Type {
	case "ospf6_redistribute", "ospf6_remove_redistribute":
		if a.Redistribute == "kernel" {
			return fmt.Errorf("%s: freeRtr forwards outside the kernel and has no kernel routes to redistribute", a.Type)
		}
		if a.MetricType == 2 {
			return fmt.Errorf("%s: freeRtr redistributes as external type 1", a.Type)
		}
	case "ospf6_set_area_type":
		if freertrAreaKind(a.AreaType) == "" {
			return fmt.Errorf("%s: freeRtr has stub and nssa areas, not %s", a.Type, a.AreaType)
		}
	}
	return nil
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

// freertrOSPF6FromConfig builds the OSPFv3 actions that depend on what the
// router holds.
func freertrOSPF6FromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	switch a.Type {
	case "ospf6_remove_router_id":
		return [][]string{freertrInProcess(freertrOSPF6, "router-id "+freertrRouterID(cfg))}, nil
	case "ospf6_add_interface":
		block, there := cfg.iface(a.Iface)
		if !there {
			return nil, fmt.Errorf("the router has no interface %s", a.Iface)
		}
		if freertrAddrsOf(block, true).own == "" {
			return nil, fmt.Errorf("%s: %s has no IPv6 address, which OSPFv3 runs on in freeRtr", a.Type, a.Iface)
		}
		area := freertrArea(a.OSPFArea)
		var process []string
		if cfg.routerID(freertrOSPF6) == "" {
			process = append(process, "router-id "+freertrRouterID(cfg))
		}
		// An area that is there refuses to be made again.
		if !cfg.processHas(freertrOSPF6, "area "+area+" enable") {
			process = append(process, "area "+area+" enable")
		}
		var rows [][]string
		if len(process) > 0 {
			rows = append(rows, freertrInProcess(freertrOSPF6, process...))
		}
		joined, inArea := false, false
		for _, l := range block {
			joined = joined || l == freertrOSPF6+" enable"
			inArea = inArea || l == freertrOSPF6+" area "+area
		}
		switch {
		case !joined:
			rows = append(rows, freertrOSPF6Join(a.Iface, area))
		case !inArea:
			// It moves with what it was told since it joined.
			rows = append(rows, freertrIn(a.Iface, freertrOSPF6+" area "+area)...)
		}
		return rows, nil
	case "ospf6_originate_default", "ospf6_remove_originate_default":
		set := a.Type == "ospf6_originate_default"
		areas := cfg.areas(freertrOSPF6)
		if set && len(areas) == 0 {
			return nil, fmt.Errorf("%s: the router has no OSPFv3 area yet, and freeRtr originates the default route area by area", a.Type)
		}
		var lines []string
		for _, n := range areas {
			switch has := cfg.processHas(freertrOSPF6, "area "+n+" default-originate"); {
			case set && !has:
				lines = append(lines, "area "+n+" default-originate")
			case !set && has:
				lines = append(lines, "no area "+n+" default-originate")
			}
		}
		if len(lines) == 0 {
			return nil, nil
		}
		return [][]string{freertrInProcess(freertrOSPF6, lines...)}, nil
	case "ospf6_set_network_type", "ospf6_remove_network_type":
		line := freertrOSPF6 + " " + freertrOSPFNetwork
		if a.Type == "ospf6_set_network_type" {
			line = freertrOSPF6 + " " + freertrOSPFNetworkType(a.NetworkType)
		}
		// A change of type puts the timers back to its own, so they follow it.
		lines := []string{line}
		block, _ := cfg.iface(a.Iface)
		for _, l := range block {
			if strings.HasPrefix(l, freertrOSPF6+" hello-time ") || strings.HasPrefix(l, freertrOSPF6+" dead-time ") {
				lines = append(lines, l)
			}
		}
		return freertrIn(a.Iface, lines...), nil
	case "ospf6_set_area_type":
		area := freertrArea(a.OSPFArea)
		var lines []string
		if !cfg.processHas(freertrOSPF6, "area "+area+" enable") {
			lines = append(lines, "area "+area+" enable")
		}
		return [][]string{freertrInProcess(freertrOSPF6, append(lines, "area "+area+" "+freertrAreaKind(a.AreaType))...)}, nil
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

// OSPF6Neighbors lists the neighbours by router id. freeRtr tells their
// state and not their role, priority or dead time.
func (FreeRtrRouterDriver) OSPF6Neighbors(namespace, pod string) (capabilities.Rows, error) {
	table, err := freertrProcessRead(namespace, pod, "show ipv6 ospf 1 neighbor")
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range table {
		rows = append(rows, map[string]string{"neighbor": r["routerid"], "interface": freertrPodIface(r["interface"]), "state": freertrTitle(r["state"]), "role": "", "priority": "", "dead_time": ""})
	}
	return rows, nil
}

// freertrOSPFIfaces reads the interfaces of a process from the config, with
// freeRtr's own values for what it does not write: a cost of 10, a priority
// of 0, hello every 10 s and dead after 40.
func freertrOSPFIfaces(cfg freertrConfig, process string) []map[string]string {
	var out []map[string]string
	for _, name := range cfg.ifaceNames() {
		row := map[string]string{"interface": freertrPodIface(name), "area": "", "state": "", "cost": "10", "priority": "0", "hello": "10", "dead": "40", "passive": "false", "network_type": "point-to-point"}
		joined := false
		for _, line := range cfg.blocks["interface "+name] {
			rest, ok := strings.CutPrefix(line, process+" ")
			if !ok {
				continue
			}
			f := strings.Fields(rest)
			switch {
			case rest == "enable":
				joined = true
			case rest == "passive":
				row["passive"] = "true"
			case len(f) == 2 && (f[0] == "area" || f[0] == "cost" || f[0] == "priority"):
				row[f[0]] = f[1]
			case len(f) == 2 && (f[0] == "hello-time" || f[0] == "dead-time"):
				if ms, err := strconv.Atoi(f[1]); err == nil {
					row[strings.TrimSuffix(f[0], "-time")] = strconv.Itoa(ms / 1000)
				}
			case len(f) == 2 && f[0] == "network":
				row["network_type"] = strings.Replace(f[1], "point2point", "point-to-point", 1)
			}
		}
		if joined {
			out = append(out, row)
		}
	}
	return out
}

func (FreeRtrRouterDriver) OSPF6Interfaces(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range freertrOSPFIfaces(cfg, freertrOSPF6) {
		delete(r, "network_type")
		rows = append(rows, r)
	}
	return rows, nil
}
