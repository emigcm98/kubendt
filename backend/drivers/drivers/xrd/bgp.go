package xrd

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.BGPCapable = (*XRDRouterDriver)(nil)

// Every line of the router's BGP starts with its AS, which only
// bgp_set_router carries: the planned lines name it as a word and the ones
// sent take it from what the router holds.
const xrdBGPAnyAS = "router bgp <as>"

func xrdBGPFamily(v6 bool) string {
	return xrdBGPAnyAS + " address-family " + xrdFamily(v6) + " unicast"
}

func xrdBGPNeighbor(address string) string {
	return xrdBGPAnyAS + " neighbor " + address
}

func xrdBGPNeighborFamily(address string) string {
	return xrdBGPNeighbor(address) + " address-family " + xrdFamily(capabilities.IsIPv6(address)) + " unicast"
}

// xrdOption is the line that sets an option, or the one that clears it when
// it was not given.
func xrdOption(given bool, base, value string) string {
	if !given {
		return "no " + base
	}
	if value == "" {
		return base
	}
	return base + " " + value
}

// Both families are there from the start, so a neighbour or a network of
// either finds its own.
func (XRDRouterDriver) BGPSetRouter(as int, routerID string) [][]string {
	bgp := "router bgp " + strconv.Itoa(as)
	return xrdRows(
		xrdOption(routerID != "", bgp+" bgp router-id", routerID),
		bgp+" address-family ipv4 unicast",
		bgp+" address-family ipv6 unicast",
	)
}

func (XRDRouterDriver) BGPRemoveRouter() [][]string {
	return xrdRows("no " + xrdBGPAnyAS)
}

func (XRDRouterDriver) BGPSetTimers(keepalive, holdtime int) [][]string {
	return xrdRows(fmt.Sprintf("%s timers bgp %d %d", xrdBGPAnyAS, keepalive, holdtime))
}

func (XRDRouterDriver) BGPRemoveTimers() [][]string {
	return xrdRows("no " + xrdBGPAnyAS + " timers bgp")
}

// The options not given are cleared, so a second add replaces the first.
func (XRDRouterDriver) BGPAddNeighbor(n capabilities.BGPNeighbor) [][]string {
	x, family := xrdBGPNeighbor(n.Address), xrdBGPNeighborFamily(n.Address)
	source := ""
	if n.UpdateSource != "" {
		source = xrdIface(n.UpdateSource)
	}
	return xrdRows(
		fmt.Sprintf("%s remote-as %d", x, n.RemoteAS),
		family,
		xrdOption(n.RouteReflectorClient, family+" route-reflector-client", ""),
		xrdOption(n.NextHopSelf, family+" next-hop-self", ""),
		xrdOption(n.DefaultOriginate, family+" default-originate", ""),
		xrdOption(source != "", x+" update-source", source),
		xrdOption(n.Multihop > 0, x+" ebgp-multihop", strconv.Itoa(n.Multihop)),
		xrdOption(n.Password != "", x+" password", "clear "+n.Password),
	)
}

func (XRDRouterDriver) BGPRemoveNeighbor(neighbor string) [][]string {
	return xrdRows("no " + xrdBGPNeighbor(neighbor))
}

func xrdDirection(export bool) string {
	if export {
		return "out"
	}
	return "in"
}

// xrdPolicyBlock is a neighbour's policy in the router's policy language:
// what it denies is dropped, and what it permits, everything when it names
// nothing, takes the values and passes. Each prepend goes ahead of the
// path, so the last AS of the list is written first.
func xrdPolicyBlock(p capabilities.BGPPolicy) string {
	var deny, permit []string
	filtered := len(p.Permit) > 0
	for _, r := range p.PrefixRules() {
		entry := r.Prefix
		if r.Le > 0 {
			entry += " le " + strconv.Itoa(r.Le)
		}
		switch {
		case !r.Permit:
			deny = append(deny, entry)
		case filtered:
			permit = append(permit, entry)
		}
	}
	b := []string{"route-policy " + p.RouteMap()}
	if len(deny) > 0 {
		b = append(b, "  if destination in ("+strings.Join(deny, ", ")+") then", "    drop", "  endif")
	}
	indent := "  "
	if filtered {
		b = append(b, "  if destination in ("+strings.Join(permit, ", ")+") then")
		indent = "    "
	}
	if p.LocalPreference != nil {
		b = append(b, indent+"set local-preference "+strconv.Itoa(*p.LocalPreference))
	}
	if p.MED != nil {
		b = append(b, indent+"set med "+strconv.Itoa(*p.MED))
	}
	for i := len(p.Prepend) - 1; i >= 0; {
		n := 1
		for i-n >= 0 && p.Prepend[i-n] == p.Prepend[i] {
			n++
		}
		b = append(b, fmt.Sprintf("%sprepend as-path %d %d", indent, p.Prepend[i], n))
		i -= n
	}
	if p.Color != 0 {
		b = append(b, indent+"set extcommunity color "+xrdColorSet(p.Color))
	}
	b = append(b, indent+"pass")
	if filtered {
		b = append(b, "  endif")
	}
	return strings.Join(append(b, "end-policy"), "\n")
}

