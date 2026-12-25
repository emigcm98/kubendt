package xrd

import (
	"net/netip"
	"slices"
	"sort"
	"strings"

	"kubendt/capabilities"
)

var _ capabilities.LDPCapable = (*XRDRouterDriver)(nil)
var _ capabilities.LDPInspector = (*XRDRouterDriver)(nil)

// LDP speaks from the id's address and gives labels to host routes alone,
// as the other routers of a core do. The id and the interfaces come in
// either order.
const (
	xrdLDP     = "mpls ldp"
	xrdLDPIPv4 = xrdLDP + " address-family ipv4"
)

func (XRDRouterDriver) LDPSetRouter(routerID string) [][]string {
	return xrdRows(
		xrdLDP+" router-id "+routerID,
		xrdLDPIPv4+" discovery transport-address "+routerID,
		xrdLDPIPv4+" label local allocate for host-routes",
	)
}

func (XRDRouterDriver) LDPRemoveRouter() [][]string {
	return xrdRows("no " + xrdLDP)
}

func (XRDRouterDriver) LDPAddInterface(iface string) [][]string {
	return xrdRows(xrdLDP + " interface " + xrdIface(iface))
}

func (XRDRouterDriver) LDPRemoveInterface(iface string) [][]string {
	return xrdRows("no " + xrdLDP + " interface " + xrdIface(iface))
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// xrdLDPPeer is a neighbour with a session, as `show mpls ldp neighbor`
// tells it.
type xrdLDPPeer struct {
	id, transport, state, uptime string
	ifaces, addresses            []string
}

// xrdLDPID is a neighbour's id without the label space every one ends in.
func xrdLDPID(id string) string {
	return strings.TrimSuffix(strings.TrimSuffix(id, ","), ":0")
}

func xrdLDPPeers(shown string) []xrdLDPPeer {
	var peers []xrdLDPPeer
	var p *xrdLDPPeer
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(shown, "\r", ""), "\n") {
		text := strings.TrimSpace(line)
		f := strings.Fields(text)
		switch {
		case strings.HasPrefix(text, "Peer LDP Identifier:"):
			peers = append(peers, xrdLDPPeer{id: xrdLDPID(f[len(f)-1])})
			p, section = &peers[len(peers)-1], ""
		case p == nil || len(f) == 0:
		case strings.HasPrefix(text, "TCP connection:") && len(f) > 2:
			// The neighbour's end first, with its port.
			if at := strings.LastIndex(f[2], ":"); at > 0 {
				p.transport = f[2][:at]
			}
		case strings.HasPrefix(text, "State:") && len(f) > 1:
			p.state = strings.ToLower(strings.TrimSuffix(f[1], ";"))
			if p.state == "oper" {
				p.state = "operational"
			}
		case strings.HasPrefix(text, "Up time:"):
			p.uptime = f[len(f)-1]
		case strings.HasPrefix(text, "LDP Discovery Sources:"):
			section = "sources"
		case strings.HasPrefix(text, "Addresses bound to this peer:"):
			section = "addresses"
		case section == "sources":
			if name := xrdPodIface(f[0]); name != f[0] && !slices.Contains(p.ifaces, name) {
				p.ifaces = append(p.ifaces, name)
			}
		case section == "addresses":
			for _, word := range f {
				if _, err := netip.ParseAddr(word); err == nil {
					p.addresses = append(p.addresses, word)
				}
			}
		}
	}
	return peers
}

// xrdLDPFound reads `show mpls ldp discovery`: the interfaces each
// neighbour says hello on, by its id.
func xrdLDPFound(shown string) map[string][]string {
	found := map[string][]string{}
	iface := ""
	for _, line := range strings.Split(strings.ReplaceAll(shown, "\r", ""), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if name := xrdPodIface(f[0]); name != f[0] {
			iface = name
			continue
		}
		if len(f) > 2 && f[0] == "LDP" && f[1] == "Id:" && iface != "" {
			if id := xrdLDPID(f[2]); !slices.Contains(found[id], iface) {
				found[id] = append(found[id], iface)
			}
		}
	}
	return found
}

func xrdAddrLess(a, b string) bool {
	x, errA := netip.ParseAddr(a)
	y, errB := netip.ParseAddr(b)
	if errA != nil || errB != nil {
		return a < b
	}
	return x.Less(y)
}

