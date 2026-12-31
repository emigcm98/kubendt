package helpers

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"kubendt/actions"
	"kubendt/applog"
	"kubendt/capabilities"
	"kubendt/executor"
	"kubendt/kubeclient"
	"kubendt/types"
)

// What the kernel takes from an interface that goes down, by the state of
// the action that put it there, in the order it is put back: a route needs
// its gateway's network, which comes with an address.
var droppedWithLink = map[string]int{
	"address":         0,
	"subinterface":    0,
	"loopback":        0,
	"static_neighbor": 1,
	"default_route":   2,
	"static_route":    2,
}

// RestoresInterface says whether a planned action is a link_up that
// RestoreInterface follows: one that will run in the pod. A guest brings its
// interface up in its own commit and keeps what was on it.
func RestoresInterface(p PlannedAction) bool {
	return p.Action.Type == "link_up" && p.Skip == "" && p.Err == nil && !p.Declared && p.Executor == executor.DefaultExecutorName
}

// restoreScript puts each address back on its own, so one refusal does not
// stop the rest and names itself on stdout. An address is usable at once
// where the pod's ip can say so, as when Meshnet put it.
func restoreScript(items []setItem) string {
	parts := make([]string, len(items))
	for i, it := range items {
		set := "ip addr replace " + it.Addr + " dev " + it.Name
		parts[i] = set + " nodad 2>/dev/null || " + set + " 2>/dev/null || echo FAIL " + it.key()
	}
	return strings.Join(parts, "; ")
}

// RestoreInterface puts back what the kernel dropped from an interface when
// it went down: its IPv6 addresses and those of its VLAN subinterfaces, its
// static neighbours and the routes through it. Run right after a link_up,
// with the pod's history as the request leaves it. What is still on the
// interface, a qdisc or a bridge port, is left alone, and so is a guest VM,
// which keeps its own configuration. Nothing leaves the history: what
// cannot be put back is a warning.
func RestoreInterface(namespace, podName string, driver any, iface string, ops []PersistedDriverOperation) []types.Warning {
	var warnings []types.Warning
	warn := func(kind, detail string) {
		applog.Warnf("Restore of %s/%s %s: %s", namespace, podName, iface, detail)
		warnings = append(warnings, types.Warning{Node: podName, Kind: kind, Detail: detail})
	}
	first, extra, known := declaredAddresses(namespace, podName, iface)
	todo, acts, ids := restoreOf(ops, iface, first, extra, known)

	// The topology's own addresses first, so a replace_ip of the history
	// finds them as it did.
	if len(todo) > 0 {
		stdout, stderr, err := execWhenRunning(namespace, podName, []string{"sh", "-c", restoreScript(todo)})
		failed := parseSetFailures(stdout)
		for _, it := range todo {
			if err != nil || failed[it.key()] {
				warn("link_address_not_set", strings.TrimSpace(fmt.Sprintf("could not put %s back on %s after link_up %s", it.Addr, it.Name, strings.TrimSpace(stderr))))
			}
		}
	}
	restored := 0
	if len(acts) > 0 {
		plans := PlanActions(namespace, podName, driver, nil, acts)
		for i := range plans {
			if plans[i].Err == nil && executor.BatchableExecutors[plans[i].Executor] {
				plans[i].Skip = "guest keeps its own config"
			}
		}
		outcomes, _ := RunPlannedActions(namespace, podName, plans, RunOptions{})
		for i, o := range outcomes {
			switch {
			case plans[i].Skip != "":
			case o.Err != nil:
				warn("interface_not_restored", fmt.Sprintf("%s of the history (id %d) was not put back after link_up %s: %v", plans[i].Action.Type, ids[i], iface, o.Err))
			default:
				restored++
			}
		}
	}
	applog.Infof("Restore of %s/%s %s after link_up: %d address(es) of the topology, %d operation(s) of the history, %d warning(s)", namespace, podName, iface, len(todo), restored, len(warnings))
	return warnings
}

