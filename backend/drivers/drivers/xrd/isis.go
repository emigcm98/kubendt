package xrd

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.ISISCapable = (*XRDRouterDriver)(nil)
var _ capabilities.ISISInspector = (*XRDRouterDriver)(nil)

// One process, tagged as FRR's is. Metrics are wide and IPv6 rides the IPv4
// topology, which is what the kernel routers speak.
const (
	xrdISIS      = "router isis kubendt"
	xrdISISLabel = "kubendt"
)

var xrdISISFamilies = []string{"ipv4", "ipv6"}

func xrdISISFamily(family string) string {
	return xrdISIS + " address-family " + family + " unicast"
}

func xrdISISIface(iface string) string {
	return xrdISIS + " interface " + xrdIface(iface)
}

// XR says level-2-only where the actions say level-2.
func xrdISISLevel(level string) string {
	if level == "level-2" {
		return "level-2-only"
	}
	return level
}

// xrdISISProcess is what the process holds besides its NET. The LSP size is
// the platform's, so routers of different drivers agree on it.
func xrdISISProcess(net, level string) []string {
	lines := []string{
		xrdISIS + " net " + net,
		xrdISIS + " lsp-mtu " + strconv.Itoa(capabilities.ISISLSPMTU),
	}
	if level == "" {
		lines = append(lines, "no "+xrdISIS+" is-type")
	} else {
		lines = append(lines, xrdISIS+" is-type "+xrdISISLevel(level))
	}
	return append(lines,
		xrdISISFamily("ipv4")+" metric-style wide",
		xrdISISFamily("ipv6")+" metric-style wide",
		xrdISISFamily("ipv6")+" single-topology",
	)
}

func (XRDRouterDriver) ISISSetRouter(net, level string) [][]string {
	return xrdRows(xrdISISProcess(net, level)...)
}

// Planned without the node. With it, what its lines named outside it goes too.
func (XRDRouterDriver) ISISRemoveRouter() [][]string {
	return xrdRows("no " + xrdISIS)
}

// The wanted family joins first. The router pads its hellos to a size a
// link of the platform does not carry, so padding is off on every one. An
// interface joins for IPv6 with IPv6 on, as a kernel's always is: with one
// topology for both families, the router forms no adjacency over an
// interface that is in IS-IS for IPv6 and has none.
func (XRDRouterDriver) ISISAddInterface(iface, level string, v4, v6 bool) [][]string {
	x := xrdISISIface(iface)
	var lines []string
	if v6 {
		lines = append(lines, xrdIn(iface, "ipv6 enable"))
	}
	for _, f := range []struct {
		family string
		joins  bool
	}{{"ipv4", v4}, {"ipv6", v6}} {
		if f.joins {
			lines = append(lines, x+" address-family "+f.family+" unicast")
		}
	}
	for _, f := range []struct {
		family string
		joins  bool
	}{{"ipv4", v4}, {"ipv6", v6}} {
		if !f.joins {
			lines = append(lines, "no "+x+" address-family "+f.family+" unicast")
		}
	}
	if level == "" {
		lines = append(lines, "no "+x+" circuit-type")
	} else {
		lines = append(lines, x+" circuit-type "+xrdISISLevel(level))
	}
	if !strings.HasPrefix(xrdIface(iface), "Loopback") {
		lines = append(lines, x+" hello-padding disable")
	}
	return xrdRows(lines...)
}

func (XRDRouterDriver) ISISRemoveInterface(iface string) [][]string {
	return xrdRows("no " + xrdISISIface(iface))
}

func (XRDRouterDriver) ISISPassiveInterface(iface string) [][]string {
	return xrdRows(xrdISISIface(iface) + " passive")
}

func (XRDRouterDriver) ISISRemovePassiveInterface(iface string) [][]string {
	return xrdRows("no " + xrdISISIface(iface) + " passive")
}

// The router keeps a metric per family: planned for both, and from the node
// for the ones the interface is in.
func (XRDRouterDriver) ISISSetMetric(iface string, metric int) [][]string {
	return xrdRows(xrdISISMetricLines(iface, xrdISISFamilies, metric)...)
}

func (XRDRouterDriver) ISISRemoveMetric(iface string) [][]string {
	return xrdRows(xrdISISMetricLines(iface, xrdISISFamilies, 0)...)
}

func xrdISISMetricLines(iface string, families []string, metric int) []string {
	var lines []string
	for _, family := range families {
		line := xrdISISIface(iface) + " address-family " + family + " unicast metric"
		if metric > 0 {
			lines = append(lines, line+" "+strconv.Itoa(metric))
		} else {
			lines = append(lines, "no "+line)
		}
	}
	return lines
}