// A colour is a set of its own that a policy names: one per colour, shared
// by the policies that give it.
const xrdColorSets = "extcommunity-set opaque kubendt-color-"

func xrdColorSet(color int) string { return "kubendt-color-" + strconv.Itoa(color) }

func xrdColorSetBlock(color int) string {
	return xrdColorSets + strconv.Itoa(color) + "\n  " + strconv.Itoa(color) + "\nend-set"
}

// xrdColorSetsLeft is the sets no policy names once the ones in gone are
// rewritten or removed, keep being the colour the action gives, 0 for none.
func xrdColorSetsLeft(cfg xrdConfig, gone []string, keep int) []string {
	used := map[string]bool{}
	if keep != 0 {
		used[xrdColorSet(keep)] = true
	}
	const set = " set extcommunity color "
	for _, line := range cfg.lines {
		body, rest, ok := strings.Cut(strings.TrimPrefix(line, "route-policy "), set)
		// The policy's name comes first: a line of its body is read under the
		// ones before it.
		policy, _, _ := strings.Cut(body, " ")
		if words := strings.Fields(rest); ok && len(words) > 0 && strings.HasPrefix(line, "route-policy ") && !slices.Contains(gone, policy) {
			used[words[0]] = true
		}
	}
	var lines []string
	for _, line := range cfg.lines {
		if name, ok := strings.CutPrefix(line, "extcommunity-set opaque "); ok && strings.HasPrefix(line, xrdColorSets) && !strings.Contains(name, " ") && !used[name] {
			lines = append(lines, "no "+line)
		}
	}
	return lines
}

func xrdPolicyBinding(neighbor, name string, export bool) string {
	return xrdBGPNeighborFamily(neighbor) + " route-policy " + name + " " + xrdDirection(export)
}

// The policy is one block, written whole each time, then bound in the
// neighbour's family.
func (XRDRouterDriver) BGPSetPolicy(p capabilities.BGPPolicy) [][]string {
	rows := xrdRows(xrdPolicyBlock(p), xrdPolicyBinding(p.Neighbor, p.RouteMap(), p.Export))
	if p.Color != 0 {
		rows = append(xrdRows(xrdColorSetBlock(p.Color)), rows...)
	}
	return rows
}

func (XRDRouterDriver) BGPRemovePolicy(neighbor string, export, v6 bool) [][]string {
	name := capabilities.BGPRouteMap(neighbor, export)
	return xrdRows("no "+xrdPolicyBinding(neighbor, name, export), "no route-policy "+name)
}

func (XRDRouterDriver) BGPAddNetwork(network string, v6 bool) [][]string {
	return xrdRows(xrdBGPFamily(v6) + " network " + network)
}

func (XRDRouterDriver) BGPRemoveNetwork(network string, v6 bool) [][]string {
	return xrdRows("no " + xrdBGPFamily(v6) + " network " + network)
}

func (XRDRouterDriver) BGPAddAggregate(prefix string, summaryOnly, v6 bool) [][]string {
	line := xrdBGPFamily(v6) + " aggregate-address " + prefix
	if summaryOnly {
		line += " summary-only"
	}
	return xrdRows(line)
}

func (XRDRouterDriver) BGPRemoveAggregate(prefix string, v6 bool) [][]string {
	return xrdRows("no " + xrdBGPFamily(v6) + " aggregate-address " + prefix)
}

func (XRDRouterDriver) BGPRedistribute(r capabilities.Redistribution, v6 bool) [][]string {
	lines, _ := xrdBGPRedistributeLines(xrdConfig{}, "bgp_redistribute", r, v6, true)
	return xrdRows(lines...)
}

