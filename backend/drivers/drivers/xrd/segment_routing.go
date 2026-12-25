package xrd

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.SegmentRoutingCapable = (*XRDRouterDriver)(nil)
var _ capabilities.SegmentRoutingInspector = (*XRDRouterDriver)(nil)

// Segment routing is the router's block, a line of its own outside IS-IS,
// the switch under the process's IPv4 family, and an index on the interface
// that holds the address, which the configuration tells. The router takes
// an index past the block and loses it, and one on an interface outside
// IS-IS would join it, so both are refused here, as is one with no switch.
const (
	xrdSRBlock  = "segment-routing global-block"
	xrdSRSwitch = xrdISIS + " address-family ipv4 unicast segment-routing mpls"
	xrdSRIndex  = "address-family ipv4 unicast prefix-sid"
)

func xrdSRIndexLine(iface string, index int) string {
	return fmt.Sprintf("%s %s index %d", xrdISISIface(iface), xrdSRIndex, index)
}

func (XRDRouterDriver) ISISSetSegmentRouting(first, last int) [][]string {
	return xrdRows(fmt.Sprintf("%s %d %d", xrdSRBlock, first, last), xrdSRSwitch)
}

func (XRDRouterDriver) ISISRemoveSegmentRouting() [][]string {
	return xrdRows("no "+xrdSRSwitch, "no "+xrdSRBlock)
}

// Planned without the node, the address is the first loopback's.
func (XRDRouterDriver) ISISSetNodeIndex(prefix string, index int) [][]string {
	return xrdRows(xrdSRIndexLine("lo", index))
}

func (XRDRouterDriver) ISISRemoveNodeIndex(prefix string) [][]string {
	return xrdRows("no " + xrdISISIface("lo") + " " + xrdSRIndex)
}

func xrdSRReads(a types.ActionEntry) bool {
	switch a.Type {
	case "isis_set_segment_routing", "isis_remove_segment_routing", "isis_set_node_index", "isis_remove_node_index":
		return true
	}
	return false
}

// srBlock is the block the router keeps and whether segment routing runs.
// With no block written it is the one the catalogue takes by default too.
func (c xrdConfig) srBlock() (first, last int, on bool) {
	first, last = capabilities.SRFirstLabel, capabilities.SRLastLabel
	for _, held := range c.under(xrdSRBlock) {
		f := strings.Fields(held)
		if len(f) != 2 {
			continue
		}
		a, errA := strconv.Atoi(f[0])
		b, errB := strconv.Atoi(f[1])
		if errA == nil && errB == nil {
			first, last = a, b
		}
	}
	return first, last, c.has(xrdSRSwitch)
}

// srIndexes is the index each interface holds, by the router's name for it.
func (c xrdConfig) srIndexes() map[string]int {
	out := map[string]int{}
	for _, held := range c.under(xrdISIS + " interface") {
		f := strings.Fields(held)
		if len(f) < 7 || strings.Join(f[1:5], " ") != xrdSRIndex || f[5] != "index" {
			continue
		}
		if index, err := strconv.Atoi(f[6]); err == nil {
			out[f[0]] = index
		}
	}
	return out
}

// ifaceHolding is the interface whose own address is the host address.
func (c xrdConfig) ifaceHolding(prefix string) (string, bool) {
	for _, line := range c.lines {
		name, ok := strings.CutPrefix(line, "interface ")
		if !ok || strings.Contains(name, " ") {
			continue
		}
		if c.addrs(name).primary == prefix {
			return name, true
		}
	}
	return "", false
}

func xrdSRFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	first, last, on := cfg.srBlock()
	indexes := cfg.srIndexes()
	switch a.Type {
	case "isis_remove_segment_routing":
		var lines []string
		for _, name := range slices.Sorted(maps.Keys(indexes)) {
			lines = append(lines, "no "+xrdISISIface(name)+" "+xrdSRIndex)
		}
		if on {
			lines = append(lines, "no "+xrdSRSwitch)
		}
		if len(cfg.under(xrdSRBlock)) > 0 {
			lines = append(lines, "no "+xrdSRBlock)
		}
		return xrdRowsOrNone(lines), nil
	case "isis_remove_node_index":
		prefix, err := capabilities.SRPrefix(a)
		if err != nil {
			return nil, err
		}
		name, there := cfg.ifaceHolding(prefix)
		if _, held := indexes[name]; !there || !held {
			return [][]string{}, nil
		}
		return xrdRows("no " + xrdISISIface(name) + " " + xrdSRIndex), nil
	}
	if len(cfg.under(xrdISIS+" net")) == 0 {
		return nil, fmt.Errorf("%s: IS-IS is not running on the router, isis_set_router starts it", a.Type)
	}
	if a.Type == "isis_set_segment_routing" {
		wantFirst, wantLast := a.FirstLabel, a.LastLabel
		if wantFirst == 0 && wantLast == 0 {
			wantFirst, wantLast = capabilities.SRFirstLabel, capabilities.SRLastLabel
		}
		size := wantLast - wantFirst + 1
		for _, name := range slices.Sorted(maps.Keys(indexes)) {
			if indexes[name] >= size {
				return nil, fmt.Errorf("%s: the index %d of %s does not fit a block of %d labels", a.Type, indexes[name], xrdPodIface(name), size)
			}
		}
		// A label by hand inside the block would be lost to it.
		for _, label := range slices.Sorted(maps.Keys(cfg.labelEntries())) {
			if label >= wantFirst && label <= wantLast {
				return nil, fmt.Errorf("%s: the label %d, written by hand on this router, is in the block %d to %d", a.Type, label, wantFirst, wantLast)
			}
		}
		return xrdRows(fmt.Sprintf("%s %d %d", xrdSRBlock, wantFirst, wantLast), xrdSRSwitch), nil
	}
	// isis_set_node_index
	prefix, err := capabilities.SRPrefix(a)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, fmt.Errorf("%s: XRd keeps an index only while segment routing runs, isis_set_segment_routing starts it", a.Type)
	}
	if size := last - first + 1; a.Index >= size {
		return nil, fmt.Errorf("%s: the index %d does not fit the router's block of %d labels", a.Type, a.Index, size)
	}
	name, there := cfg.ifaceHolding(prefix)
	if !there {
		return nil, fmt.Errorf("%s: no interface of the router holds %s as its own address", a.Type, prefix)
	}
	if !cfg.has(xrdISISIface(name) + " address-family ipv4 unicast") {
		return nil, fmt.Errorf("%s: %s is not in IS-IS, isis_add_interface joins it", a.Type, xrdPodIface(name))
	}
	return xrdRows(xrdSRIndexLine(name, a.Index)), nil
}

// ─── Read ────────────────────────────────────────────────────────────────────

// An LSP is named after its router, then the pseudonode and the fragment.
var (
	xrdLSPRe   = regexp.MustCompile(`^(\S+)\.[0-9a-fA-F]{2}-[0-9a-fA-F]{2}\s`)
	xrdSRGBRe  = regexp.MustCompile(`SRGB Base: (\d+) Range: (\d+)`)
	xrdSRSIDRe = regexp.MustCompile(`Prefix-SID Index: (\d+)`)
	xrdReachRe = regexp.MustCompile(`IP-Extended (\S+)`)
)

// xrdSRNodeRows reads the process's database: the routers that keep a block
// for segment routing, each with the indexes it gave its prefixes. A router
// of both levels is in both databases and its LSP may come in fragments, so
// what each one says is gathered by router first.
func xrdSRNodeRows(shown string) capabilities.Rows {
	type node struct {
		name       string
		base, size int
		hasBlock   bool
		indexes    map[string]int
		prefixes   []string
	}
	nodes := map[string]*node{}
	var order []string
	var n *node
	prefix := ""
	for _, line := range strings.Split(strings.ReplaceAll(shown, "\r", ""), "\n") {
		if m := xrdLSPRe.FindStringSubmatch(line); m != nil {
			if n = nodes[m[1]]; n == nil {
				n = &node{name: m[1], indexes: map[string]int{}}
				nodes[m[1]] = n
				order = append(order, m[1])
			}
			prefix = ""
			continue
		}
		if n == nil {
			continue
		}
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "Hostname:":
			n.name = f[1]
		case xrdSRGBRe.MatchString(line):
			m := xrdSRGBRe.FindStringSubmatch(line)
			n.base, _ = strconv.Atoi(m[1])
			n.size, _ = strconv.Atoi(m[2])
			n.hasBlock = true
		case xrdReachRe.MatchString(line):
			prefix = xrdReachRe.FindStringSubmatch(line)[1]
		case len(f) > 0 && f[0] == "Metric:":
			prefix = ""
		case prefix != "" && xrdSRSIDRe.MatchString(line):
			index, _ := strconv.Atoi(xrdSRSIDRe.FindStringSubmatch(line)[1])
			if _, seen := n.indexes[prefix]; !seen {
				n.prefixes = append(n.prefixes, prefix)
			}
			n.indexes[prefix] = index
		}
	}
	rows := capabilities.Rows{}
	for _, id := range order {
		n := nodes[id]
		if !n.hasBlock && len(n.indexes) == 0 {
			continue
		}
		block := ""
		if n.hasBlock {
			block = fmt.Sprintf("%d-%d", n.base, n.base+n.size-1)
		}
		if len(n.indexes) == 0 {
			rows = append(rows, map[string]string{"node": n.name, "prefix": "", "index": "", "label": "", "block": block})
			continue
		}
		for _, p := range n.prefixes {
			label := ""
			if n.hasBlock {
				label = strconv.Itoa(n.base + n.indexes[p])
			}
			rows = append(rows, map[string]string{"node": n.name, "prefix": p, "index": strconv.Itoa(n.indexes[p]), "label": label, "block": block})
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
	return rows
}

func (XRDRouterDriver) SRNodes(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show isis database verbose")
	if err != nil {
		return nil, err
	}
	return xrdSRNodeRows(out), nil
}