// restoreOf settles what goes back on an interface: the IPv6 addresses its
// link declares, first and extra, less those the history removed, and not
// the first when a replace_ip took its place; then the rows of the history
// the kernel dropped, on the interface or its VLAN children, addresses
// before neighbours before routes, each kind in the order it was applied.
// An IPv4 address stays through a down, so only the history's are sent again.
// known is false when the topology could not be read: the routes that name
// no device are then all sent again, which changes nothing where they are.
func restoreOf(ops []PersistedDriverOperation, iface, first string, extra []string, known bool) (todo []setItem, acts []types.ActionEntry, ids []int64) {
	onIface := func(name string) bool { return name == iface || strings.HasPrefix(name, iface+".") }
	removed := addressesRemovedBy(ops)
	replaced := false
	for _, op := range ops {
		if a := opAction(op); a.Type == "replace_ip" && a.Iface == iface {
			replaced = true
		}
	}
	if first != "" && capabilities.IsIPv6(first) && !replaced && !removed[iface+" "+first] {
		todo = append(todo, setItem{Name: iface, Addr: first})
	}
	for _, addr := range extra {
		if capabilities.IsIPv6(addr) && !removed[iface+" "+addr] {
			todo = append(todo, setItem{Name: iface, Addr: addr})
		}
	}

	networks := prefixesOf(append([]string{first}, extra...))
	type row struct {
		action types.ActionEntry
		id     int64
		order  int
	}
	var rows []row
	for _, op := range ops {
		action := opAction(op)
		d, ok := actions.Lookup(action.Type)
		if !ok || d.Clears || !ResolveActionFlags(action).Persist {
			continue
		}
		order, dropped := droppedWithLink[d.State]
		if !dropped {
			continue
		}
		if order < 2 {
			// A subinterface row names its parent: it is this interface's
			// child, or the interface itself.
			if !onIface(action.Iface) && (d.State != "subinterface" || fmt.Sprintf("%s.%d", action.Iface, action.VLAN) != iface) {
				continue
			}
			networks = append(networks, prefixesOf([]string{action.CIDR})...)
		}
		rows = append(rows, row{action, op.ID, order})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].order < rows[j].order })
	for _, r := range rows {
		if r.order == 2 && !routeThrough(r.action, onIface, networks, known) {
			continue
		}
		acts = append(acts, r.action)
		ids = append(ids, r.id)
	}
	return todo, acts, ids
}

// routeThrough says whether a route of the history leaves by the interface:
// it names it as its device, or its gateway is inside one of its networks.
// An interface with no network carries no such route; with the topology
// unread the answer is yes.
func routeThrough(action types.ActionEntry, onIface func(string) bool, networks []netip.Prefix, known bool) bool {
	if action.Device != "" {
		return onIface(action.Device)
	}
	gw, err := netip.ParseAddr(action.Gateway)
	if err != nil || !known {
		return true
	}
	for _, n := range networks {
		if n.Contains(gw) {
			return true
		}
	}
	return false
}

// prefixesOf are the networks of the given addresses, skipping what does not
// parse.
func prefixesOf(cidrs []string) []netip.Prefix {
	var out []netip.Prefix
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// declaredAddresses are the addresses the topology declares on one end of a
// link: the first, which Meshnet wires, and the rest. known is false when
// the links could not be read; an interface that is no link's end has none.
func declaredAddresses(namespace, podName, iface string) (first string, extra []string, known bool) {
	return DeclaredAddresses(namespace)(podName, iface)
}

// DeclaredAddresses reads the links of a namespace once and answers, for an
// interface of a pod, the addresses its link gives it. Not known when the
// links could not be read.
func DeclaredAddresses(namespace string) func(podName, iface string) (first string, extra []string, known bool) {
	if kubeclient.DynamicClient == nil {
		return func(string, string) (string, []string, bool) { return "", nil, false }
	}
	links, err := BuildLinksFromTopologyCRDs(namespace)
	if err != nil {
		applog.Warnf("The links of %s could not be read: %v", namespace, err)
		return func(string, string) (string, []string, bool) { return "", nil, false }
	}
	attrs, err := LoadLinkAttributes(namespace)
	if err != nil {
		applog.Warnf("The link attributes of %s could not be loaded, only the first address of each end is known: %v", namespace, err)
		attrs = map[string]LinkAttrs{}
	}
	return func(podName, iface string) (string, []string, bool) {
		for _, l := range links {
			la, ok := attrs[l.Node+"/"+l.LocalIntf]
			if !ok {
				la = attrs[l.PeerNode+"/"+l.PeerIntf].swapped()
			}
			switch {
			case l.Node == podName && l.LocalIntf == iface:
				return l.LocalIP.First(), la.LocalAddrs, true
			case l.PeerNode == podName && l.PeerIntf == iface:
				return l.PeerIP.First(), la.PeerAddrs, true
			}
		}
		return "", nil, true
	}
}
