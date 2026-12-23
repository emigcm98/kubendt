package freertr

import (
	"fmt"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.ISISCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.ISISInspector = (*FreeRtrRouterDriver)(nil)

// freeRtr has an IS-IS process per address family, which may carry the
// other one beside its own. The driver runs the IPv4 one with IPv6 on it,
// the catalogue's one process for both families: so an interface joins on
// its IPv4 address and takes IPv6 along when it has an address of it.
const freertrISIS = "router isis4 1"

// An interface joins as a broadcast network, what FRR and VyOS start with
// and freeRtr does not, and a loopback as freeRtr has it.
const freertrISISNetwork = "network broadcast"

// Hello every 10 s and a neighbour down after 30, freeRtr's own, which have
// no "no" form and go back by value.
var freertrISISTimers = []string{"hello-time 10000", "dead-time 30000"}

var freertrISISSources = map[bool]map[string]string{
	false: {"connected": "connected", "static": "static", "ospf": "ospf4 1", "rip": "rip4 1", "bgp": "bgp4 1"},
	true:  {"connected": "connected", "static": "static", "ospf": "ospf6 1", "rip": "rip6 1", "bgp": "bgp6 1"},
}

// freertrISISLevel is a level as freeRtr names it, "" for none given.
func freertrISISLevel(level string) string {
	switch level {
	case "level-1":
		return "level1"
	case "level-2":
		return "level2"
	case "level-1-2":
		return "both"
	}
	return ""
}

// freertrISISOn is the process's lines inside an interface's block.
func freertrISISOn(iface string, lines ...string) [][]string {
	prefixed := make([]string, len(lines))
	for i, l := range lines {
		if rest, no := strings.CutPrefix(l, "no "); no {
			prefixed[i] = "no " + freertrISIS + " " + rest
		} else {
			prefixed[i] = freertrISIS + " " + l
		}
	}
	return freertrIn(iface, prefixed...)
}

// With no level the process is freeRtr's own start, level 2, where FRR and
// VyOS start as level-1-2. The LSP size is the one every router here uses.
func (FreeRtrRouterDriver) ISISSetRouter(net, level string) [][]string {
	isType := freertrISISLevel(level)
	if isType == "" {
		isType = "level2"
	}
	return [][]string{freertrInProcess(freertrISIS, "net-id "+net, "is-type "+isType, "afi-other enable",
		"both lsp-mtu "+strconv.Itoa(capabilities.ISISLSPMTU))}
}

// The process takes its interfaces' lines with it.
func (FreeRtrRouterDriver) ISISRemoveRouter() [][]string {
	return [][]string{freertrRow("no " + freertrISIS)}
}

// freertrISISJoin is an interface's lines for the families asked. IPv4 is
// what the interface joins on, so IPv6 alone is both families with the IPv4
// prefix held back. IPv6 is taken only while the interface has an address of
// it, so IPv4 alone also holds the IPv6 prefix back: that line stays in the
// router's config and says, when an IPv6 address comes later, that it was
// not wanted, see freertrISISBack. The level is capped by the process's when
// it is set.
func freertrISISJoin(level string, v4, v6 bool) []string {
	lines := []string{"enable"}
	if v6 {
		lines = append(lines, "other-enable", "no other-suppress-prefix")
	} else {
		lines = append(lines, "no other-enable", "other-suppress-prefix")
	}
	if v4 {
		lines = append(lines, "no suppress-prefix")
	} else {
		lines = append(lines, "suppress-prefix")
	}
	circuit := freertrISISLevel(level)
	if circuit == "" {
		circuit = "both"
	}
	return append(lines, "circuit "+circuit)
}

func (FreeRtrRouterDriver) ISISAddInterface(iface, level string, v4, v6 bool) [][]string {
	lines := freertrISISJoin(level, v4, v6)
	if !freertrIsLoopback(iface) {
		lines = append(lines, freertrISISNetwork)
	}
	return freertrISISOn(iface, lines...)
}

// Leaving takes every line of the process on the interface with it.
func (FreeRtrRouterDriver) ISISRemoveInterface(iface string) [][]string {
	return freertrISISOn(iface, "no enable")
}

func (FreeRtrRouterDriver) ISISPassiveInterface(iface string) [][]string {
	return freertrISISOn(iface, "passive")
}
func (FreeRtrRouterDriver) ISISRemovePassiveInterface(iface string) [][]string {
	return freertrISISOn(iface, "no passive")
}

func (FreeRtrRouterDriver) ISISSetMetric(iface string, metric int) [][]string {
	return freertrISISOn(iface, "metric "+strconv.Itoa(metric))
}
func (FreeRtrRouterDriver) ISISRemoveMetric(iface string) [][]string {
	return freertrISISOn(iface, "no metric")
}

func (FreeRtrRouterDriver) ISISSetNetworkType(iface, networkType string) [][]string {
	if networkType == "point-to-point" {
		return freertrISISOn(iface, "network point2point")
	}
	return freertrISISOn(iface, freertrISISNetwork)
}

// The type has no "no" form: back to the one the interface joined with.
func (FreeRtrRouterDriver) ISISRemoveNetworkType(iface string) [][]string {
	if freertrIsLoopback(iface) {
		return freertrISISOn(iface, "network point2point")
	}
	return freertrISISOn(iface, freertrISISNetwork)
}

// freertrISISOther is what a line of the process starts with when it is
// about the family it carries beside its own.
func freertrISISOther(v6 bool) string {
	if v6 {
		return "afi-other "
	}
	return ""
}

// The routes go into every level the process runs, see freertrISISFromConfig.
func (FreeRtrRouterDriver) ISISRedistribute(r capabilities.Redistribution, level string, v6 bool) [][]string {
	return freertrRedistribution(freertrISIS, freertrISISOther(v6), freertrISISSources[v6][r.Source], r.Metric)
}

func (FreeRtrRouterDriver) ISISRemoveRedistribute(source, level string, v6 bool) [][]string {
	return [][]string{freertrInProcess(freertrISIS, "no "+freertrISISOther(v6)+"redistribute "+freertrISISSources[v6][source])}
}

func freertrISISDefault(level string, v6 bool) string {
	if v6 {
		return freertrISISLevel(level) + " other-default-originate"
	}
	return freertrISISLevel(level) + " default-originate"
}

// freeRtr advertises the default whether it has one or not, as the others
// are told to.
func (FreeRtrRouterDriver) ISISOriginateDefault(level string, v6 bool) [][]string {
	return [][]string{freertrInProcess(freertrISIS, freertrISISDefault(level, v6))}
}
func (FreeRtrRouterDriver) ISISRemoveOriginateDefault(level string, v6 bool) [][]string {
	return [][]string{freertrInProcess(freertrISIS, "no "+freertrISISDefault(level, v6))}
}

func (FreeRtrRouterDriver) ISISSetOverloadBit() [][]string {
	return [][]string{freertrInProcess(freertrISIS, "both set-overload")}
}
func (FreeRtrRouterDriver) ISISRemoveOverloadBit() [][]string {
	return [][]string{freertrInProcess(freertrISIS, "no both set-overload")}
}

// The multiplier is the time freeRtr waits for a neighbour, in its
// milliseconds.
func (FreeRtrRouterDriver) ISISSetTimers(iface string, hello, multiplier int) [][]string {
	return freertrISISOn(iface, "hello-time "+strconv.Itoa(hello*1000), "dead-time "+strconv.Itoa(hello*multiplier*1000))
}
func (FreeRtrRouterDriver) ISISRemoveTimers(iface string) [][]string {
	return freertrISISOn(iface, freertrISISTimers...)
}

// A plain key is freeRtr's "clear".
func freertrISISKeyType(authType string) string {
	if authType == "md5" {
		return "authen-type md5"
	}
	return "authen-type clear"
}

func (FreeRtrRouterDriver) ISISSetAuthentication(iface, authType, key string) [][]string {
	return freertrISISOn(iface, freertrISISKeyType(authType), "password "+key)
}
func (FreeRtrRouterDriver) ISISRemoveAuthentication(iface string) [][]string {
	return freertrISISOn(iface, "no password", "no authen-type")
}

// A level's LSPs carry its key: the area's on level 1, the domain's on 2.
func (FreeRtrRouterDriver) ISISSetAreaAuthentication(level, authType, key string) [][]string {
	l := freertrISISLevel(level)
	return [][]string{freertrInProcess(freertrISIS, l+" lsp-password "+key, l+" "+freertrISISKeyType(authType))}
}
func (FreeRtrRouterDriver) ISISRemoveAreaAuthentication(level string) [][]string {
	l := freertrISISLevel(level)
	return [][]string{freertrInProcess(freertrISIS, "no "+l+" lsp-password", "no "+l+" authen-type")}
}

func (FreeRtrRouterDriver) ISISSetBFD(iface string) [][]string {
	return freertrBFDAsk(iface, freertrISIS, false)
}
func (FreeRtrRouterDriver) ISISRemoveBFD(iface string) [][]string {
	return freertrISISOn(iface, "no bfd")
}

// ─── What depends on the router's config ─────────────────────────────────────

// freertrISISReads says which IS-IS actions are built from the router's
// config, or refused for what they ask, when their turn comes.
func freertrISISReads(a types.ActionEntry) bool {
	switch a.Type {
	case "isis_add_interface", "isis_remove_interface", "isis_redistribute", "isis_set_bfd", "isis_remove_bfd", "isis_remove_router":
		return true
	}
	return freertrISISRefusal(a) != nil
}

// freertrISISRefusal is why freeRtr cannot do what an IS-IS action asks
// whatever it holds, nil when it can.
func freertrISISRefusal(a types.ActionEntry) error {
	switch a.Type {
	case "isis_redistribute", "isis_remove_redistribute":
		if a.Redistribute == "kernel" {
			return fmt.Errorf("%s: freeRtr forwards outside the kernel and has no kernel routes to redistribute", a.Type)
		}
	}
	return nil
}

// isisLevel is the level the process runs, "" when the router has none.
func (c freertrConfig) isisLevel() string {
	for _, l := range c.blocks[freertrISIS] {
		if level, ok := strings.CutPrefix(l, "is-type "); ok {
			return level
		}
	}
	return ""
}

// freertrISISFromConfig builds the IS-IS actions that depend on what the
// router holds.
func freertrISISFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	if a.Type == "isis_remove_interface" {
		return freertrLeave(cfg, freertrISIS, a.Iface), nil
	}
	if a.Type == "isis_set_bfd" || a.Type == "isis_remove_bfd" {
		return freertrBFDFromConfig(cfg, a)
	}
	if a.Type == "isis_remove_router" {
		// Segment routing goes with the process, which leaves MPLS on the
		// links it had it on.
		rows := [][]string{freertrRow("no " + freertrISIS)}
		if _, _, on := cfg.srBlock(); on {
			rows = append(rows, cfg.mplsOff()...)
		}
		return rows, nil
	}
	runs := cfg.isisLevel()
	if runs == "" {
		return nil, fmt.Errorf("%s: IS-IS is not running on the router, isis_set_router starts it", a.Type)
	}
	switch a.Type {
	case "isis_add_interface":
		block, there := cfg.iface(a.Iface)
		if !there {
			return nil, fmt.Errorf("the router has no interface %s", a.Iface)
		}
		if freertrAddrsOf(block, false).own == "" {
			return nil, fmt.Errorf("%s: %s has no IPv4 address, which IS-IS runs on in freeRtr, for IPv6 too", a.Type, a.Iface)
		}
		has6 := freertrAddrsOf(block, true).own != ""
		if a.Family == "6" && !has6 {
			return nil, fmt.Errorf("%s: %s has no IPv6 address", a.Type, a.Iface)
		}
		lines := freertrISISJoin(a.Level, a.Family != "6", a.Family != "4")
		joined := false
		for _, l := range block {
			joined = joined || l == freertrISIS+" enable"
		}
		switch {
		case joined:
			// Enabled again the router makes the interface anew in the
			// process, without the type, metric, timers or key it was given.
			lines = lines[1:]
		case !freertrIsLoopback(a.Iface):
			lines = append(lines, freertrISISNetwork)
		}
		return freertrISISOn(a.Iface, lines...), nil
	case "isis_redistribute":
		wanted := "level2"
		if a.Level == "level-1" {
			wanted = "level1"
		}
		if runs != wanted {
			return nil, fmt.Errorf("%s: freeRtr redistributes into every level its IS-IS runs, %s here, and cannot into %s alone: set the router's level with isis_set_router", a.Type, runs, wanted)
		}
		v6 := a.Family == "6"
		return freertrRedistribution(freertrISIS, freertrISISOther(v6), freertrISISSources[v6][a.Redistribute], a.Metric), nil
	}
	return nil, nil
}