func (XRDRouterDriver) BGPRemoveRedistribute(source string, v6 bool) [][]string {
	lines, _ := xrdBGPRedistributeLines(xrdConfig{}, "bgp_remove_redistribute", capabilities.Redistribution{Source: source}, v6, false)
	return xrdRows(lines...)
}

func xrdBGPRedistributeLines(cfg xrdConfig, action string, r capabilities.Redistribution, v6, add bool) ([]string, error) {
	source, err := xrdRedistributeSource(cfg, action, r.Source, "bgp")
	if err != nil {
		if cfg.lines == nil {
			return []string{xrdOption(add, xrdBGPFamily(v6)+" redistribute "+r.Source, "")}, nil
		}
		return nil, err
	}
	base := xrdBGPFamily(v6) + " redistribute " + source
	if !add {
		return []string{"no " + base}, nil
	}
	if r.Metric != nil {
		base += " metric " + strconv.Itoa(*r.Metric)
	}
	if !xrdOwnRoutes(r.Source) {
		return []string{base}, nil
	}
	return []string{xrdLabPolicyBlock(cfg), base + " route-policy " + xrdLabPolicy}, nil
}

// ─── Against the node ────────────────────────────────────────────────────────

// xrdBGPAS is the AS the router's BGP runs in, "" when it runs none.
func xrdBGPAS(cfg xrdConfig) string {
	for _, line := range cfg.lines {
		if rest, ok := strings.CutPrefix(line, "router bgp "); ok {
			return strings.Fields(rest)[0]
		}
	}
	return ""
}

// xrdPassPolicy lets everything through. The router drops every route of
// an eBGP neighbour that no policy allows, which a lab never wants, so one
// with no policy of the lab's in a direction is bound to this one.
const xrdPassPolicy = "kubendt-pass"

const xrdPassPolicyBlock = "route-policy " + xrdPassPolicy + "\n  pass\nend-policy"

var xrdNeighborPolicyRe = regexp.MustCompile(`^kubendt-.*-(in|out)$`)

// xrdBoundPolicy is the policy a neighbour is bound to in one direction.
func xrdBoundPolicy(cfg xrdConfig, bgp, neighbor string, export bool) string {
	family := bgp + " neighbor " + neighbor + " address-family " + xrdFamily(capabilities.IsIPv6(neighbor)) + " unicast route-policy"
	for _, held := range cfg.under(family) {
		if f := strings.Fields(held); len(f) == 2 && f[1] == xrdDirection(export) {
			return f[0]
		}
	}
	return ""
}

// xrdPassLines binds an eBGP neighbour to the pass policy where the lab set
// none, and takes it off a neighbour of the router's own AS.
func xrdPassLines(cfg xrdConfig, bgp, neighbor string, ebgp bool) []string {
	var lines []string
	for _, export := range []bool{false, true} {
		bound := xrdBoundPolicy(cfg, bgp, neighbor, export)
		binding := strings.Replace(xrdPolicyBinding(neighbor, xrdPassPolicy, export), xrdBGPAnyAS, bgp, 1)
		switch {
		case ebgp && bound == "":
			lines = append(lines, binding)
		case !ebgp && bound == xrdPassPolicy:
			lines = append(lines, "no "+binding)
		}
	}
	if ebgp && len(lines) > 0 {
		lines = append([]string{xrdPassPolicyBlock}, lines...)
	}
	return lines
}

func xrdBGPClears(action string) bool {
	return strings.HasPrefix(action, "bgp_remove_")
}