// Broadcast is the router's default and has no keyword of its own.
func (XRDRouterDriver) ISISSetNetworkType(iface, networkType string) [][]string {
	if networkType == "point-to-point" {
		return xrdRows(xrdISISIface(iface) + " point-to-point")
	}
	return xrdRows("no " + xrdISISIface(iface) + " point-to-point")
}

func (XRDRouterDriver) ISISRemoveNetworkType(iface string) [][]string {
	return xrdRows("no " + xrdISISIface(iface) + " point-to-point")
}

// Declined, see xrdDeclined: the router takes the line and its session
// never leaves the retry state.
func (XRDRouterDriver) ISISSetBFD(iface string) [][]string { return nil }

func (XRDRouterDriver) ISISRemoveBFD(iface string) [][]string {
	return xrdRows("no "+xrdISISIface(iface)+" bfd fast-detect ipv4", "no "+xrdISISIface(iface)+" bfd fast-detect ipv6")
}

// xrdLabPolicy is the policy a redistribution of the router's own routes
// goes through. The pod's network is a connected one like any other to the
// router: the policy leaves out what its management interface holds.
const xrdLabPolicy = "kubendt-lab"

func xrdLabPolicyBlock(cfg xrdConfig) string {
	var own []string
	a := cfg.addrs("eth0")
	for _, cidr := range a.all() {
		if p, ok := xrdParse(cidr); ok {
			own = append(own, p.Masked().String()+" le "+strconv.Itoa(p.Addr().BitLen()))
		}
	}
	if len(own) == 0 {
		return "route-policy " + xrdLabPolicy + "\n  pass\nend-policy"
	}
	return "route-policy " + xrdLabPolicy + "\n  if destination in (" + strings.Join(own, ", ") + ") then\n    drop\n  endif\n  pass\nend-policy"
}

// xrdRedistributeSource is the source as a redistribute line names it. The
// router has no kernel routes, and KubeNDT runs no OSPF or RIP on it.
func xrdRedistributeSource(cfg xrdConfig, action, source, into string) (string, error) {
	switch source {
	case "connected", "static":
		return source, nil
	case "isis":
		if into == "isis" {
			break
		}
		return "isis " + xrdISISLabel, nil
	case "bgp":
		if into == "bgp" {
			break
		}
		as := xrdBGPAS(cfg)
		switch {
		case as != "":
			return "bgp " + as, nil
		case cfg.lines == nil:
			return "bgp <as>", nil
		}
		return "", fmt.Errorf("%s: the router runs no BGP to redistribute", action)
	case "kernel":
		return "", fmt.Errorf("%s: XRd has no kernel routes, its static routes are redistributed as static", action)
	case "ospf", "rip":
		return "", fmt.Errorf("%s: KubeNDT runs no %s on XRd", action, strings.ToUpper(source))
	}
	return "", fmt.Errorf("%s: XRd cannot redistribute %s into %s", action, source, into)
}

func xrdOwnRoutes(source string) bool { return source == "connected" || source == "static" }

// The router keeps one redistribution per source and family, with the
// levels it goes into on the line: both when each was asked for.
func (XRDRouterDriver) ISISRedistribute(r capabilities.Redistribution, level string, v6 bool) [][]string {
	lines, _ := xrdISISRedistributeLines(xrdConfig{}, "isis_redistribute", r, level, v6, true)
	return xrdRows(lines...)
}

func (XRDRouterDriver) ISISRemoveRedistribute(source, level string, v6 bool) [][]string {
	lines, _ := xrdISISRedistributeLines(xrdConfig{}, "isis_remove_redistribute", capabilities.Redistribution{Source: source}, level, v6, false)
	return xrdRows(lines...)
}

// xrdISISLevels is the levels a line of the process names, as a set.
func xrdISISLevels(line string) (l1, l2 bool) {
	words := strings.Fields(line)
	switch {
	case slices.Contains(words, "level-1-2"):
		return true, true
	case slices.Contains(words, "level-1"):
		return true, false
	}
	return false, true
}

func xrdISISLevelWord(l1, l2 bool) string {
	switch {
	case l1 && l2:
		return "level-1-2"
	case l1:
		return "level-1"
	}
	return "level-2"
}