// freertrISISBack is the interface's IS-IS lines to send again after lines
// that make or remove a family's own address: the process holds both
// families of an interface and leaves it when either changes. Not when the
// IPv4 address goes, which it runs on. An interface that gets an IPv6
// address takes IPv6 into the process with it, unless it joined for IPv4
// alone.
func freertrISISBack(block, lines []string) []string {
	touched, gets6 := false, false
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "no ipv4 address "):
			return nil
		case strings.HasPrefix(l, "ipv6 address "):
			touched, gets6 = true, true
		case strings.HasPrefix(l, "ipv4 address "), strings.HasPrefix(l, "no ipv6 address "):
			touched = true
		}
	}
	if !touched {
		return nil
	}
	var back []string
	has := func(line string) bool {
		for _, l := range block {
			if l == freertrISIS+" "+line {
				return true
			}
		}
		return false
	}
	for _, l := range block {
		if !strings.HasPrefix(l, freertrISIS+" ") {
			continue
		}
		back = append(back, l)
		if l == freertrISIS+" enable" && gets6 && !has("other-enable") && !has("other-suppress-prefix") {
			back = append(back, freertrISIS+" other-enable")
		}
	}
	return back
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// ISISNeighbors lists the neighbours by system id, a row per level.
// freeRtr tells how long one has been up and not how long it is held for.
func (FreeRtrRouterDriver) ISISNeighbors(namespace, pod string) (capabilities.Rows, error) {
	table, err := freertrProcessRead(namespace, pod, "show ipv4 isis 1 neighbor")
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range table {
		rows = append(rows, map[string]string{"neighbor": r["routerid"], "interface": freertrPodIface(r["interface"]),
			"level": r["level"], "state": freertrTitle(r["state"]), "hold_time": ""})
	}
	return rows, nil
}