// xrdBGPFromConfig builds a BGP action for the AS the router runs in, and
// what else of it depends on what the router holds.
func xrdBGPFromConfig(d XRDRouterDriver, cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	held := xrdBGPAS(cfg)
	if a.Type == "bgp_set_router" {
		if held != "" && held != strconv.Itoa(a.AS) {
			return nil, fmt.Errorf("bgp_set_router: the router runs BGP in AS %s, bgp_remove_router comes first", held)
		}
		return d.BGPSetRouter(a.AS, a.RouterID), nil
	}
	if held == "" {
		if xrdBGPClears(a.Type) {
			return [][]string{}, nil
		}
		return nil, fmt.Errorf("%s: the router runs no BGP, bgp_set_router comes first", a.Type)
	}
	bgp := "router bgp " + held
	var lines []string
	switch a.Type {
	case "bgp_redistribute", "bgp_remove_redistribute":
		r := capabilities.Redistribution{Source: a.Redistribute}
		if a.Type == "bgp_redistribute" {
			r.Metric = a.Metric
		}
		var err error
		if lines, err = xrdBGPRedistributeLines(cfg, a.Type, r, a.Family == "6", a.Type == "bgp_redistribute"); err != nil {
			return nil, err
		}
	default:
		desc, ok := actions.Lookup(a.Type)
		if !ok {
			return nil, fmt.Errorf("%s is no action", a.Type)
		}
		planned, err := desc.Run(d, a)
		if err != nil {
			return nil, err
		}
		for _, row := range planned {
			lines = append(lines, row...)
		}
	}
	neighbor := bgp + " neighbor " + a.Neighbor
	isNeighbor := a.Neighbor != "" && len(cfg.under(neighbor+" remote-as")) > 0
	ebgp := func() bool {
		for _, as := range cfg.under(neighbor + " remote-as") {
			return as != held
		}
		return false
	}
	switch a.Type {
	case "bgp_add_neighbor":
		lines = append(lines, xrdPassLines(cfg, bgp, a.Neighbor, strconv.Itoa(a.RemoteAS) != held)...)
	case "bgp_remove_neighbor":
		for _, export := range []bool{false, true} {
			if name := xrdBoundPolicy(cfg, bgp, a.Neighbor, export); xrdNeighborPolicyRe.MatchString(name) {
				lines = append(lines, "no route-policy "+name)
			}
		}
		lines = append(lines, xrdColorSetsLeft(cfg, []string{capabilities.BGPRouteMap(a.Neighbor, false)}, 0)...)
	case "bgp_set_import_policy", "bgp_set_export_policy":
		if !isNeighbor {
			return nil, fmt.Errorf("%s: %s is no neighbor of the router", a.Type, a.Neighbor)
		}
		// A colour the policy gave before and no other does goes with it.
		if a.Type == "bgp_set_import_policy" {
			lines = append(lines, xrdColorSetsLeft(cfg, []string{capabilities.BGPRouteMap(a.Neighbor, false)}, a.Color)...)
		}
	case "bgp_remove_import_policy", "bgp_remove_export_policy":
		export := a.Type == "bgp_remove_export_policy"
		name := capabilities.BGPRouteMap(a.Neighbor, export)
		switch bound := xrdBoundPolicy(cfg, bgp, a.Neighbor, export); {
		case bound != name:
			lines = nil
			if cfg.has("route-policy " + name) {
				lines = []string{"no route-policy " + name}
			}
		case ebgp():
			lines = []string{xrdPassPolicyBlock, xrdPolicyBinding(a.Neighbor, xrdPassPolicy, export), "no route-policy " + name}
		}
		if !export {
			lines = append(lines, xrdColorSetsLeft(cfg, []string{name}, 0)...)
		}
	case "bgp_remove_router":
		// IS-IS redistributes what BGP knows by the AS it runs in: left
		// behind, the line would name a BGP that is gone.
		for _, family := range xrdISISFamilies {
			if len(cfg.under(xrdISISFamily(family)+" redistribute bgp")) > 0 {
				return nil, fmt.Errorf("%s: IS-IS redistributes what BGP knows, isis_remove_redistribute bgp first", a.Type)
			}
		}
		var gone []string
		for _, line := range cfg.lines {
			if name, ok := strings.CutPrefix(line, "route-policy "); ok && !strings.Contains(name, " ") &&
				(name == xrdPassPolicy || xrdNeighborPolicyRe.MatchString(name)) {
				lines = append(lines, "no route-policy "+name)
				gone = append(gone, name)
			}
		}
		lines = append(lines, xrdColorSetsLeft(cfg, gone, 0)...)
	}
	for i, line := range lines {
		lines[i] = strings.Replace(line, xrdBGPAnyAS, bgp, 1)
	}
	return xrdRowsOrNone(lines), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

var _ capabilities.BGPInspector = (*XRDRouterDriver)(nil)

// xrdBGPSummaryRows reads the neighbours of `show bgp <family> unicast
// summary`. The last column is the prefixes received once the session is
// up and its state until then. A long address has its line to itself.
func xrdBGPSummaryRows(shown, family string) capabilities.Rows {
	rows := capabilities.Rows{}
	table, alone := false, ""
	for _, line := range strings.Split(shown, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) > 0 && f[0] == "Neighbor":
			table = true
			continue
		case !table || len(f) == 0:
			continue
		case len(f) == 1:
			alone = f[0]
			continue
		case alone != "":
			f, alone = append([]string{alone}, f...), ""
		}
		if len(f) < 10 {
			continue
		}
		state, received := "Established", f[9]
		if _, err := strconv.Atoi(f[9]); err != nil {
			state, received = strings.Join(f[9:], " "), ""
		}
		rows = append(rows, map[string]string{
			"family": family, "neighbor": f[0], "remote_as": f[2], "state": state,
			"prefixes_received": received, "prefixes_sent": "", "uptime": f[8],
		})
	}
	return rows
}

