package capabilities

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// VtyshRunner runs one vtysh command on a node and returns its output; FRR
// execs vtysh in the pod, VyOS runs the same vtysh inside its guest, so one
// set of parsers serves both.
type VtyshRunner interface {
	Vtysh(namespace, pod, command string) ([]byte, error)
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	case bool:
		if x {
			return "yes"
		}
		return ""
	default:
		return fmt.Sprintf("%v", x)
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// A zebra route table, `show ip route json`: prefix to its routes, each
// with its nexthops; one row per nexthop.
func parseFRRRoutes(data []byte, family string) (Rows, error) {
	var table map[string][]map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	var rows Rows
	prefixes := make([]string, 0, len(table))
	for p := range table {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, prefix := range prefixes {
		for _, route := range table[prefix] {
			hops, _ := route["nexthops"].([]any)
			if len(hops) == 0 {
				hops = []any{map[string]any{}}
			}
			// A prefix may hold routes of several protocols; zebra installs
			// the selected one and the rest wait in the RIB.
			status := ""
			if installed, ok := route["installed"].(bool); ok && !installed {
				status = "not installed"
			} else if selected, ok := route["selected"].(bool); !ok || !selected {
				status = "not installed"
			}
			for _, h := range hops {
				hop, _ := h.(map[string]any)
				rows = append(rows, map[string]string{
					"destination": prefix, "family": family, "protocol": str(route["protocol"]),
					"gateway": str(hop["ip"]), "interface": str(hop["interfaceName"]),
					"distance": str(route["distance"]), "metric": str(route["metric"]), "status": status,
				})
			}
		}
	}
	return rows, nil
}

func parseFRROSPFNeighbors(data []byte) (Rows, error) {
	var doc struct {
		Neighbors map[string][]map[string]any `json:"neighbors"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	ids := make([]string, 0, len(doc.Neighbors))
	for id := range doc.Neighbors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, n := range doc.Neighbors[id] {
			state := str(n["converged"])
			role := str(n["role"])
			if full := str(n["nbrState"]); full != "" {
				if s, r, ok := strings.Cut(full, "/"); ok {
					if state == "" {
						state = s
					}
					if role == "" {
						role = r
					}
				} else if state == "" {
					state = full
				}
			}
			iface, _, _ := strings.Cut(str(n["ifaceName"]), ":")
			rows = append(rows, map[string]string{
				"neighbor": id, "address": str(n["ifaceAddress"]), "interface": iface, "state": state, "role": role,
				"priority": str(n["nbrPriority"]), "dead_time": str(n["deadTime"]),
			})
		}
	}
	return rows, nil
}

func parseFRROSPFInterfaces(data []byte) (Rows, error) {
	var doc struct {
		Interfaces map[string]map[string]any `json:"interfaces"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	for _, name := range sortedKeysOf(doc.Interfaces) {
		i := doc.Interfaces[name]
		address := str(i["ipAddress"])
		if l := str(i["ipAddressPrefixlen"]); address != "" && l != "" {
			address += "/" + l
		}
		rows = append(rows, map[string]string{
			"interface": name, "address": address, "area": str(i["area"]), "network_type": strings.ToLower(str(i["networkType"])),
			"state": str(i["state"]), "cost": str(i["cost"]), "bandwidth": frrBandwidth(i["bandwidthMbit"]),
			"priority": str(i["priority"]), "neighbors": str(i["nbrAdjacentCount"]),
			"passive": str(i["timerPassiveIface"]),
		})
	}
	return rows, nil
}

// `show ipv6 ospf6 interface json`: every interface of the node by name, the
// ones in OSPFv3 with their area. `type` is the link's, broadcast even on an
// interface set point-to-point, so the state is what tells.
func parseFRROSPF6Interfaces(data []byte) (Rows, error) {
	var doc map[string]map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	for _, name := range sortedKeysOf(doc) {
		i := doc[name]
		if i["attachedToArea"] != true {
			continue
		}
		rows = append(rows, map[string]string{
			"interface": name, "area": str(i["areaId"]), "state": str(i["ospf6InterfaceState"]), "cost": str(i["cost"]),
			"priority": str(i["priority"]), "hello": str(i["timerIntervalsConfigHello"]), "dead": str(i["timerIntervalsConfigDead"]),
			"passive": str(i["timerPassiveIface"]),
		})
	}
	return rows, nil
}

// frrBandwidth is an interface's bandwidth in Mbit/s, empty where zebra has
// none to give, as on a guest's NIC that reports no speed.
func frrBandwidth(v any) string {
	if n, ok := v.(float64); !ok || n <= 0 {
		return ""
	}
	return str(v)
}

func sortedKeysOf(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func parseFRROSPF6Neighbors(data []byte) (Rows, error) {
	var doc struct {
		Neighbors []map[string]any `json:"neighbors"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	for _, n := range doc.Neighbors {
		rows = append(rows, map[string]string{
			"neighbor": str(n["neighborId"]), "interface": str(n["interfaceName"]), "state": str(n["state"]), "role": str(n["interfaceState"]),
			"priority": str(n["priority"]), "dead_time": str(n["deadTime"]),
		})
	}
	return rows, nil
}

// `show bgp summary json`: one block per address family, peers keyed by
// address.
func parseFRRBGPSummary(data []byte) (Rows, error) {
	var doc map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	for _, af := range []struct{ key, family string }{{"ipv4Unicast", "4"}, {"ipv6Unicast", "6"}} {
		block, _ := doc[af.key].(map[string]any)
		peers, _ := block["peers"].(map[string]any)
		for _, addr := range sortedKeys(peers) {
			p, _ := peers[addr].(map[string]any)
			rows = append(rows, map[string]string{
				"family": af.family, "neighbor": addr, "remote_as": str(p["remoteAs"]), "state": str(p["state"]),
				"prefixes_received": str(p["pfxRcd"]), "prefixes_sent": str(p["pfxSnt"]), "uptime": str(p["peerUptime"]),
			})
		}
	}
	return rows, nil
}

// `show bgp <family> unicast json`: routes keyed by prefix, each a list of
// paths. A path from an eBGP neighbour carries no locPrf unless a policy set
// one. The best path of a prefix goes first in the rows.
func parseFRRBGPRoutes(data []byte, family string) (Rows, error) {
	var doc struct {
		Routes map[string][]map[string]any `json:"routes"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	prefixes := make([]string, 0, len(doc.Routes))
	for p := range doc.Routes {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	var rows Rows
	for _, prefix := range prefixes {
		paths := doc.Routes[prefix]
		sort.SliceStable(paths, func(i, j int) bool { return paths[i]["bestpath"] == true && paths[j]["bestpath"] != true })
		for _, p := range paths {
			nextHop := ""
			if hops, _ := p["nexthops"].([]any); len(hops) > 0 {
				hop, _ := hops[0].(map[string]any)
				nextHop = str(hop["ip"])
			}
			best := ""
			if p["bestpath"] == true {
				best = "yes"
			}
			rows = append(rows, map[string]string{
				"family": family, "prefix": prefix, "next_hop": nextHop, "local_pref": str(p["locPrf"]), "med": str(p["metric"]),
				"as_path": str(p["path"]), "best": best,
			})
		}
	}
	return rows, nil
}

// `show isis neighbor json`: areas, each with circuits; a circuit with an
// adjacency carries it flat (adj, interface, level, state, expires-in),
// older releases nested the interface as an object.
func parseFRRISISNeighbors(data []byte) (Rows, error) {
	var doc struct {
		Areas []struct {
			Area     string           `json:"area"`
			Circuits []map[string]any `json:"circuits"`
		} `json:"areas"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var rows Rows
	for _, a := range doc.Areas {
		for _, c := range a.Circuits {
			adj := str(c["adj"])
			if adj == "" {
				continue
			}
			iface, level, state, hold := str(c["interface"]), str(c["level"]), str(c["state"]), str(c["expires-in"])
			if nested, ok := c["interface"].(map[string]any); ok {
				iface, level, state, hold = str(nested["name"]), str(nested["level"]), str(nested["state"]), str(nested["expires-in"])
			}
			rows = append(rows, map[string]string{"neighbor": adj, "interface": iface, "level": level, "state": state, "hold_time": hold})
		}
	}
	return rows, nil
}

// The reads, each one vtysh command and its parser.

func FRRRoutes(r VtyshRunner, namespace, pod string) (Rows, error) {
	v4, err := r.Vtysh(namespace, pod, "show ip route json")
	if err != nil {
		return nil, err
	}
	rows, err := parseFRRRoutes(v4, "4")
	if err != nil {
		return nil, err
	}
	v6, err := r.Vtysh(namespace, pod, "show ipv6 route json")
	if err != nil {
		return nil, err
	}
	rows6, err := parseFRRRoutes(v6, "6")
	if err != nil {
		return nil, err
	}
	return append(rows, rows6...), nil
}

func FRROSPFNeighbors(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ip ospf neighbor json")
	if err != nil {
		return nil, err
	}
	return parseFRROSPFNeighbors(out)
}

func FRROSPFInterfaces(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ip ospf interface json")
	if err != nil {
		return nil, err
	}
	return parseFRROSPFInterfaces(out)
}

func FRROSPF6Neighbors(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ipv6 ospf6 neighbor json")
	if err != nil {
		return nil, err
	}
	return parseFRROSPF6Neighbors(out)
}

func FRROSPF6Interfaces(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ipv6 ospf6 interface json")
	if err != nil {
		return nil, err
	}
	return parseFRROSPF6Interfaces(out)
}

// RIP has no JSON of its own in FRR; the routes it put in zebra are the
// table that matters, v4 and v6.
func FRRRIPRoutes(r VtyshRunner, namespace, pod string) (Rows, error) {
	var rows Rows
	for _, q := range []struct{ cmd, family string }{{"show ip route rip json", "4"}, {"show ipv6 route ripng json", "6"}} {
		out, err := r.Vtysh(namespace, pod, q.cmd)
		if err != nil {
			return nil, err
		}
		parsed, err := parseFRRRoutes(out, q.family)
		if err != nil {
			return nil, err
		}
		for _, row := range parsed {
			rows = append(rows, map[string]string{"destination": row["destination"], "gateway": row["gateway"], "interface": row["interface"], "metric": row["metric"]})
		}
	}
	return rows, nil
}

func FRRBGPSummary(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show bgp summary json")
	if err != nil {
		return nil, err
	}
	return parseFRRBGPSummary(out)
}

func FRRBGPRoutes(r VtyshRunner, namespace, pod string) (Rows, error) {
	var rows Rows
	for _, q := range []struct{ cmd, family string }{{"show bgp ipv4 unicast json", "4"}, {"show bgp ipv6 unicast json", "6"}} {
		out, err := r.Vtysh(namespace, pod, q.cmd)
		if err != nil {
			return nil, err
		}
		parsed, err := parseFRRBGPRoutes(out, q.family)
		if err != nil {
			return nil, err
		}
		rows = append(rows, parsed...)
	}
	return rows, nil
}

func FRRISISNeighbors(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show isis neighbor json")
	if err != nil {
		return nil, err
	}
	return parseFRRISISNeighbors(out)
}

// FRRBFDPeers is the BFD sessions of the router. A daemon makes its session
// when it finds the neighbour and drops it when it loses it, so one that is
// down is a peer that never answered, or a static route's.
func FRRBFDPeers(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show bfd peers json")
	if err != nil {
		return nil, err
	}
	return parseFRRBFDPeers(out)
}

func parseFRRBFDPeers(data []byte) (Rows, error) {
	var list []map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	rows := Rows{}
	for _, p := range list {
		uptime := ""
		if p["status"] == "up" {
			uptime = str(p["uptime"]) + "s"
		}
		rows = append(rows, map[string]string{
			"peer": str(p["peer"]), "interface": str(p["interface"]), "state": str(p["status"]), "uptime": uptime,
			"transmit": str(p["transmit-interval"]), "receive": str(p["receive-interval"]), "multiplier": str(p["detect-multiplier"]),
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i]["interface"] != rows[j]["interface"] {
			return rows[i]["interface"] < rows[j]["interface"]
		}
		return rows[i]["peer"] < rows[j]["peer"]
	})
	return rows, nil
}

// FRRRouterAdverts is the interfaces zebra advertises on, as it lists them,
// each with what its running-config says: no show command gives the
// prefixes, and the config alone still names an interface that is gone.
func FRRRouterAdverts(r VtyshRunner, namespace, pod string) (Rows, error) {
	live, err := r.Vtysh(namespace, pod, "show ipv6 nd ra-interfaces")
	if err != nil {
		return nil, err
	}
	config, err := r.Vtysh(namespace, pod, "show running-config")
	if err != nil {
		return nil, err
	}
	return parseFRRRouterAdverts(string(live), string(config)), nil
}

func parseFRRRouterAdverts(live, config string) Rows {
	// A name per line under each VRF's headings, which end in a colon.
	advertises := map[string]bool{}
	for _, line := range strings.Split(live, "\n") {
		if f := strings.Fields(line); len(f) == 1 && !strings.HasSuffix(f[0], ":") {
			advertises[f[0]] = true
		}
	}
	rows := Rows{}
	var iface, interval string
	var prefixes, lifetimes []string
	end := func() {
		if advertises[iface] {
			rows = append(rows, RouterAdvertRow(iface, prefixes, lifetimes, interval))
			delete(advertises, iface)
		}
		iface, interval, prefixes, lifetimes = "", "", nil, nil
	}
	for _, line := range strings.Split(config, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) >= 2 && f[0] == "interface" && !strings.HasPrefix(line, " "):
			end()
			iface = f[1]
		case strings.TrimSpace(line) == "exit" && !strings.HasPrefix(line, " "):
			end()
		case iface == "" || len(f) < 4:
		case strings.Join(f[:3], " ") == "ipv6 nd prefix":
			lifetime := ""
			if len(f) > 4 {
				lifetime = f[4]
			}
			prefixes, lifetimes = append(prefixes, f[3]), append(lifetimes, lifetime)
		case strings.Join(f[:3], " ") == "ipv6 nd ra-interval":
			interval = f[len(f)-1]
			if f[3] == "msec" {
				interval += " ms"
			}
		}
	}
	end()
	sort.Slice(rows, func(i, j int) bool { return rows[i]["interface"] < rows[j]["interface"] })
	return rows
}

// FRRVRRPGroups is the groups vrrpd runs, IPv4 ones, with the state of each.
func FRRVRRPGroups(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show vrrp json")
	if err != nil {
		return nil, err
	}
	return parseFRRVRRPGroups(out)
}

func parseFRRVRRPGroups(data []byte) (Rows, error) {
	var list []struct {
		VRID     int    `json:"vrid"`
		Iface    string `json:"interface"`
		Priority int    `json:"priority"`
		Interval int    `json:"advertisementInterval"`
		Preempt  bool   `json:"preemptMode"`
		V4       struct {
			Status    string   `json:"status"`
			Addresses []string `json:"addresses"`
		} `json:"v4"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	rows := Rows{}
	for _, g := range list {
		// Milliseconds here.
		rows = append(rows, VRRPGroupRow(g.Iface, fmt.Sprint(g.VRID), g.V4.Status, fmt.Sprint(g.Priority), g.V4.Addresses, str(float64(g.Interval)/1000), g.Preempt))
	}
	SortVRRPGroups(rows)
	return rows, nil
}

// SortVRRPGroups orders the rows by interface and group number.
func SortVRRPGroups(rows Rows) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i]["interface"] != rows[j]["interface"] {
			return rows[i]["interface"] < rows[j]["interface"]
		}
		return len(rows[i]["vrid"]) < len(rows[j]["vrid"]) || len(rows[i]["vrid"]) == len(rows[j]["vrid"]) && rows[i]["vrid"] < rows[j]["vrid"]
	})
}

// FRRMPLSLabels is zebra's label table, a row per label and next hop.
func FRRMPLSLabels(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show mpls table json")
	if err != nil {
		return nil, err
	}
	return parseFRRMPLSLabels(out)
}

func parseFRRMPLSLabels(data []byte) (Rows, error) {
	var table map[string]struct {
		Nexthops []struct {
			Type      string `json:"type"`
			OutLabel  any    `json:"outLabel"`
			Stack     []any  `json:"outLabelStack"`
			Installed bool   `json:"installed"`
			Nexthop   string `json:"nexthop"`
			Interface string `json:"interface"`
		} `json:"nexthops"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	rows := Rows{}
	for label, entry := range table {
		for _, n := range entry.Nexthops {
			out := str(n.OutLabel)
			if len(n.Stack) > 1 {
				parts := make([]string, len(n.Stack))
				for i, l := range n.Stack {
					parts[i] = str(l)
				}
				out = strings.Join(parts, "/")
			}
			status := "not installed"
			if n.Installed {
				status = "installed"
			}
			rows = append(rows, map[string]string{"label": label, "out_label": LabelOut(out), "gateway": n.Nexthop, "interface": n.Interface, "origin": strings.ToLower(n.Type), "status": status})
		}
	}
	sortLabels(rows)
	return rows, nil
}

// FRRLDPNeighbors is ldpd's sessions, each with the links its neighbour was
// found on. A neighbour that is found and has no session up stays in a
// state short of OPERATIONAL.
func FRRLDPNeighbors(r VtyshRunner, namespace, pod string) (Rows, error) {
	sessions, err := r.Vtysh(namespace, pod, "show mpls ldp neighbor json")
	if err != nil {
		return nil, err
	}
	found, err := r.Vtysh(namespace, pod, "show mpls ldp discovery json")
	if err != nil {
		return nil, err
	}
	return parseFRRLDPNeighbors(sessions, found)
}

func parseFRRLDPNeighbors(sessions, found []byte) (Rows, error) {
	var nbrs struct {
		Neighbors []struct {
			ID      string `json:"neighborId"`
			State   string `json:"state"`
			Address string `json:"transportAddress"`
			UpTime  string `json:"upTime"`
		} `json:"neighbors"`
	}
	var disc struct {
		Adjacencies []struct {
			ID        string `json:"neighborId"`
			Interface string `json:"interface"`
		} `json:"adjacencies"`
	}
	if len(strings.TrimSpace(string(sessions))) > 0 {
		if err := json.Unmarshal(sessions, &nbrs); err != nil {
			return nil, err
		}
	}
	if len(strings.TrimSpace(string(found))) > 0 {
		if err := json.Unmarshal(found, &disc); err != nil {
			return nil, err
		}
	}
	links := map[string][]string{}
	for _, a := range disc.Adjacencies {
		if a.Interface != "" && !slices.Contains(links[a.ID], a.Interface) {
			links[a.ID] = append(links[a.ID], a.Interface)
		}
	}
	rows := Rows{}
	seen := map[string]bool{}
	for _, n := range nbrs.Neighbors {
		seen[n.ID] = true
		uptime := ""
		if n.State == "OPERATIONAL" {
			uptime = n.UpTime
		}
		sort.Strings(links[n.ID])
		rows = append(rows, map[string]string{"neighbor": n.ID, "address": n.Address, "interface": strings.Join(links[n.ID], ", "), "state": strings.ToLower(n.State), "uptime": uptime})
	}
	// One that says hello on a link and has no session yet.
	for id, on := range links {
		if !seen[id] {
			sort.Strings(on)
			rows = append(rows, map[string]string{"neighbor": id, "address": "", "interface": strings.Join(on, ", "), "state": "found", "uptime": ""})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return ipLess(rows[i]["neighbor"], rows[j]["neighbor"]) })
	return rows, nil
}

// FRRLDPBindings is the label this router gave each prefix and the one each
// neighbour did. ldpd lists every connected network with no label and no
// neighbour, also where LDP no longer runs: those rows say nothing.
func FRRLDPBindings(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show mpls ldp binding json")
	if err != nil {
		return nil, err
	}
	return parseFRRLDPBindings(out)
}

func parseFRRLDPBindings(data []byte) (Rows, error) {
	var table struct {
		Bindings []struct {
			Prefix   string `json:"prefix"`
			Neighbor string `json:"neighborId"`
			Local    string `json:"localLabel"`
			Remote   string `json:"remoteLabel"`
			InUse    int    `json:"inUse"`
		} `json:"bindings"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	label := func(l string) string {
		switch l {
		case "imp-null":
			return "none"
		case "-":
			return ""
		}
		return l
	}
	rows := Rows{}
	for _, b := range table.Bindings {
		used := ""
		if b.InUse != 0 {
			used = "yes"
		}
		if b.Neighbor == "0.0.0.0" {
			b.Neighbor = ""
		}
		if b.Neighbor == "" && (b.Local == "imp-null" || b.Local == "-") {
			continue
		}
		rows = append(rows, map[string]string{"prefix": b.Prefix, "neighbor": b.Neighbor, "local_label": label(b.Local), "remote_label": label(b.Remote), "in_use": used})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := strings.SplitN(rows[i]["prefix"], "/", 2)[0], strings.SplitN(rows[j]["prefix"], "/", 2)[0]
		if a != b {
			return ipLess(a, b)
		}
		return ipLess(rows[i]["neighbor"], rows[j]["neighbor"])
	})
	return rows, nil
}

// ipLess orders two addresses as numbers, and what is no address as text.
func ipLess(a, b string) bool {
	x, errA := netip.ParseAddr(a)
	y, errB := netip.ParseAddr(b)
	if errA != nil || errB != nil {
		return a < b
	}
	return x.Less(y)
}

// sortLabels orders a label table by label, as numbers.
func sortLabels(rows Rows) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, _ := strconv.Atoi(rows[i]["label"])
		b, _ := strconv.Atoi(rows[j]["label"])
		return a < b || a == b && rows[i]["gateway"] < rows[j]["gateway"]
	})
}

