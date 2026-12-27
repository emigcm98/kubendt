package freertr

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.SegmentRoutingCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.SegmentRoutingInspector = (*FreeRtrRouterDriver)(nil)

// Segment routing is the process's block, `segrout <size> base <first>`, a
// word on its levels that has them carry it, and on an interface the index
// of its address with the flag that says it is the node's. The router takes
// an index with no block and loses it, and one past the block and announces
// it, so both are refused here. Every link takes labelled packets from the
// switch on, as with a label by hand.
const (
	freertrSR       = "segrout"
	freertrSRLevels = "both segrout"
	freertrSRIndex  = freertrISIS + " segrout index"
	freertrSRNode   = freertrISIS + " segrout node"
	freertrSRTable  = "show ipv4 segrout " + freertrVRF
	freertrSRLabels = "show mpls forwarding"
	freertrSRNodes  = "show ipv4 isis 1 topology "
)

func freertrSRBlock(first, last int) string {
	return fmt.Sprintf("%s %d base %d", freertrSR, last-first+1, first)
}

// Planned without the node, the first link is the one that lacks MPLS and
// the first loopback the one that holds the address. The config tells what
// is there when the action's turn comes.
func (FreeRtrRouterDriver) ISISSetSegmentRouting(first, last int) [][]string {
	return append(freertrIn(freertrFirstLink, freertrMPLSEnable), freertrInProcess(freertrISIS, freertrSRBlock(first, last), freertrSRLevels))
}

func (FreeRtrRouterDriver) ISISRemoveSegmentRouting() [][]string {
	return append([][]string{freertrRow(freertrISIS, "no "+freertrSRLevels, "no "+freertrSR)}, freertrIn(freertrFirstLink, "no "+freertrMPLSEnable)...)
}

func (FreeRtrRouterDriver) ISISSetNodeIndex(prefix string, index int) [][]string {
	return freertrIn("dum0", freertrSRIndex+" "+strconv.Itoa(index), freertrSRNode)
}

func (FreeRtrRouterDriver) ISISRemoveNodeIndex(prefix string) [][]string {
	return freertrIn("dum0", "no "+freertrSRIndex, "no "+freertrSRNode)
}

func freertrSRReads(a types.ActionEntry) bool {
	switch a.Type {
	case "isis_set_segment_routing", "isis_remove_segment_routing", "isis_set_node_index", "isis_remove_node_index":
		return true
	}
	return false
}

// srBlock is the block the process keeps, its first label and its size.
func (c freertrConfig) srBlock() (first, size int, on bool) {
	for _, l := range c.blocks[freertrISIS] {
		f := strings.Fields(l)
		if len(f) == 4 && f[0] == freertrSR && f[2] == "base" {
			size, errSize := strconv.Atoi(f[1])
			first, errFirst := strconv.Atoi(f[3])
			return first, size, errSize == nil && errFirst == nil
		}
	}
	return 0, 0, false
}

// srLevels is whether a level carries it. The router keeps the word by
// level, whatever was typed.
func (c freertrConfig) srLevels() bool {
	for _, l := range c.blocks[freertrISIS] {
		if strings.HasSuffix(l, " "+freertrSR) && strings.HasPrefix(l, "level") {
			return true
		}
	}
	return false
}

// srIndex is the index an interface holds, by the router's name for it.
func (c freertrConfig) srIndex(name string) (int, bool) {
	for _, l := range c.blocks["interface "+name] {
		if rest, ok := strings.CutPrefix(l, freertrSRIndex+" "); ok {
			n, err := strconv.Atoi(rest)
			return n, err == nil
		}
	}
	return 0, false
}

// ifaceHolding is the interface whose own address is the host address.
func (c freertrConfig) ifaceHolding(prefix string) (string, bool) {
	want, err := netip.ParsePrefix(prefix)
	if err != nil {
		return "", false
	}
	for _, name := range c.ifaceNames() {
		if held, ok := freertrHeld(freertrAddrsOf(c.blocks["interface "+name], false).own); ok && held == want {
			return name, true
		}
	}
	return "", false
}

