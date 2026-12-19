package freertr

import (
	"fmt"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.BFDCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.BFDInspector = (*FreeRtrRouterDriver)(nil)

// freeRtr keeps BFD on the interface: timers, one set a family, that every
// protocol's session there runs on, and no session without them. It has no
// timers of its own to start from, so the catalogue's stand where none is
// given: 300 ms each way and three packets lost.
const freertrBFDOwn = "300 300 3"

func freertrBFDValues(t capabilities.BFDTimers) string {
	or := func(v, own int) string {
		if v == 0 {
			v = own
		}
		return strconv.Itoa(v)
	}
	return or(t.Transmit, 300) + " " + or(t.Receive, 300) + " " + or(t.Multiplier, 3)
}

func freertrBFDLine(v6 bool) string { return freertrFamily(v6) + " bfd" }

func (FreeRtrRouterDriver) BFDSetInterface(iface string, t capabilities.BFDTimers) [][]string {
	return freertrIn(iface, freertrBFDLine(false)+" "+freertrBFDValues(t))
}

func (FreeRtrRouterDriver) BFDRemoveInterface(iface string) [][]string {
	return freertrIn(iface, "no "+freertrBFDLine(false))
}

// Declined, see freertrDeclined: the actions never reach these.
func (FreeRtrRouterDriver) BFDSetProfile(p capabilities.BFDProfile) [][]string { return nil }
func (FreeRtrRouterDriver) BFDRemoveProfile(name string) [][]string            { return nil }

// freertrBFDAsk is a protocol's session on an interface for a router that
// holds nothing of it: the timers and the protocol's own line.
func freertrBFDAsk(iface, process string, v6 bool) [][]string {
	return freertrIn(iface, freertrBFDLine(v6)+" "+freertrBFDOwn, process+" bfd")
}

// ─── What depends on the router's config ─────────────────────────────────────

// freertrBFDProtocol is the process an action's session belongs to, its
// name, the show that lists its neighbours and the families its sessions
// run on. IS-IS asks for one in each family the interface has.
func freertrBFDProtocol(a types.ActionEntry) (process, name, show string, families []bool, ok bool) {
	switch a.Type {
	case "ospf_set_bfd", "ospf_remove_bfd":
		return freertrOSPF2.process, freertrOSPF2.name, freertrOSPF2.show, []bool{false}, true
	case "ospf6_set_bfd", "ospf6_remove_bfd":
		return freertrOSPF3.process, freertrOSPF3.name, freertrOSPF3.show, []bool{true}, true
	case "isis_set_bfd", "isis_remove_bfd":
		return freertrISIS, "IS-IS", "show ipv4 isis 1", []bool{false, true}, true
	}
	return "", "", "", nil, false
}

func freertrBFDReads(a types.ActionEntry) bool {
	_, _, _, _, protocol := freertrBFDProtocol(a)
	return protocol || a.Type == "bfd_set_interface" || a.Type == "bfd_remove_interface"
}

// freertrBFDHeld is the timers an interface holds for a family, "" for none.
func freertrBFDHeld(block []string, v6 bool) string {
	for _, l := range block {
		if values, ok := strings.CutPrefix(l, freertrBFDLine(v6)+" "); ok {
			return values
		}
	}
	return ""
}

func freertrHasLine(block []string, line string) bool {
	for _, l := range block {
		if l == line {
			return true
		}
	}
	return false
}

// freertrBFDAsked says whether a protocol of the interface asks for a
// session in a family.
func freertrBFDAsked(block []string, v6 bool) bool {
	own := freertrOSPF2.process
	if v6 {
		own = freertrOSPF3.process
	}
	return freertrHasLine(block, own+" bfd") || freertrHasLine(block, freertrISIS+" bfd")
}

func freertrBFDFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	block, there := cfg.iface(a.Iface)
	process, name, _, families, protocol := freertrBFDProtocol(a)
	if strings.HasSuffix(a.Type, "remove_bfd") {
		if !freertrHasLine(block, process+" bfd") {
			return nil, nil
		}
		return freertrIn(a.Iface, "no "+process+" bfd"), nil
	}
	if a.Type == "bfd_remove_interface" {
		// The timers go where nobody asks for a session, and where a protocol
		// does they go back to the ones a session starts with.
		var lines []string
		for _, v6 := range []bool{false, true} {
			switch held := freertrBFDHeld(block, v6); {
			case held == "":
			case !freertrBFDAsked(block, v6):
				lines = append(lines, "no "+freertrBFDLine(v6))
			case held != freertrBFDOwn:
				lines = append(lines, freertrBFDLine(v6)+" "+freertrBFDOwn)
			}
		}
		return freertrIn(a.Iface, lines...), nil
	}
	if !there {
		return nil, fmt.Errorf("the router has no interface %s", a.Iface)
	}
	has := func(v6 bool) bool { return freertrAddrsOf(block, v6).own != "" }
	if !protocol {
		values := freertrBFDValues(capabilities.BFDTimers{Transmit: a.TransmitInterval, Receive: a.ReceiveInterval, Multiplier: a.DetectMultiplier})
		var lines []string
		for _, v6 := range []bool{false, true} {
			if has(v6) {
				lines = append(lines, freertrBFDLine(v6)+" "+values)
			}
		}
		if len(lines) == 0 {
			return nil, fmt.Errorf("%s: %s has no address, which a session runs on", a.Type, a.Iface)
		}
		return freertrIn(a.Iface, lines...), nil
	}
	if !freertrHasLine(block, process+" enable") {
		return nil, fmt.Errorf("%s: %s is not in %s", a.Type, a.Iface, name)
	}
	// A family with no timers yet takes the other one's, so an interface has
	// one set whatever the order its addresses and protocols came in.
	var lines []string
	for _, v6 := range families {
		if !has(v6) || freertrBFDHeld(block, v6) != "" {
			continue
		}
		values := freertrBFDHeld(block, !v6)
		if values == "" {
			values = freertrBFDOwn
		}
		lines = append(lines, freertrBFDLine(v6)+" "+values)
	}
	if !freertrHasLine(block, process+" bfd") {
		lines = append(lines, process+" bfd")
	}
	return freertrIn(a.Iface, lines...), nil
}

