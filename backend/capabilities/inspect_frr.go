package capabilities

import (
	"encoding/json"
	"fmt"
	"sort"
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