// FRRSRNodes is the routers in isisd's database that keep a block for
// segment routing, each with the indexes it gave its prefixes.
func FRRSRNodes(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show isis database detail json")
	if err != nil {
		return nil, err
	}
	return parseFRRSRNodes(out)
}

// An LSP is named after its router, then the pseudonode and the fragment.
var lspIDRe = regexp.MustCompile(`^(.+)\.[0-9a-fA-F]{2}-[0-9a-fA-F]{2}$`)

// A router of both levels is in both databases and its LSP may come in
// fragments, so what each one says is gathered by router first.
func parseFRRSRNodes(data []byte) (Rows, error) {
	var db struct {
		Areas []struct {
			Levels []struct {
				LSPs []struct {
					LSP struct {
						ID string `json:"id"`
					} `json:"lsp"`
					Hostname string `json:"hostname"`
					Block    *struct {
						Base  int `json:"globalBlockBase"`
						Range int `json:"globalBlockRange"`
					} `json:"segmentRoutingGb"`
					Reach []struct {
						Prefix string `json:"ipReach"`
						Sub    struct {
							SR []struct {
								Index *int `json:"index"`
							} `json:"sr"`
						} `json:"subtlvs"`
					} `json:"extIpReach"`
				} `json:"lsps"`
			} `json:"levels"`
		} `json:"areas"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &db); err != nil {
		return nil, err
	}
	type node struct {
		name        string
		base, size  int
		indexes     map[string]int
		hasBlock    bool
		prefixOrder []string
	}
	nodes := map[string]*node{}
	var order []string
	for _, area := range db.Areas {
		for _, level := range area.Levels {
			for _, lsp := range level.LSPs {
				id := lsp.LSP.ID
				if m := lspIDRe.FindStringSubmatch(id); m != nil {
					id = m[1]
				}
				n := nodes[id]
				if n == nil {
					n = &node{name: id, indexes: map[string]int{}}
					nodes[id] = n
					order = append(order, id)
				}
				if lsp.Hostname != "" {
					n.name = lsp.Hostname
				}
				if lsp.Block != nil {
					n.base, n.size, n.hasBlock = lsp.Block.Base, lsp.Block.Range, true
				}
				for _, reach := range lsp.Reach {
					for _, sr := range reach.Sub.SR {
						if sr.Index == nil {
							continue
						}
						if _, seen := n.indexes[reach.Prefix]; !seen {
							n.prefixOrder = append(n.prefixOrder, reach.Prefix)
						}
						n.indexes[reach.Prefix] = *sr.Index
					}
				}
			}
		}
	}
	rows := Rows{}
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
		for _, prefix := range n.prefixOrder {
			label := ""
			if n.hasBlock {
				label = strconv.Itoa(n.base + n.indexes[prefix])
			}
			rows = append(rows, map[string]string{"node": n.name, "prefix": prefix, "index": strconv.Itoa(n.indexes[prefix]), "label": label, "block": block})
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

// FRRSRTEPCE is pathd's session with each PCE it was given.
func FRRSRTEPCE(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show sr-te pcep session json")
	if err != nil {
		return nil, err
	}
	return parseFRRSRTEPCE(out)
}

func parseFRRSRTEPCE(data []byte) (Rows, error) {
	var reply struct {
		Sessions []struct {
			Address string `json:"pceAddress"`
			Status  string `json:"sessionStatus"`
		} `json:"pcepSessions"`
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, err
	}
	rows := Rows{}
	for _, s := range reply.Sessions {
		rows = append(rows, map[string]string{"pce": s.Address, "state": strings.ToLower(s.Status)})
	}
	return rows, nil
}

// FRRSRTEPolicies is pathd's policies. It shows no label of a path: they
// are in zebra's table under the policy's binding label, and what the path
// keeps least is in the configuration alone.
func FRRSRTEPolicies(r VtyshRunner, namespace, pod string) (Rows, error) {
	shown, err := r.Vtysh(namespace, pod, "show sr-te policy detail")
	if err != nil {
		return nil, err
	}
	table, err := r.Vtysh(namespace, pod, "show mpls table json")
	if err != nil {
		return nil, err
	}
	config, err := r.Vtysh(namespace, pod, "show running-config")
	if err != nil {
		return nil, err
	}
	return parseFRRSRTEPolicies(string(shown), table, string(config))
}

var (
	srtePolicyRe = regexp.MustCompile(`^Endpoint: (\S+)\s+Color: (\d+)\s+Name: \S+\s+BSID: (\S+)\s+Status: (\S+)`)
	srteBlockRe  = regexp.MustCompile(`^\s*policy color (\d+) endpoint (\S+)$`)
)

func parseFRRSRTEPolicies(shown string, table []byte, config string) (Rows, error) {
	labels, err := parseFRRMPLSLabels(table)
	if err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for _, l := range labels {
		paths[l["label"]] = l["out_label"]
	}
	// What each policy keeps least, by its colour and far edge.
	minimize := map[string]string{}
	policy := ""
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimRight(line, "\r ")
		if m := srteBlockRe.FindStringSubmatch(line); m != nil {
			policy = m[1] + "/" + m[2]
			continue
		}
		if f := strings.Fields(line); policy != "" && len(f) >= 2 && f[0] == "metric" {
			minimize[policy] = f[1]
		}
		if line == "  exit" {
			policy = ""
		}
	}
	rows := Rows{}
	for _, line := range strings.Split(shown, "\n") {
		m := srtePolicyRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		state := "down"
		if m[4] == "Active" {
			state = "up"
		}
		bind := m[3]
		if bind == "-" {
			bind = ""
		}
		rows = append(rows, map[string]string{"color": m[2], "endpoint": m[1], "state": state, "minimize": minimize[m[2]+"/"+m[1]], "labels": paths[bind], "binding_label": bind})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, _ := strconv.Atoi(rows[i]["color"])
		b, _ := strconv.Atoi(rows[j]["color"])
		return a < b || a == b && ipLess(rows[i]["endpoint"], rows[j]["endpoint"])
	})
	return rows, nil
}

// FRRPIMNeighbors is the routers PIM hears on each interface.
func FRRPIMNeighbors(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ip pim neighbor json")
	if err != nil {
		return nil, err
	}
	return parseFRRPIMNeighbors(out)
}

func parseFRRPIMNeighbors(data []byte) (Rows, error) {
	var byIface map[string]map[string]map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &byIface); err != nil {
		return nil, err
	}
	rows := Rows{}
	for iface, neighbors := range byIface {
		for address, n := range neighbors {
			rows = append(rows, map[string]string{"interface": iface, "neighbor": address, "uptime": str(n["upTime"]), "hold_time": str(n["holdTime"])})
		}
	}
	sortRowsBy(rows, "interface", "neighbor")
	return rows, nil
}

// FRRPIMRendezvousPoints is the rendezvous points the router was told, each
// with the groups it serves and the way to it.
func FRRPIMRendezvousPoints(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ip pim rp-info json")
	if err != nil {
		return nil, err
	}
	return parseFRRPIMRendezvousPoints(out)
}

func parseFRRPIMRendezvousPoints(data []byte) (Rows, error) {
	var byRP map[string][]map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &byRP); err != nil {
		return nil, err
	}
	rows := Rows{}
	for rp, ranges := range byRP {
		for _, g := range ranges {
			iface := str(g["outboundInterface"])
			if iface == "Unknown" {
				iface = ""
			}
			this := "no"
			if g["iAmRP"] == true {
				this = "yes"
			}
			rows = append(rows, map[string]string{"rp": rp, "groups": str(g["group"]), "interface": iface, "this_router": this})
		}
	}
	sortRowsBy(rows, "rp", "groups")
	return rows, nil
}

// FRRIGMPGroups is the groups with a member on each interface, as IGMP
// hears them.
func FRRIGMPGroups(r VtyshRunner, namespace, pod string) (Rows, error) {
	out, err := r.Vtysh(namespace, pod, "show ip igmp groups json")
	if err != nil {
		return nil, err
	}
	return parseFRRIGMPGroups(out)
}

// The interfaces sit beside two counters of the whole router.
func parseFRRIGMPGroups(data []byte) (Rows, error) {
	var top map[string]json.RawMessage
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	rows := Rows{}
	for iface, raw := range top {
		var entry struct {
			Groups []struct {
				Group  string `json:"group"`
				Uptime string `json:"uptime"`
			} `json:"groups"`
		}
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		for _, g := range entry.Groups {
			rows = append(rows, map[string]string{"interface": iface, "group": g.Group, "uptime": g.Uptime})
		}
	}
	sortRowsBy(rows, "interface", "group")
	return rows, nil
}

// FRRMulticastRoutes is the multicast routing table with what each route
// has forwarded, two reads of pimd joined by source and group.
func FRRMulticastRoutes(r VtyshRunner, namespace, pod string) (Rows, error) {
	routes, err := r.Vtysh(namespace, pod, "show ip mroute json")
	if err != nil {
		return nil, err
	}
	counts, err := r.Vtysh(namespace, pod, "show ip mroute count json")
	if err != nil {
		return nil, err
	}
	return parseFRRMulticastRoutes(routes, counts)
}

// pimreg is the kernel's device for the packets a router registers with the
// rendezvous point, not a way out of the router.
func parseFRRMulticastRoutes(routes, counts []byte) (Rows, error) {
	var table map[string]map[string]struct {
		Input  string                    `json:"iif"`
		Uptime string                    `json:"upTime"`
		Out    map[string]map[string]any `json:"oil"`
	}
	var counted map[string]map[string]map[string]any
	if len(strings.TrimSpace(string(routes))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(routes, &table); err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(counts))) > 0 {
		if err := json.Unmarshal(counts, &counted); err != nil {
			return nil, err
		}
	}
	rows := Rows{}
	for group, sources := range table {
		for source, route := range sources {
			outputs := []string{}
			for oif := range route.Out {
				if oif != "pimreg" {
					outputs = append(outputs, oif)
				}
			}
			sort.Strings(outputs)
			rows = append(rows, map[string]string{"source": source, "group": group, "input": route.Input, "outputs": strings.Join(outputs, ", "),
				"packets": str(counted[group][source]["packets"]), "uptime": route.Uptime})
		}
	}
	sortRowsBy(rows, "group", "source")
	return rows, nil
}

func sortRowsBy(rows Rows, first, second string) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i][first] != rows[j][first] {
			return rows[i][first] < rows[j][first]
		}
		return rows[i][second] < rows[j][second]
	})
}
