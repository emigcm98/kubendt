package freertr

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.LDPCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.LDPInspector = (*FreeRtrRouterDriver)(nil)

// LDP is an interface's on freeRtr, `mpls ldp4`, with nothing for the router
// as a whole: each speaks from its own address. An interface can name
// another to speak from, but the router then tells its neighbour that
// address and opens the session from the link's, which FRR and VyOS refuse:
// the router id is declined. Labels go to host routes alone, as on the other
// routers, by the vrf's label mode for IPv4, which comes with the first
// interface and goes with the last.
const (
	freertrLDP          = "mpls ldp4"
	freertrLabelMode    = "label4mode host-route"
	freertrNoLabelMode  = "no label4mode"
	freertrVRFBlock     = "vrf definition " + freertrVRF
	freertrLDPSummary   = "show ipv4 ldp " + freertrVRF + " summary"
	freertrLDPDatabase  = "show ipv4 ldp " + freertrVRF + " database"
	freertrLDPNeighbor  = "show ipv4 ldp " + freertrVRF + " neighbor "
	freertrImplicitNull = "3"
)

// Declined, see freertrDeclined: the action never reaches this.
func (FreeRtrRouterDriver) LDPSetRouter(routerID string) [][]string { return nil }

// Planned without the node, an interface is the first to join and LDP runs
// on the first link. The config tells what is there when the action's turn
// comes.
func (FreeRtrRouterDriver) LDPAddInterface(iface string) [][]string {
	return append([][]string{freertrRow(freertrVRFBlock, freertrLabelMode)}, freertrIn(iface, freertrMPLSEnable, freertrLDP)...)
}

func (FreeRtrRouterDriver) LDPRemoveInterface(iface string) [][]string {
	return freertrIn(iface, "no "+freertrLDP)
}

func (FreeRtrRouterDriver) LDPRemoveRouter() [][]string {
	return append(freertrIn(freertrFirstLink, "no "+freertrLDP), freertrRow(freertrVRFBlock, freertrNoLabelMode))
}

func freertrLDPReads(a types.ActionEntry) bool {
	switch a.Type {
	case "ldp_add_interface", "ldp_remove_interface", "ldp_remove_router":
		return true
	}
	return false
}

// freertrLDPOn is whether an interface runs LDP, a source named or not.
func freertrLDPOn(block []string) bool {
	for _, line := range block {
		if line == freertrLDP || strings.HasPrefix(line, freertrLDP+" ") {
			return true
		}
	}
	return false
}

// ldpIfaces is the interfaces that run LDP, by the router's names.
func (c freertrConfig) ldpIfaces() []string {
	var out []string
	for _, name := range c.ifaceNames() {
		if freertrLDPOn(c.blocks["interface "+name]) {
			out = append(out, name)
		}
	}
	return out
}

// labelsByHand is whether the node holds a label written by hand, on a route
// or as an entry: its links go on taking labelled packets then.
func (c freertrConfig) labelsByHand() bool {
	for _, line := range c.top {
		if strings.HasPrefix(line, freertrMPLSRoute+" ") || strings.Contains(line, " mplsval ") {
			return true
		}
	}
	return false
}

func freertrLDPFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	running := cfg.ldpIfaces()
	// A link goes on taking labelled packets for a label by hand, and for
	// segment routing.
	_, _, segmentRouting := cfg.srBlock()
	leave := func(name string) []string {
		lines := []string{"interface " + name, "no " + freertrLDP}
		if !cfg.labelsByHand() && !segmentRouting {
			lines = append(lines, "no "+freertrMPLSEnable)
		}
		return freertrRow(lines...)
	}
	var modeOff [][]string
	if freertrHasLine(cfg.blocks[freertrVRFBlock], freertrLabelMode) {
		modeOff = [][]string{freertrRow(freertrVRFBlock, freertrNoLabelMode)}
	}
	switch a.Type {
	case "ldp_remove_router":
		var rows [][]string
		for _, name := range running {
			rows = append(rows, leave(name))
		}
		return append(rows, modeOff...), nil
	case "ldp_remove_interface":
		name := freertrIface(a.Iface)
		if !slices.Contains(running, name) {
			return nil, nil
		}
		rows := [][]string{leave(name)}
		if len(running) == 1 {
			rows = append(rows, modeOff...)
		}
		return rows, nil
	}
	block, there := cfg.iface(a.Iface)
	if !there {
		return nil, fmt.Errorf("the router has no interface %s", a.Iface)
	}
	// The router takes the line on an interface with no address and does
	// nothing with it.
	if freertrAddrsOf(block, false).own == "" {
		return nil, fmt.Errorf("%s: %s has no IPv4 address, which LDP speaks from", a.Type, a.Iface)
	}
	var rows [][]string
	if len(modeOff) == 0 {
		rows = append(rows, freertrRow(freertrVRFBlock, freertrLabelMode))
	}
	var lines []string
	if !freertrHasLine(block, freertrMPLSEnable) {
		lines = append(lines, freertrMPLSEnable)
	}
	// Sent alone the line also drops a source named by hand.
	if !freertrHasLine(block, freertrLDP) {
		lines = append(lines, freertrLDP)
	}
	return append(rows, freertrIn(a.Iface, lines...)...), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// freertrLDPPeer is a neighbour as the router lists it, by the address of
// its end of the link, with what its status adds.
type freertrLDPPeer struct {
	peer, id, transport, iface, uptime string
	learned, advertised                int
}

// name is what the neighbour is known by: its id, or its address on the link
// while the session has not told it.
func (p freertrLDPPeer) name() string {
	if p.id != "" {
		return p.id
	}
	return p.peer
}