func xrdISISRedistributeLines(cfg xrdConfig, action string, r capabilities.Redistribution, level string, v6, add bool) ([]string, error) {
	family := xrdFamily(v6)
	source, err := xrdRedistributeSource(cfg, action, r.Source, "isis")
	if err != nil {
		// Planned with no router to read, the line as asked: the router's
		// own answer comes at the action's turn.
		if cfg.lines == nil {
			return []string{xrdOption(add, xrdISISFamily(family)+" redistribute "+r.Source, "")}, nil
		}
		return nil, err
	}
	base := xrdISISFamily(family) + " redistribute " + source
	l1, l2, metric := false, false, ""
	for _, held := range cfg.under(base) {
		l1, l2 = xrdISISLevels(held)
		if w := strings.Fields(held); slices.Contains(w, "metric") && slices.Index(w, "metric")+1 < len(w) {
			metric = w[slices.Index(w, "metric")+1]
		}
	}
	if cfg.has(base) {
		l2 = true
	}
	if level == "level-1" {
		l1 = add
	} else {
		l2 = add
	}
	if !l1 && !l2 {
		return []string{"no " + base}, nil
	}
	// One line holds both levels, so its metric is the last one given, and
	// taking a level out leaves the other with the one it had.
	if add {
		metric = ""
		if r.Metric != nil {
			metric = strconv.Itoa(*r.Metric)
		}
	}
	line := base + " " + xrdISISLevelWord(l1, l2)
	if metric != "" {
		line += " metric " + metric
	}
	if !xrdOwnRoutes(r.Source) {
		return []string{line}, nil
	}
	return []string{xrdLabPolicyBlock(cfg), line + " route-policy " + xrdLabPolicy}, nil
}

// xrdISISDefaultPolicy names the level a family's default route goes out at
// when it is not level 2 alone, which is where the router sends it by
// itself.
func xrdISISDefaultPolicy(v6 bool) string {
	return "kubendt-isis-default-" + xrdFamily(v6)
}

func (XRDRouterDriver) ISISOriginateDefault(level string, v6 bool) [][]string {
	return xrdRows(xrdISISDefaultLines(xrdConfig{}, level, v6, true)...)
}

func (XRDRouterDriver) ISISRemoveOriginateDefault(level string, v6 bool) [][]string {
	return xrdRows(xrdISISDefaultLines(xrdConfig{}, level, v6, false)...)
}

func xrdISISDefaultLines(cfg xrdConfig, level string, v6, add bool) []string {
	base := xrdISISFamily(xrdFamily(v6)) + " default-information originate"
	policy := xrdISISDefaultPolicy(v6)
	l1, l2 := false, false
	if cfg.has(base) {
		l2 = true
	}
	if cfg.has(base + " route-policy " + policy) {
		l1, l2 = xrdISISLevels(strings.Join(cfg.under("route-policy "+policy), " "))
	}
	if level == "level-1" {
		l1 = add
	} else {
		l2 = add
	}
	// The policy goes when the line stops naming it.
	var drop []string
	if cfg.has("route-policy " + policy) {
		drop = []string{"no route-policy " + policy}
	}
	switch {
	case !l1 && !l2:
		return append([]string{"no " + base}, drop...)
	case !l1:
		return append([]string{base}, drop...)
	}
	return []string{
		"route-policy " + policy + "\n  set level " + xrdISISLevelWord(l1, l2) + "\nend-policy",
		base + " route-policy " + policy,
	}
}

func (XRDRouterDriver) ISISSetOverloadBit() [][]string {
	return xrdRows(xrdISIS + " set-overload-bit")
}

func (XRDRouterDriver) ISISRemoveOverloadBit() [][]string {
	return xrdRows("no " + xrdISIS + " set-overload-bit")
}

func (XRDRouterDriver) ISISSetTimers(iface string, hello, multiplier int) [][]string {
	x := xrdISISIface(iface)
	return xrdRows(x+" hello-interval "+strconv.Itoa(hello), x+" hello-multiplier "+strconv.Itoa(multiplier))
}

func (XRDRouterDriver) ISISRemoveTimers(iface string) [][]string {
	x := xrdISISIface(iface)
	return xrdRows("no "+x+" hello-interval", "no "+x+" hello-multiplier")
}

// XR says text where the actions say plain.
func xrdISISKey(authType, key string) string {
	if authType == "md5" {
		return "hmac-md5 clear " + key
	}
	return "text clear " + key
}

func (XRDRouterDriver) ISISSetAuthentication(iface, authType, key string) [][]string {
	return xrdRows(xrdISISIface(iface) + " hello-password " + xrdISISKey(authType, key))
}

func (XRDRouterDriver) ISISRemoveAuthentication(iface string) [][]string {
	return xrdRows("no " + xrdISISIface(iface) + " hello-password")
}