// xrdLDPNeighborRows is the sessions, and the neighbours that say hello on
// a link and have none yet.
func xrdLDPNeighborRows(sessions, discovery string) capabilities.Rows {
	rows := capabilities.Rows{}
	found := xrdLDPFound(discovery)
	seen := map[string]bool{}
	for _, p := range xrdLDPPeers(sessions) {
		seen[p.id] = true
		ifaces := p.ifaces
		if len(ifaces) == 0 {
			ifaces = found[p.id]
		}
		uptime := ""
		if p.state == "operational" {
			uptime = p.uptime
		}
		rows = append(rows, map[string]string{"neighbor": p.id, "address": p.transport, "interface": strings.Join(ifaces, ", "), "state": p.state, "uptime": uptime})
	}
	for id, ifaces := range found {
		if !seen[id] {
			rows = append(rows, map[string]string{"neighbor": id, "address": "", "interface": strings.Join(ifaces, ", "), "state": "found", "uptime": ""})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return xrdAddrLess(rows[i]["neighbor"], rows[j]["neighbor"]) })
	return rows
}

func (XRDRouterDriver) LDPNeighbors(namespace, pod string) (capabilities.Rows, error) {
	sessions, err := xrdRead(namespace, pod, "show mpls ldp neighbor")
	if err != nil {
		return nil, err
	}
	discovery, err := xrdRead(namespace, pod, "show mpls ldp discovery")
	if err != nil {
		return nil, err
	}
	return xrdLDPNeighborRows(sessions, discovery), nil
}

func xrdLDPLabel(label string) string {
	if label == "ImpNull" {
		return "none"
	}
	return label
}

// xrdLDPNextHops reads `show mpls ldp forwarding`: the next hops each prefix
// leaves by, one more on a line with no prefix of its own.
func xrdLDPNextHops(shown string) map[string][]string {
	hops := map[string][]string{}
	prefix := ""
	for _, line := range strings.Split(strings.ReplaceAll(shown, "\r", ""), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			if _, err := netip.ParsePrefix(f[0]); err != nil {
				prefix = ""
				continue
			}
			prefix = f[0]
		}
		if prefix == "" {
			continue
		}
		for _, word := range f[1:] {
			if _, err := netip.ParseAddr(word); err == nil {
				hops[prefix] = append(hops[prefix], word)
			}
		}
	}
	return hops
}

// xrdLDPBindingRows reads `show mpls ldp bindings`: the label the router
// gave each prefix beside the one each neighbour did. A neighbour's is in
// use when the prefix leaves by one of its addresses.
func xrdLDPBindingRows(bindings, forwarding, sessions string) capabilities.Rows {
	hops := xrdLDPNextHops(forwarding)
	addresses := map[string][]string{}
	for _, p := range xrdLDPPeers(sessions) {
		addresses[p.id] = p.addresses
	}
	rows := capabilities.Rows{}
	prefix, local, told := "", "", false
	// A label of the router's own that no neighbour has one for.
	alone := func() {
		if prefix != "" && !told && local != "" && local != "none" {
			rows = append(rows, map[string]string{"prefix": prefix, "neighbor": "", "local_label": local, "remote_label": "", "in_use": ""})
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(bindings, "\r", ""), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			alone()
			prefix, local, told = "", "", false
			if _, err := netip.ParsePrefix(strings.TrimSuffix(f[0], ",")); err == nil {
				prefix = strings.TrimSuffix(f[0], ",")
			}
			continue
		}
		switch {
		case prefix == "":
		case len(f) > 2 && f[0] == "Local" && f[1] == "binding:":
			local = xrdLDPLabel(f[len(f)-1])
		case len(f) == 2 && strings.HasSuffix(f[0], ":0"):
			id := xrdLDPID(f[0])
			used := ""
			if slices.ContainsFunc(hops[prefix], func(hop string) bool { return slices.Contains(addresses[id], hop) }) {
				used = "yes"
			}
			told = true
			rows = append(rows, map[string]string{"prefix": prefix, "neighbor": id, "local_label": local, "remote_label": xrdLDPLabel(f[1]), "in_use": used})
		}
	}
	alone()
	sort.SliceStable(rows, func(i, j int) bool {
		a, _ := netip.ParsePrefix(rows[i]["prefix"])
		b, _ := netip.ParsePrefix(rows[j]["prefix"])
		if a != b {
			return a.Addr().Less(b.Addr()) || a.Addr() == b.Addr() && a.Bits() < b.Bits()
		}
		return xrdAddrLess(rows[i]["neighbor"], rows[j]["neighbor"])
	})
	return rows
}

func (XRDRouterDriver) LDPBindings(namespace, pod string) (capabilities.Rows, error) {
	var shown [3]string
	for i, command := range []string{"show mpls ldp bindings", "show mpls ldp forwarding", "show mpls ldp neighbor"} {
		out, err := xrdRead(namespace, pod, command)
		if err != nil {
			return nil, err
		}
		shown[i] = out
	}
	return xrdLDPBindingRows(shown[0], shown[1], shown[2]), nil
}