// mplsOff is the rows that take MPLS off the links nothing else needs it
// on: LDP's keep theirs, and all of them while a label by hand is there.
func (c freertrConfig) mplsOff() [][]string {
	if c.labelsByHand() {
		return nil
	}
	var rows [][]string
	for _, iface := range c.links() {
		block := c.blocks["interface "+iface]
		if freertrHasLine(block, freertrMPLSEnable) && !freertrLDPOn(block) {
			rows = append(rows, freertrRow("interface "+iface, "no "+freertrMPLSEnable))
		}
	}
	return rows
}

func freertrSRFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	first, size, on := cfg.srBlock()
	switch a.Type {
	case "isis_remove_segment_routing":
		if !on && !cfg.srLevels() {
			return nil, nil
		}
		var rows [][]string
		for _, name := range cfg.ifaceNames() {
			if _, held := cfg.srIndex(name); held {
				rows = append(rows, freertrRow("interface "+name, "no "+freertrSRIndex, "no "+freertrSRNode))
			}
		}
		rows = append(rows, freertrRow(freertrISIS, "no "+freertrSRLevels, "no "+freertrSR))
		return append(rows, cfg.mplsOff()...), nil
	case "isis_remove_node_index":
		prefix, err := capabilities.SRPrefix(a)
		if err != nil {
			return nil, err
		}
		name, there := cfg.ifaceHolding(prefix)
		if _, held := cfg.srIndex(name); !there || !held {
			return nil, nil
		}
		return [][]string{freertrRow("interface "+name, "no "+freertrSRIndex, "no "+freertrSRNode)}, nil
	}
	if cfg.isisLevel() == "" {
		return nil, fmt.Errorf("%s: IS-IS is not running on the router, isis_set_router starts it", a.Type)
	}
	if a.Type == "isis_set_segment_routing" {
		wantFirst, wantLast := a.FirstLabel, a.LastLabel
		if wantFirst == 0 && wantLast == 0 {
			wantFirst, wantLast = capabilities.SRFirstLabel, capabilities.SRLastLabel
		}
		wantSize := wantLast - wantFirst + 1
		for _, name := range cfg.ifaceNames() {
			if index, held := cfg.srIndex(name); held && index >= wantSize {
				return nil, fmt.Errorf("%s: the index %d of %s does not fit a block of %d labels", a.Type, index, freertrPodIface(name), wantSize)
			}
		}
		rows := cfg.mplsOn()
		var lines []string
		if !on || first != wantFirst || size != wantSize {
			lines = append(lines, freertrSRBlock(wantFirst, wantLast))
		}
		if !cfg.srLevels() {
			lines = append(lines, freertrSRLevels)
		}
		if len(lines) > 0 {
			rows = append(rows, freertrRow(append([]string{freertrISIS}, lines...)...))
		}
		return rows, nil
	}
	// isis_set_node_index
	prefix, err := capabilities.SRPrefix(a)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, fmt.Errorf("%s: freeRtr keeps an index only while segment routing runs, isis_set_segment_routing starts it", a.Type)
	}
	if a.Index >= size {
		return nil, fmt.Errorf("%s: the index %d does not fit the router's block of %d labels", a.Type, a.Index, size)
	}
	name, there := cfg.ifaceHolding(prefix)
	if !there {
		return nil, fmt.Errorf("%s: no interface of the router holds %s as its own address", a.Type, prefix)
	}
	block := cfg.blocks["interface "+name]
	if !freertrHasLine(block, freertrISIS+" enable") {
		return nil, fmt.Errorf("%s: %s is not in IS-IS, isis_add_interface joins it", a.Type, freertrPodIface(name))
	}
	var lines []string
	if held, has := cfg.srIndex(name); !has || held != a.Index {
		lines = append(lines, freertrSRIndex+" "+strconv.Itoa(a.Index))
	}
	if !freertrHasLine(block, freertrSRNode) {
		lines = append(lines, freertrSRNode)
	}
	if len(lines) == 0 {
		return nil, nil
	}
	return [][]string{freertrRow(append([]string{"interface " + name}, lines...)...)}, nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// SRNodes is the router itself and the routers whose index it learned:
