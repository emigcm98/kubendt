package freertr

import (
	"fmt"
	"strconv"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.RIPCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.RIPInspector = (*FreeRtrRouterDriver)(nil)

// freeRtr has a RIP process a family and runs each interface by interface:
// no network statement, and its timers and its default route are settings
// of an interface, not of the process.
func freertrRIP(v6 bool) string {
	if v6 {
		return "router rip6 1"
	}
	return "router rip4 1"
}

var freertrRIPSources = map[bool]map[string]string{
	false: {"connected": "connected", "static": "static", "ospf": "ospf4 1", "bgp": "bgp4 1"},
	true:  {"connected": "connected", "static": "static", "ospf": "ospf6 1", "bgp": "bgp6 1"},
}

// The process is made with the first interface. Sent again it changes nothing.
func (FreeRtrRouterDriver) RIPAddInterface(iface string, v6 bool) [][]string {
	return append([][]string{freertrInProcess(freertrRIP(v6))}, freertrIn(iface, freertrRIP(v6)+" enable")...)
}

func (FreeRtrRouterDriver) RIPRemoveInterface(iface string, v6 bool) [][]string {
	return freertrIn(iface, "no "+freertrRIP(v6)+" enable")
}

// A passive interface hears its neighbours and sends them nothing.
func (FreeRtrRouterDriver) RIPPassiveInterface(iface string, v6 bool) [][]string {
	return freertrIn(iface, "no "+freertrRIP(v6)+" allow-tx")
}

func (FreeRtrRouterDriver) RIPRemovePassiveInterface(iface string, v6 bool) [][]string {
	return freertrIn(iface, freertrRIP(v6)+" allow-tx")
}

func freertrRIPRedistribute(source string, v6 bool) string {
	return "redistribute " + freertrRIPSources[v6][source]
}

func (FreeRtrRouterDriver) RIPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	line := freertrRIPRedistribute(r.Source, v6)
	if r.Metric != nil {
		line += " metric " + strconv.Itoa(*r.Metric)
	}
	return [][]string{freertrInProcess(freertrRIP(v6), line)}
}

func (FreeRtrRouterDriver) RIPRemoveRedistribute(source string, v6 bool) [][]string {
	return [][]string{freertrInProcess(freertrRIP(v6), "no "+freertrRIPRedistribute(source, v6))}
}

// Declined, see freertrDeclined: the actions never reach these.
func (FreeRtrRouterDriver) RIPAddNetwork(network string, v6 bool) [][]string    { return nil }
func (FreeRtrRouterDriver) RIPRemoveNetwork(network string, v6 bool) [][]string { return nil }
func (FreeRtrRouterDriver) RIPSetTimers(update, timeout, garbage int, v6 bool) [][]string {
	return nil
}
func (FreeRtrRouterDriver) RIPRemoveTimers(v6 bool) [][]string           { return nil }
func (FreeRtrRouterDriver) RIPOriginateDefault(v6 bool) [][]string       { return nil }
func (FreeRtrRouterDriver) RIPRemoveOriginateDefault(v6 bool) [][]string { return nil }

// ─── What depends on the router's config ─────────────────────────────────────

func freertrRIPReads(a types.ActionEntry) bool {
	switch a.Type {
	case "rip_add_interface", "rip_remove_interface":
		return true
	}
	return freertrRIPRefusal(a) != nil
}

// freertrRIPRefusal is why freeRtr cannot do what a RIP action asks
// whatever it holds, nil when it can.
func freertrRIPRefusal(a types.ActionEntry) error {
	switch a.Type {
	case "rip_redistribute", "rip_remove_redistribute":
		if a.Redistribute == "kernel" {
			return fmt.Errorf("%s: freeRtr forwards outside the kernel and has no kernel routes to redistribute", a.Type)
		}
	}
	return nil
}

func freertrRIPFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	v6 := a.Family == "6"
	process := freertrRIP(v6)
	if a.Type == "rip_remove_interface" {
		return freertrLeave(cfg, process, a.Iface), nil
	}
	block, there := cfg.iface(a.Iface)
	if !there {
		return nil, fmt.Errorf("the router has no interface %s", a.Iface)
	}
	// The router takes the line on an interface with no address of the
	// family and does nothing with it.
	if freertrAddrsOf(block, v6).own == "" {
		return nil, fmt.Errorf("%s: %s has no %s address, which %s runs on", a.Type, a.Iface, map[bool]string{false: "IPv4", true: "IPv6"}[v6], map[bool]string{false: "RIP", true: "RIPng"}[v6])
	}
	if freertrHasLine(block, process+" enable") {
		return nil, nil
	}
	return append([][]string{freertrInProcess(process)}, freertrIn(a.Iface, process+" enable")...), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// RIPRoutes is the routes of the table that came by RIP, of both families.
func (d FreeRtrRouterDriver) RIPRoutes(namespace, pod string) (capabilities.Rows, error) {
	routes, err := d.Routes(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, r := range routes {
		if r["protocol"] == "rip" {
			rows = append(rows, map[string]string{"destination": r["destination"], "gateway": r["gateway"], "interface": r["interface"], "metric": r["metric"]})
		}
	}
	return rows, nil
}