func xrdISISLevelNumber(level string) string {
	if level == "level-1" {
		return "1"
	}
	return "2"
}

// The kernel routers sign their LSPs and not the packets that list them, so
// those are sent signed and taken as they come.
func (XRDRouterDriver) ISISSetAreaAuthentication(level, authType, key string) [][]string {
	return xrdRows(xrdISIS + " lsp-password " + xrdISISKey(authType, key) + " level " + xrdISISLevelNumber(level) + " snp send-only")
}

func (XRDRouterDriver) ISISRemoveAreaAuthentication(level string) [][]string {
	return xrdRows("no " + xrdISIS + " lsp-password level " + xrdISISLevelNumber(level))
}

// xrdISISFromConfig builds the IS-IS actions whose lines depend on what the
// router holds.
func xrdISISFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	switch a.Type {
	case "isis_remove_router":
		// The router that computes paths draws its map from IS-IS.
		if len(cfg.under(xrdPCE)) > 0 {
			return nil, fmt.Errorf("%s: the router computes paths from IS-IS, pce_remove_server first", a.Type)
		}
		// What the process's lines named outside it goes with it.
		lines := []string{"no " + xrdISIS}
		if len(cfg.under(xrdSRBlock)) > 0 {
			lines = append(lines, "no "+xrdSRBlock)
		}
		for _, v6 := range []bool{false, true} {
			if policy := "route-policy " + xrdISISDefaultPolicy(v6); cfg.has(policy) {
				lines = append(lines, "no "+policy)
			}
		}
		return xrdRows(lines...), nil
	case "isis_set_router":
		lines := []string{}
		for _, held := range cfg.under(xrdISIS + " net") {
			if held != a.NET {
				lines = append(lines, "no "+xrdISIS+" net "+held)
			}
		}
		return xrdRows(append(lines, xrdISISProcess(a.NET, a.Level)...)...), nil
	case "isis_set_metric", "isis_remove_metric":
		var families []string
		for _, family := range xrdISISFamilies {
			if cfg.has(xrdISISIface(a.Iface) + " address-family " + family + " unicast") {
				families = append(families, family)
			}
		}
		if len(families) == 0 {
			if a.Type == "isis_remove_metric" {
				return [][]string{}, nil
			}
			return nil, fmt.Errorf("%s: %s is not in IS-IS", a.Type, a.Iface)
		}
		metric := 0
		if a.Type == "isis_set_metric" {
			metric = a.Cost
		}
		return xrdRows(xrdISISMetricLines(a.Iface, families, metric)...), nil
	case "isis_redistribute", "isis_remove_redistribute":
		r := capabilities.Redistribution{Source: a.Redistribute}
		if a.Type == "isis_redistribute" && a.Metric != nil {
			r.Metric = a.Metric
		}
		lines, err := xrdISISRedistributeLines(cfg, a.Type, r, a.Level, a.Family == "6", a.Type == "isis_redistribute")
		if err != nil {
			return nil, err
		}
		return xrdRowsOrNone(lines), nil
	case "isis_originate_default", "isis_remove_originate_default":
		return xrdRowsOrNone(xrdISISDefaultLines(cfg, a.Level, a.Family == "6", a.Type == "isis_originate_default")), nil
	}
	return nil, fmt.Errorf("%s does not read the router", a.Type)
}

// xrdRowsOrNone is the rows of some lines, and no row rather than nil when
// there is nothing to send: the node already holds what was asked.
func xrdRowsOrNone(lines []string) [][]string {
	if rows := xrdRows(lines...); rows != nil {
		return rows
	}
	return [][]string{}
}

// ─── Read ────────────────────────────────────────────────────────────────────

// xrdISISNeighborRows reads `show isis neighbors`: a row per adjacency, the
// neighbour by its name.
func xrdISISNeighborRows(shown string) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, line := range strings.Split(shown, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] == "System" || !strings.Contains("Up Init Down Failed", f[3]) {
			continue
		}
		// The level as the kernel routers' read gives it, 3 for both.
		level := map[string]string{"L1": "1", "L2": "2", "L1L2": "3"}[f[5]]
		if level == "" {
			level = f[5]
		}
		rows = append(rows, map[string]string{
			"neighbor": f[0], "interface": xrdPodIface(f[1]), "level": level, "state": f[3], "hold_time": f[4] + "s",
		})
	}
	return rows
}

func (XRDRouterDriver) ISISNeighbors(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show isis neighbors")
	if err != nil {
		return nil, err
	}
	return xrdISISNeighborRows(out), nil
}