// IS-IS's topology names each with its prefixes, and the segment routing
// table has the index of a prefix beside the first label of the way to it.
// The router does not tell another's block, nor one that runs segment
// routing with no index. Its own block is read where it really is: when a
// label of the one asked is taken the router keeps it elsewhere, its config
// still naming the one asked.
func (FreeRtrRouterDriver) SRNodes(namespace, pod string) (capabilities.Rows, error) {
	cfg, err := freertrFetchConfig(namespace, pod)
	if err != nil {
		return nil, err
	}
	return freertrSRNodeRows(cfg, freertrReader(namespace, pod))
}

// freertrSRBase is the first label of the block the router keeps, from its
// label table, which lists the labels of the block that nothing uses under
// no vrf and no interface. The first is one of them, an index starting at 1.
func freertrSRBase(table string) (int, bool) {
	base, found := 0, false
	for _, line := range strings.Split(strings.ReplaceAll(table, "\r", ""), "\n") {
		cells := strings.Split(strings.TrimSpace(line), ";")
		if len(cells) < 4 || cells[1] != "null" || cells[2] != "null" || cells[3] != "null" {
			continue
		}
		if label, err := strconv.Atoi(cells[0]); err == nil && (!found || label < base) {
			base, found = label, true
		}
	}
	return base, found
}

func freertrSRNodeRows(cfg freertrConfig, read func(command string) (string, error)) (capabilities.Rows, error) {
	rows := capabilities.Rows{}
	first, size, on := cfg.srBlock()
	me := cfg.after("hostname")
	if on {
		table, err := read(freertrSRLabels)
		if err != nil {
			return nil, err
		}
		if base, found := freertrSRBase(table); found {
			first = base
		}
		block := fmt.Sprintf("%d-%d", first, first+size-1)
		mine := 0
		for _, name := range cfg.ifaceNames() {
			index, held := cfg.srIndex(name)
			addr, ok := freertrHeld(freertrAddrsOf(cfg.blocks["interface "+name], false).own)
			if !held || !ok {
				continue
			}
			mine++
			rows = append(rows, map[string]string{"node": me, "prefix": addr.String(), "index": strconv.Itoa(index), "label": strconv.Itoa(first + index), "block": block})
		}
		if mine == 0 {
			rows = append(rows, map[string]string{"node": me, "prefix": "", "index": "", "label": "", "block": block})
		}
	}
	var levels []string
	switch cfg.isisLevel() {
	case "level1":
		levels = []string{"1"}
	case "level2":
		levels = []string{"2"}
	case "both":
		levels = []string{"1", "2"}
	}
	if len(levels) == 0 {
		return rows, nil
	}
	table, err := read(freertrSRTable)
	if err != nil {
		return nil, err
	}
	type learned struct{ index, base int }
	indexes := map[string]learned{}
	for _, r := range freertrTable(table) {
		index, errIndex := strconv.Atoi(r["index"])
		base, errBase := strconv.Atoi(r["base"])
		if errIndex == nil && errBase == nil && index > 0 && base > 0 {
			indexes[r["prefix"]] = learned{index, base}
		}
	}
	seen := map[string]bool{}
	for _, level := range levels {
		topology, err := read(freertrSRNodes + level)
		if err != nil {
			return nil, err
		}
		for _, r := range freertrTable(topology) {
			l, has := indexes[r["value"]]
			if r["category"] != "prefix" || !has || r["node"] == me || seen[r["node"]+" "+r["value"]] {
				continue
			}
			seen[r["node"]+" "+r["value"]] = true
			rows = append(rows, map[string]string{"node": r["node"], "prefix": r["value"], "index": strconv.Itoa(l.index), "label": strconv.Itoa(l.base + l.index), "block": ""})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i]["node"] != rows[j]["node"] {
			return rows[i]["node"] < rows[j]["node"]
		}
		a, _ := strconv.Atoi(rows[i]["index"])
		b, _ := strconv.Atoi(rows[j]["index"])
		return a < b
	})
	return rows, nil
}
