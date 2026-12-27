package freertr

import (
	"fmt"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.VRRPCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.VRRPInspector = (*FreeRtrRouterDriver)(nil)
var _ capabilities.VRRPGroupKeeper = (*FreeRtrRouterDriver)(nil)

// KeepsVRRPGroups: the router answers for a group from the interface it is
// on, and the pod gets no interface for it.
func (FreeRtrRouterDriver) KeepsVRRPGroups() bool { return true }

// freeRtr runs a VRRP group on the interface itself, one per interface, with
// one address in it that the router of the highest priority always holds.
// The group speaks version 2 as FRR's and VyOS's do, where freeRtr's own is 3.
const freertrVRRP = "ipv4 vrrp "

// freertrVRRPSettings is a group's lines after the address that makes it.
// None has a "no" form, so each goes with its value, freeRtr's own when the
// action gives none. A backup waits three advertisements.
func freertrVRRPSettings(g capabilities.VRRPGroup) []string {
	interval, priority := max(g.Interval, 1)*1000, g.Priority
	if priority == 0 {
		priority = 100
	}
	return []string{
		freertrVRRP + "version 2",
		freertrVRRP + "timer " + strconv.Itoa(interval) + " " + strconv.Itoa(3*interval),
		freertrVRRP + "priority " + strconv.Itoa(priority),
	}
}

func freertrVRRPGroup(g capabilities.VRRPGroup) []string {
	var lines []string
	if len(g.Addresses) > 0 {
		lines = append(lines, freertrVRRP+"address "+g.Addresses[0])
	}
	lines = append(lines, freertrVRRP+"group "+strconv.Itoa(g.VRID))
	return append(lines, freertrVRRPSettings(g)...)
}

func (FreeRtrRouterDriver) VRRPAddGroup(g capabilities.VRRPGroup) [][]string {
	return freertrIn(g.Iface, freertrVRRPGroup(g)...)
}

// The address takes the whole group with it.
func (FreeRtrRouterDriver) VRRPRemoveGroup(iface string, vrid int) [][]string {
	return freertrIn(iface, "no "+freertrVRRP+"address")
}

// ─── What depends on the router's config ─────────────────────────────────────

// Both are built from the config, which tells the group an interface runs.
func freertrVRRPReads(a types.ActionEntry) bool {
	return a.Type == "vrrp_add_group" || a.Type == "vrrp_remove_group"
}

// freertrVRRPRefusal is why freeRtr cannot run the group an action asks for
// whatever it holds, nil when it can.
func freertrVRRPRefusal(a types.ActionEntry) error {
	if a.Type != "vrrp_add_group" {
		return nil
	}
	if len(a.Addresses) != 1 {
		return fmt.Errorf("%s: a VRRP group shares one address in freeRtr and %d were given", a.Type, len(a.Addresses))
	}
	if a.NoPreempt {
		return fmt.Errorf("%s: freeRtr always takes the address back from a router of a lower priority and has no no_preempt", a.Type)
	}
	return nil
}

// freertrVRRPHeld is the group an interface runs, with the address it
// shares, "" when it runs none. A group starts as number 0.
func freertrVRRPHeld(block []string) (vrid int, address string) {
	for _, l := range block {
		if rest, ok := strings.CutPrefix(l, freertrVRRP+"address "); ok {
			address = rest
		}
		if rest, ok := strings.CutPrefix(l, freertrVRRP+"group "); ok {
			vrid, _ = strconv.Atoi(rest)
		}
	}
	return vrid, address
}

func freertrVRRPFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	block, there := cfg.iface(a.Iface)
	held, address := freertrVRRPHeld(block)
	if a.Type == "vrrp_remove_group" {
		if address == "" || held != a.VRID {
			return nil, nil
		}
		return freertrIn(a.Iface, "no "+freertrVRRP+"address"), nil
	}
	if !there {
		return nil, fmt.Errorf("the router has no interface %s", a.Iface)
	}
	if freertrAddrsOf(block, false).own == "" {
		return nil, fmt.Errorf("%s: %s has no IPv4 address, which the group advertises from", a.Type, a.Iface)
	}
	g := capabilities.VRRPGroup{Iface: a.Iface, VRID: a.VRID, Addresses: a.Addresses, Interval: a.Interval}
	if a.Priority != nil {
		g.Priority = *a.Priority
	}
	switch {
	case address == "":
		return freertrIn(a.Iface, freertrVRRPGroup(g)...), nil
	case held != a.VRID:
		return nil, fmt.Errorf("%s: freeRtr runs one VRRP group on an interface and %s has group %d, remove it first", a.Type, a.Iface, held)
	}
	// The address sent again makes the router give it up and listen for a
	// while, so it goes only when it is another one.
	lines := freertrVRRPSettings(g)
	if !sameAddr(address, a.Addresses[0]) {
		lines = append([]string{freertrVRRP + "address " + a.Addresses[0]}, lines...)
	}
	return freertrIn(a.Iface, lines...), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// VRRPGroups reads the groups from the config and asks each interface
// whether the router holds the group's address just then.
func (FreeRtrRouterDriver) VRRPGroups(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, name := range cfg.ifaceNames() {
		block := cfg.blocks["interface "+name]
		if _, address := freertrVRRPHeld(block); address == "" {
			continue
		}
		shown, err := freertrRead(namespace, pod, "show ipv4 interface "+name)
		if err != nil {
			return nil, err
		}
		rows = append(rows, freertrVRRPRow(name, block, shown))
	}
	capabilities.SortVRRPGroups(rows)
	return rows, nil
}

// freertrVRRPState is a group's state as the interface shows it. The router
// lists the shared address among the interface's own while it holds it, and
// keeps it there with the interface shut down.
func freertrVRRPState(shown, address string) string {
	holds, down := false, false
	for _, r := range freertrTable(shown) {
		switch r["category"] {
		case "additional":
			holds = holds || sameAddr(r["value"], address)
		case "ready":
			down = r["value"] == "false"
		}
	}
	switch {
	case down:
		return "Down"
	case holds:
		return "Master"
	}
	return "Backup"
}

func freertrVRRPRow(name string, block []string, shown string) map[string]string {
	vrid, address := freertrVRRPHeld(block)
	priority, interval := "100", "1"
	for _, l := range block {
		f := strings.Fields(strings.TrimPrefix(l, freertrVRRP))
		if !strings.HasPrefix(l, freertrVRRP) || len(f) < 2 {
			continue
		}
		switch f[0] {
		case "priority":
			priority = f[1]
		case "timer":
			if ms, err := strconv.Atoi(f[1]); err == nil {
				interval = strconv.FormatFloat(float64(ms)/1000, 'f', -1, 64)
			}
		}
	}
	return capabilities.VRRPGroupRow(freertrPodIface(name), strconv.Itoa(vrid), freertrVRRPState(shown, address), priority, []string{address}, interval, true)
}