// freertrBFDClears restarts the neighbours a protocol has on an interface.
// freeRtr asks for a session, and lets one go, only as an adjacency comes
// up, so BFD turned on or off under a formed one waits for that.
func freertrBFDClears(a types.ActionEntry, neighbors []map[string]string) [][]string {
	var rows [][]string
	for _, n := range neighbors {
		if freertrPodIface(n["interface"]) != a.Iface {
			continue
		}
		switch {
		case strings.HasPrefix(a.Type, "ospf_"):
			rows = append(rows, []string{"do clear ipv4 ospf 1 " + n["area"] + " " + n["address"]})
		case strings.HasPrefix(a.Type, "ospf6_"):
			rows = append(rows, []string{"do clear ipv6 ospf 1 " + n["area"] + " " + n["address"]})
		case strings.HasPrefix(a.Type, "isis_"):
			rows = append(rows, []string{"do clear ipv4 isis 1 " + n["ip address"] + " " + n["level"]})
		}
	}
	return rows
}

// freertrBFDRestart adds, behind the lines that change a protocol's ask,
// the restart of the neighbours it has on the interface.
func freertrBFDRestart(namespace, pod string, a types.ActionEntry, rows [][]string) ([][]string, error) {
	_, _, show, _, protocol := freertrBFDProtocol(a)
	if !protocol || len(rows) == 0 {
		return rows, nil
	}
	neighbors, err := freertrProcessRead(namespace, pod, show+" neighbor")
	if err != nil {
		return nil, err
	}
	return append(rows, freertrBFDClears(a, neighbors)...), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// BFDPeers lists the sessions of both families. The timers are the
// interface's: freeRtr tells a session's state and how long it has been up.
func (FreeRtrRouterDriver) BFDPeers(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	rows := capabilities.Rows{}
	for _, v6 := range []bool{false, true} {
		out, err := freertrRead(namespace, pod, "show "+freertrFamily(v6)+" bfd "+freertrVRF+" neighbor")
		if err != nil {
			return nil, err
		}
		rows = append(rows, freertrBFDRows(cfg, freertrTable(out), v6)...)
	}
	return rows, nil
}

func freertrBFDRows(cfg freertrConfig, sessions []map[string]string, v6 bool) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, s := range sessions {
		timers := strings.Fields(freertrBFDHeld(cfg.blocks["interface "+s["interface"]], v6))
		for len(timers) < 3 {
			timers = append(timers, "")
		}
		uptime := ""
		if s["state"] == "up" {
			uptime = freertrSeconds(s["uptime"])
		}
		rows = append(rows, map[string]string{
			"peer": s["address"], "interface": freertrPodIface(s["interface"]), "state": s["state"], "uptime": uptime,
			"transmit": timers[0], "receive": timers[1], "multiplier": timers[2],
		})
	}
	return rows
}

// freertrSeconds is the router's "00:01:03" as the seconds the other
// routers' reads give, "63s".
func freertrSeconds(clock string) string {
	total := 0
	for _, part := range strings.Split(clock, ":") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return clock
		}
		total = total*60 + n
	}
	return strconv.Itoa(total) + "s"
}
