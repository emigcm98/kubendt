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

// Labels by hand. A static route carries one as its mplsval. An entry that
// takes a label in is a line of the top, `mpls route IN IFACE NEXTHOP OUT`,
// one per label: the interface is the one on the gateway's network, which
// the config tells, and the router wants the whole line back to remove it.
// A link takes labelled packets only with `mpls enable`, which every link of
// the node gets with its first label, the label saying nothing of where it
// comes in.

var _ capabilities.StaticLabelCapable = (*FreeRtrRouterDriver)(nil)
var _ capabilities.MPLSCapable = (*FreeRtrRouterDriver)(nil)

const (
	freertrMPLSRoute  = "mpls route"
	freertrMPLSEnable = "mpls enable"
)

func freertrLabelledRoute(dstCIDR, via, dev string, distance, label int) string {
	line := freertrStaticRoute(dstCIDR, via, dev, distance)
	if line == "" || label == 0 {
		return line
	}
	return line + " mplsval " + strconv.Itoa(label)
}

// freertrRouteLabel is the label a route carries, 0 for none. The router
// keeps one on a route whatever is typed, so more are refused.
func freertrRouteLabel(labels []int) int {
	if len(labels) == 0 {
		return 0
	}
	return labels[0]
}

func (FreeRtrRouterDriver) AddLabelledStaticRoute(dstCIDR, via, dev string, distance int, labels []int) [][]string {
	line := freertrLabelledRoute(dstCIDR, via, dev, distance, freertrRouteLabel(labels))
	if line == "" {
		return nil
	}
	return [][]string{{line}}
}

// Planned without the node, an entry is written as if its gateway were on
// the first link, and its removal names the label alone. The config tells
// which link it is, and the line to take back, when the action's turn comes.
func (FreeRtrRouterDriver) MPLSAddLabelSwap(s capabilities.LabelSwap) [][]string {
	const first = "ethernet1"
	return [][]string{freertrRow("interface "+first, freertrMPLSEnable), {freertrLabelEntry(s.Label, first, s.Gateway, s.OutLabel)}}
}

func (FreeRtrRouterDriver) MPLSRemoveLabelSwap(label int) [][]string {
	return [][]string{{"no " + freertrMPLSRoute + " " + strconv.Itoa(label)}}
}

func freertrLabelEntry(label int, iface, gateway string, out int) string {
	if out == 0 {
		out = capabilities.LabelPop
	}
	return fmt.Sprintf("%s %d %s %s %d", freertrMPLSRoute, label, iface, gateway, out)
}

func freertrMPLSReads(a types.ActionEntry) bool {
	return a.Type == "mpls_add_label_swap" || a.Type == "mpls_remove_label_swap"
}

// links is the router's names for the node's link interfaces, in order. The
// pod's own, ethernet0, is not one.
func (c freertrConfig) links() []string {
	var out []string
	for _, line := range c.top {
		name, ok := strings.CutPrefix(line, "interface ethernet")
		if !ok || name == "0" || strings.Contains(name, ".") {
			continue
		}
		if _, err := strconv.Atoi(name); err == nil {
			out = append(out, "ethernet"+name)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.Atoi(strings.TrimPrefix(out[i], "ethernet"))
		b, _ := strconv.Atoi(strings.TrimPrefix(out[j], "ethernet"))
		return a < b
	})
	return out
}

// mplsOn is the rows that make every link take labelled packets, for the
// ones that do not yet.
func (c freertrConfig) mplsOn() [][]string {
	var rows [][]string
	for _, iface := range c.links() {
		if !freertrHasLine(c.blocks["interface "+iface], freertrMPLSEnable) {
			rows = append(rows, freertrRow("interface "+iface, freertrMPLSEnable))
		}
	}
	return rows
}

// ifaceToward is the link whose IPv4 network holds the address.
func (c freertrConfig) ifaceToward(gateway string) (string, bool) {
	gw, err := netip.ParseAddr(strings.TrimSpace(gateway))
	if err != nil {
		return "", false
	}
	for _, iface := range c.links() {
		for _, line := range c.blocks["interface "+iface] {
			rest, ok := strings.CutPrefix(line, "ipv4 address ")
			if !ok {
				continue
			}
			if held, ok := freertrHeld(rest); ok && held.Masked().Contains(gw) {
				return iface, true
			}
		}
	}
	return "", false
}

// labelEntry is the line that takes the label in, "" when there is none.
func (c freertrConfig) labelEntry(label int) string {
	prefix := freertrMPLSRoute + " " + strconv.Itoa(label) + " "
	for _, line := range c.top {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func freertrMPLSFromConfig(cfg freertrConfig, a types.ActionEntry) ([][]string, error) {
	held := cfg.labelEntry(a.Label)
	if a.Type == "mpls_remove_label_swap" {
		if held == "" {
			return nil, nil
		}
		return [][]string{{"no " + held}}, nil
	}
	iface, ok := cfg.ifaceToward(a.Gateway)
	if !ok {
		return nil, fmt.Errorf("%s: no link of this router is on the network of %s", a.Type, a.Gateway)
	}
	want := freertrLabelEntry(a.Label, iface, a.Gateway, a.OutLabel)
	rows := cfg.mplsOn()
	if held != want {
		rows = append(rows, []string{want})
	}
	return rows, nil
}

// MPLSLabels reads `show mpls forwarding`: the label, the vrf, the interface
// and next hop it leaves by, the label it leaves with and what it carried.
// The router's own labels, with no interface, are left out.
func (FreeRtrRouterDriver) MPLSLabels(namespace, pod string) (capabilities.Rows, error) {
	out, err := freertrRead(namespace, pod, "show mpls forwarding")
	if err != nil {
		return nil, err
	}
	return freertrLabelRows(out), nil
}

func freertrLabelRows(text string) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		cells := strings.Split(strings.TrimSpace(line), ";")
		if len(cells) < 5 || cells[2] == "null" {
			continue
		}
		if _, err := strconv.Atoi(cells[0]); err != nil {
			continue
		}
		out := cells[4]
		if out == "unlabelled" {
			out = ""
		}
		rows = append(rows, map[string]string{"label": cells[0], "out_label": capabilities.LabelOut(out), "gateway": cells[3],
			"interface": freertrPodIface(cells[2]), "origin": "", "status": "installed"})
	}
	return rows
}