// up tells a session from one still opening, which the router lists too
// and gives no state for: one that is up has sent or taken a label.
func (p freertrLDPPeer) up() bool { return p.learned > 0 || p.advertised > 0 }

// freertrLDPSummaryRows reads `show ipv4 ldp summary`: the prefixes learned
// and advertised, then two pairs of other kinds, the neighbour and how long
// the session has been there.
func freertrLDPSummaryRows(text string) []freertrLDPPeer {
	var peers []freertrLDPPeer
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		cells := strings.Split(strings.TrimSpace(line), ";")
		if len(cells) < 8 {
			continue
		}
		if _, err := netip.ParseAddr(cells[6]); err != nil {
			continue
		}
		learned, _ := strconv.Atoi(cells[0])
		advertised, _ := strconv.Atoi(cells[1])
		peers = append(peers, freertrLDPPeer{peer: cells[6], uptime: cells[7], learned: learned, advertised: advertised})
	}
	return peers
}

// freertrLDPPeers is the neighbours on the links that run LDP. The router
// also lists one that knocks on a link where it runs none.
func freertrLDPPeers(cfg freertrConfig, read func(command string) (string, error)) ([]freertrLDPPeer, error) {
	out, err := read(freertrLDPSummary)
	if err != nil {
		return nil, err
	}
	running := cfg.ldpIfaces()
	var peers []freertrLDPPeer
	for _, p := range freertrLDPSummaryRows(out) {
		iface, ok := cfg.ifaceToward(p.peer)
		if !ok || !slices.Contains(running, iface) {
			continue
		}
		p.iface = iface
		// A session that comes and goes may be gone by now: it stays by its address.
		if status, err := read(freertrLDPNeighbor + p.peer + " status"); err == nil {
			for _, row := range freertrTable(status) {
				switch row["category"] {
				case "lsrid":
					p.id = row["value"]
				case "transport":
					p.transport = row["value"]
				}
			}
		}
		peers = append(peers, p)
	}
	sort.SliceStable(peers, func(i, j int) bool { return freertrAddrLess(peers[i].name(), peers[j].name()) })
	return peers, nil
}

func freertrAddrLess(a, b string) bool {
	x, errA := netip.ParseAddr(a)
	y, errB := netip.ParseAddr(b)
	if errA != nil || errB != nil {
		return a < b
	}
	return x.Less(y)
}

func freertrLDPNeighborRows(peers []freertrLDPPeer) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, p := range peers {
		state, uptime := "operational", p.uptime
		if !p.up() {
			state, uptime = "opening", ""
		}
		rows = append(rows, map[string]string{"neighbor": p.name(), "address": p.transport, "interface": freertrPodIface(p.iface), "state": state, "uptime": uptime})
	}
	return rows
}

func freertrReader(namespace, pod string) func(string) (string, error) {
	return func(command string) (string, error) { return freertrRead(namespace, pod, command) }
}

func (FreeRtrRouterDriver) LDPNeighbors(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	peers, err := freertrLDPPeers(cfg, freertrReader(namespace, pod))
	if err != nil {
		return nil, err
	}
	return freertrLDPNeighborRows(peers), nil
}

// LDPBindings is the label the router gave each prefix, from its database,
// beside the one each neighbour gave it. The database's next hop says which
// neighbour is in use.
func (FreeRtrRouterDriver) LDPBindings(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	return freertrLDPBindingRows(cfg, freertrReader(namespace, pod))
}

func freertrLDPLabel(label string) string {
	switch label {
	case freertrImplicitNull:
		return "none"
	case "null":
		return ""
	}
	return label
}

func freertrLDPBindingRows(cfg freertrConfig, read func(command string) (string, error)) (capabilities.Rows, error) {
	peers, err := freertrLDPPeers(cfg, read)
	if err != nil {
		return nil, err
	}
	out, err := read(freertrLDPDatabase)
	if err != nil {
		return nil, err
	}
	database := freertrTable(out)
	own := map[string]map[string]string{}
	for _, row := range database {
		own[row["prefix"]] = row
	}
	rows := capabilities.Rows{}
	told := map[string]bool{}
	for _, p := range peers {
		learned, err := read(freertrLDPNeighbor + p.peer + " learned")
		if err != nil {
			continue
		}
		for _, l := range freertrTable(learned) {
			prefix := l["prefix"]
			if _, err := netip.ParsePrefix(prefix); err != nil {
				continue
			}
			told[prefix] = true
			used := ""
			if own[prefix]["hop"] == p.peer {
				used = "yes"
			}
			rows = append(rows, map[string]string{"prefix": prefix, "neighbor": p.name(), "local_label": freertrLDPLabel(own[prefix]["local"]),
				"remote_label": freertrLDPLabel(l["remote"]), "in_use": used})
		}
	}
	// A label of the router's own that no neighbour has one for.
	for _, row := range database {
		if _, err := netip.ParsePrefix(row["prefix"]); err == nil && !told[row["prefix"]] && row["local"] != "" {
			rows = append(rows, map[string]string{"prefix": row["prefix"], "neighbor": "", "local_label": freertrLDPLabel(row["local"]), "remote_label": "", "in_use": ""})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, _ := netip.ParsePrefix(rows[i]["prefix"])
		b, _ := netip.ParsePrefix(rows[j]["prefix"])
		if a != b {
			return a.Addr().Less(b.Addr()) || a.Addr() == b.Addr() && a.Bits() < b.Bits()
		}
		return freertrAddrLess(rows[i]["neighbor"], rows[j]["neighbor"])
	})
	return rows, nil
}