// xrdBGPRouteRows reads the table of `show bgp <family> unicast`, whose
// columns stand where its header puts them: the numbers end under their
// titles. A path of a prefix already named leaves the prefix out, and a
// long prefix has its line to itself. The best path of a prefix goes first.
func xrdBGPRouteRows(shown, family string) capabilities.Rows {
	rows := capabilities.Rows{}
	var at struct{ network, nextHop, metric, locPrf, weight int }
	table, prefix, status := false, "", ""
	cut := func(line string, from, to int) string {
		if from >= min(to, len(line)) {
			return ""
		}
		return strings.TrimSpace(line[from:min(to, len(line))])
	}
	for _, line := range strings.Split(shown, "\n") {
		line = strings.TrimRight(line, "\r ")
		if i := strings.Index(line, "Network"); !table && i >= 0 && strings.Contains(line, "Next Hop") {
			at.network, at.nextHop = i, strings.Index(line, "Next Hop")
			at.metric = strings.Index(line, "Metric") + len("Metric")
			at.locPrf = strings.Index(line, "LocPrf") + len("LocPrf")
			at.weight = strings.Index(line, "Weight") + len("Weight")
			table = true
			continue
		}
		if !table || line == "" || strings.HasPrefix(line, "Processed") {
			continue
		}
		if len(line) <= at.network {
			continue
		}
		// A prefix too long for its column has the line to itself, with the
		// status of the path that follows.
		if f := strings.Fields(line[at.network:]); len(f) == 1 {
			prefix, status = f[0], line[:at.network]
			continue
		}
		if len(line) <= at.nextHop {
			continue
		}
		if p := cut(line, at.network, at.nextHop); p != "" {
			prefix, status = p, line[:at.network]
		} else if strings.TrimSpace(line[:at.network]) != "" {
			status = line[:at.network]
		}
		hop := strings.Fields(line[at.nextHop:])
		if len(hop) == 0 || prefix == "" {
			continue
		}
		path := strings.Fields(cut(line, at.weight, len(line)))
		if n := len(path); n > 0 && strings.Contains("ie?", path[n-1]) {
			path = path[:n-1]
		}
		best := ""
		if strings.Contains(status, ">") {
			best = "yes"
		}
		status = ""
		// A route with a colour shows it after its next hop, as C:10.
		med := strings.Fields(cut(line, at.nextHop+len(hop[0]), at.metric))
		if len(med) > 0 && strings.HasPrefix(med[0], "C:") {
			med = med[1:]
		}
		rows = append(rows, map[string]string{
			"family": family, "prefix": prefix, "next_hop": hop[0],
			"med": strings.Join(med, " "), "local_pref": cut(line, at.metric, at.locPrf),
			"as_path": strings.Join(path, " "), "best": best,
		})
	}
	order := map[string]int{}
	for i, r := range rows {
		if _, seen := order[r["prefix"]]; !seen {
			order[r["prefix"]] = i
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if a, b := order[rows[i]["prefix"]], order[rows[j]["prefix"]]; a != b {
			return a < b
		}
		return rows[i]["best"] == "yes" && rows[j]["best"] != "yes"
	})
	return rows
}

func xrdBGPRead(namespace, pod, what string, parse func(shown, family string) capabilities.Rows) (capabilities.Rows, error) {
	rows := capabilities.Rows{}
	for _, f := range []struct{ name, family string }{{"ipv4", "4"}, {"ipv6", "6"}} {
		out, err := xrdRead(namespace, pod, "show bgp "+f.name+" unicast"+what)
		if err != nil {
			return nil, err
		}
		rows = append(rows, parse(out, f.family)...)
	}
	return rows, nil
}

func (XRDRouterDriver) BGPSummary(namespace, pod string) (capabilities.Rows, error) {
	return xrdBGPRead(namespace, pod, " summary", xrdBGPSummaryRows)
}

func (XRDRouterDriver) BGPRoutes(namespace, pod string) (capabilities.Rows, error) {
	return xrdBGPRead(namespace, pod, "", xrdBGPRouteRows)
}
