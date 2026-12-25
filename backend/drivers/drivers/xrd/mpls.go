package xrd

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

// Labels by hand. An entry that takes a label in is a cross-connect of the
// router's static MPLS, with the interface its gateway is on, which the
// configuration tells. A link takes those packets once static MPLS names
// it, so every link of the node is named with the first entry, the label
// saying nothing of where it comes in. The router has no label for a
// static route: its own form asks for a label in of its own.

var _ capabilities.StaticLabelCapable = (*XRDRouterDriver)(nil)
var _ capabilities.MPLSCapable = (*XRDRouterDriver)(nil)

const (
	xrdMPLSStatic = "mpls static"
	xrdLabelEntry = xrdMPLSStatic + " address-family ipv4 unicast local-label"
	// The block the router keeps for the labels of its own links.
	xrdLocalFirst = 15000
	xrdLocalLast  = 15999
)

func xrdLabelEntryLine(label int, iface, gateway string, out int) string {
	word := "pop"
	if out != 0 {
		word = strconv.Itoa(out)
	}
	return fmt.Sprintf("%s %d allocate forward path 1 nexthop %s %s out-label %s", xrdLabelEntry, label, iface, gateway, word)
}

// Refused, see xrdRefusal: the action never gets past the node's turn.
func (XRDRouterDriver) AddLabelledStaticRoute(dstCIDR, via, dev string, distance int, labels []int) [][]string {
	return [][]string{}
}

// Planned without the node, an entry is written as if its gateway were on
// the first link. The configuration tells which it is at the action's turn.
func (XRDRouterDriver) MPLSAddLabelSwap(s capabilities.LabelSwap) [][]string {
	first := xrdRouterPrefix + "0"
	return xrdRows(xrdMPLSStatic+" interface "+first, xrdLabelEntryLine(s.Label, first, s.Gateway, s.OutLabel))
}

func (XRDRouterDriver) MPLSRemoveLabelSwap(label int) [][]string {
	return xrdRows("no " + xrdLabelEntry + " " + strconv.Itoa(label))
}

func xrdMPLSReads(a types.ActionEntry) bool {
	return a.Type == "mpls_add_label_swap" || a.Type == "mpls_remove_label_swap"
}

// links is the router's names for the node's link interfaces, in order.
func (c xrdConfig) links() []string {
	var out []string
	for _, line := range c.lines {
		name, ok := strings.CutPrefix(line, "interface "+xrdRouterPrefix)
		if !ok {
			continue
		}
		if _, err := strconv.Atoi(name); err == nil {
			out = append(out, xrdRouterPrefix+name)
		}
	}
	number := func(name string) int {
		n, _ := strconv.Atoi(strings.TrimPrefix(name, xrdRouterPrefix))
		return n
	}
	sort.Slice(out, func(i, j int) bool { return number(out[i]) < number(out[j]) })
	return out
}

// ifaceToward is the link whose IPv4 network holds the address.
func (c xrdConfig) ifaceToward(gateway string) (string, bool) {
	gw, err := netip.ParseAddr(strings.TrimSpace(gateway))
	if err != nil {
		return "", false
	}
	for _, name := range c.links() {
		held := c.addrs(name)
		for _, cidr := range append([]string{held.primary}, held.secondary...) {
			if p, err := netip.ParsePrefix(cidr); err == nil && p.Masked().Contains(gw) {
				return name, true
			}
		}
	}
	return "", false
}

// labelEntries is the labels the router takes in by hand, each with its
// entry's line, "" for one KubeNDT did not write.
func (c xrdConfig) labelEntries() map[int]string {
	out := map[int]string{}
	for _, rest := range c.under(xrdLabelEntry) {
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		label, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		if _, seen := out[label]; !seen {
			out[label] = ""
		}
		if len(f) > 4 && f[1] == "allocate" && f[2] == "forward" && f[3] == "path" {
			out[label] = xrdLabelEntry + " " + rest
		}
	}
	return out
}

func xrdMPLSFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	entries := cfg.labelEntries()
	_, held := entries[a.Label]
	if a.Type == "mpls_remove_label_swap" {
		switch {
		case !held:
			return [][]string{}, nil
		case len(entries) == 1:
			// The last one takes the links' static MPLS with it.
			return xrdRows("no " + xrdMPLSStatic), nil
		}
		return xrdRows("no " + xrdLabelEntry + " " + strconv.Itoa(a.Label)), nil
	}
	// The router takes a label of a block it keeps and installs nothing.
	if a.Label >= xrdLocalFirst && a.Label <= xrdLocalLast {
		return nil, fmt.Errorf("%s: XRd keeps the labels %d to %d for its own links", a.Type, xrdLocalFirst, xrdLocalLast)
	}
	if first, last, on := cfg.srBlock(); on && a.Label >= first && a.Label <= last {
		return nil, fmt.Errorf("%s: the label %d is in the block segment routing keeps on this router, %d to %d", a.Type, a.Label, first, last)
	}
	iface, ok := cfg.ifaceToward(a.Gateway)
	if !ok {
		return nil, fmt.Errorf("%s: no link of this router is on the network of %s", a.Type, a.Gateway)
	}
	var lines []string
	for _, link := range cfg.links() {
		if !cfg.has(xrdMPLSStatic + " interface " + link) {
			lines = append(lines, xrdMPLSStatic+" interface "+link)
		}
	}
	if want := xrdLabelEntryLine(a.Label, iface, a.Gateway, a.OutLabel); entries[a.Label] != want {
		lines = append(lines, want)
	}
	return xrdRowsOrNone(lines), nil
}

// ─── Read ────────────────────────────────────────────────────────────────────

// xrdLabelOwners reads `show mpls label table`: who gave each label, in the
// words the kernel routers' table uses.
func xrdLabelOwners(shown string) map[string]string {
	owners := map[string]string{}
	for _, line := range strings.Split(shown, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		if _, err := strconv.Atoi(f[1]); err != nil {
			continue
		}
		owner, _, _ := strings.Cut(strings.ToLower(f[2]), "(")
		if owner == "isis" {
			owner = "sr (is-is)"
		}
		owners[f[1]] = owner
	}
	return owners
}

// xrdLabelRows reads `show mpls forwarding`: a row per label and next hop,
// one more way out of a label on a line with no label of its own. The
// router's own labels, which leave by no interface, are left out.
func xrdLabelRows(table string, owners map[string]string) capabilities.Rows {
	rows := capabilities.Rows{}
	label := ""
	for _, line := range strings.Split(strings.ReplaceAll(table, "\r", ""), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			if _, err := strconv.Atoi(f[0]); err != nil {
				label = ""
				continue
			}
			label, f = f[0], f[1:]
		}
		// The label out, what it is for, then the interface, the next hop
		// and the bytes it carried.
		if label == "" || len(f) < 3 || f[0] == "Aggregate" {
			continue
		}
		out, rest := f[0], f[1:len(f)-1]
		gateway, iface := "", ""
		if _, err := netip.ParseAddr(rest[len(rest)-1]); err == nil {
			gateway, rest = rest[len(rest)-1], rest[:len(rest)-1]
		}
		if len(rest) > 0 && xrdPodIface(rest[len(rest)-1]) != rest[len(rest)-1] {
			iface = xrdPodIface(rest[len(rest)-1])
		}
		switch out {
		case "Pop", "Unlabelled":
			out = ""
		case "Exp-Null-v4":
			out = "0"
		}
		// The label table names segment routing's block by its first label
		// alone: a label of the block says what it is for itself.
		origin := owners[label]
		if origin == "" && len(rest) > 0 && rest[0] == "SR" {
			origin = "sr (is-is)"
		}
		rows = append(rows, map[string]string{"label": label, "out_label": capabilities.LabelOut(out), "gateway": gateway,
			"interface": iface, "origin": origin, "status": "installed"})
	}
	return rows
}

func (XRDRouterDriver) MPLSLabels(namespace, pod string) (capabilities.Rows, error) {
	table, err := xrdRead(namespace, pod, "show mpls forwarding")
	if err != nil {
		return nil, err
	}
	owners, err := xrdRead(namespace, pod, "show mpls label table")
	if err != nil {
		return nil, err
	}
	return xrdLabelRows(table, xrdLabelOwners(owners)), nil
}
