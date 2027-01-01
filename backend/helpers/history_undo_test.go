package helpers_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/helpers"
	"kubendt/types"
)

// A history as a pod of the driver would hold it after these actions, and
// the id of each row by its action type and a word of it.
func historyOf(t *testing.T, driver any, pod string, links func(pod, iface string) (string, []string, bool), acts ...types.ActionEntry) []helpers.PersistedDriverOperation {
	t.Helper()
	h := helpers.DryHistory("lab", pod, nil, driver).WithLinks(links)
	for _, a := range acts {
		h.Save(helpers.HistoryDriverType(driver), a)
	}
	return h.Operations()
}

func rowID(t *testing.T, ops []helpers.PersistedDriverOperation, actionType, word string) int64 {
	t.Helper()
	for _, op := range ops {
		if op.ActionType == actionType && strings.Contains(op.Action.Iface+" "+op.Action.CIDR+" "+op.Action.Gateway+" "+op.Action.Neighbor, word) {
			return op.ID
		}
	}
	t.Fatalf("no row %s %s in %d rows", actionType, word, len(ops))
	return 0
}

// The link gives eth1 an address of its own, and nothing to any other.
func ask(pod string, id int64) helpers.RowAsk {
	return helpers.RowAsk{RowRef: helpers.RowRef{Pod: pod, ID: id}}
}

func linkOnEth1(_, iface string) (string, []string, bool) {
	if iface == "eth1" {
		return "10.0.0.1/24", nil, true
	}
	return "", nil, true
}

func TestPlanUndo(t *testing.T) {
	registerDrivers.Do(drivers_base.RegisterAllDrivers)
	frr, err := drivers_registry.NewByName("FRRRouterDriver")
	if err != nil {
		t.Fatal(err)
	}
	driverOf := func(string) (any, error) { return frr, nil }
	ops := historyOf(t, frr, "r1-0", linkOnEth1,
		types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.5.1/24"},
		types.ActionEntry{Type: "set_ip", Iface: "eth2", CIDR: "10.0.6.1/24"},
		types.ActionEntry{Type: "ospf_add_network", CIDR: "10.0.5.0/24", OSPFArea: "0"},
		types.ActionEntry{Type: "ospf_add_network", CIDR: "10.0.6.0/24", OSPFArea: "0"},
		types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0001.00"},
		types.ActionEntry{Type: "isis_add_interface", Iface: "eth1"},
		types.ActionEntry{Type: "isis_add_interface", Iface: "eth2"},
		types.ActionEntry{Type: "isis_set_metric", Iface: "eth2", Cost: 20},
		types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.254"},
		types.ActionEntry{Type: "set_mac", Iface: "eth2", MAC: "02:00:00:00:00:02"},
		types.ActionEntry{Type: "custom", Command: json.RawMessage(`"true"`)},
	)
	id := func(actionType, word string) int64 { return rowID(t, ops, actionType, word) }
	plan := func(ids ...int64) helpers.UndoPlan {
		t.Helper()
		rows := make([]helpers.RowAsk, len(ids))
		for i, id := range ids {
			rows[i] = ask("r1-0", id)
		}
		p, err := helpers.PlanUndoOf("lab", ops, rows, driverOf, linkOnEth1)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	undos := func(p helpers.UndoPlan) []string {
		var out []string
		for _, target := range p.Configure {
			for _, a := range target.Actions {
				out = append(out, target.Pod+" "+a.Type+" "+a.Iface+a.CIDR)
			}
		}
		return out
	}

	// One of two addresses, and one of two networks: each goes alone.
	p := plan(id("set_ip", "10.0.5.1/24"), id("ospf_add_network", "10.0.6.0/24"))
	if got, want := undos(p), []string{"r1-0 ospf_remove_network 10.0.6.0/24", "r1-0 remove_ip eth110.0.5.1/24"}; !slices.Equal(got, want) {
		t.Errorf("two rows that go alone: %v, want %v", got, want)
	}
	if len(p.Takes) != 0 || len(p.Forget) != 0 || len(p.Restart) != 0 {
		t.Errorf("nothing else leaves and nothing restarts: %+v", p)
	}
	for _, row := range p.Rows {
		if row.Undo == nil || len(row.Commands) == 0 || row.UndoStays || row.Restart {
			t.Errorf("a row with its undo and its commands: %+v", row)
		}
	}

	// The process takes what hangs from it, told as taken.
	p = plan(id("isis_set_router", ""))
	if got := undos(p); !slices.Equal(got, []string{"r1-0 isis_remove_router "}) {
		t.Errorf("the process alone is sent: %v", got)
	}
	var taken []string
	for _, row := range p.Takes {
		taken = append(taken, row.Action)
		if row.By != id("isis_set_router", "") {
			t.Errorf("taken by the process: %+v", row)
		}
	}
	if want := []string{"isis_add_interface", "isis_add_interface", "isis_set_metric"}; !slices.Equal(taken, want) {
		t.Errorf("what leaves with the process: %v, want %v", taken, want)
	}

	// An interface asked with its process goes with it and has no undo of
	// its own: a node may refuse a process left with no interface.
	with := func(p helpers.UndoPlan) map[int64]int64 {
		out := map[int64]int64{}
		for _, row := range p.Rows {
			if row.With != 0 {
				out[row.ID] = row.With
			}
			if row.With != 0 && (row.Undo != nil || row.Restart) {
				t.Errorf("a row that goes with another has nothing of its own: %+v", row)
			}
		}
		return out
	}
	router, eth2, metric := id("isis_set_router", ""), id("isis_add_interface", "eth2"), id("isis_set_metric", "eth2")
	p = plan(router, eth2)
	if got := undos(p); !slices.Equal(got, []string{"r1-0 isis_remove_router "}) || with(p)[eth2] != router || len(p.Rows) != 2 {
		t.Errorf("the process alone is sent for both: %v, %v", got, with(p))
	}
	if len(p.Takes) != 2 {
		t.Errorf("what nobody asked for is still told as taken: %+v", p.Takes)
	}
	// So does a metric asked with its interface, and all three with the process.
	p = plan(eth2, metric)
	if got := undos(p); !slices.Equal(got, []string{"r1-0 isis_remove_interface eth2"}) || with(p)[metric] != eth2 {
		t.Errorf("a metric and its interface: %v, %v", got, with(p))
	}
	p = plan(metric, eth2, router)
	if got := undos(p); !slices.Equal(got, []string{"r1-0 isis_remove_router "}) || with(p)[metric] != router || with(p)[eth2] != router {
		t.Errorf("the three of them: %v, %v", got, with(p))
	}
	// Two rows that hang from nothing of each other keep their own, last first.
	p = plan(id("isis_add_interface", "eth1"), eth2)
	if got, want := undos(p), []string{"r1-0 isis_remove_interface eth2", "r1-0 isis_remove_interface eth1"}; !slices.Equal(got, want) || len(with(p)) != 0 {
		t.Errorf("two interfaces: %v, want %v", got, want)
	}

	// A default route removed leaves its undo as a row.
	p = plan(id("set_default_route", ""))
	if len(p.Rows) != 1 || !p.Rows[0].UndoStays || p.Rows[0].Undo == nil || p.Rows[0].Undo.Type != "remove_default_route" {
		t.Errorf("a default route: %+v", p.Rows)
	}

	// What nothing undoes is forgotten and its pod made again.
	p = plan(id("set_mac", "eth2"), id("custom", ""), id("ospf_add_network", "10.0.5.0/24"))
	if got := undos(p); !slices.Equal(got, []string{"r1-0 ospf_remove_network 10.0.5.0/24"}) {
		t.Errorf("the one with an undo is still sent: %v", got)
	}
	forget := []helpers.RowRef{{Pod: "r1-0", ID: id("set_mac", "eth2")}, {Pod: "r1-0", ID: id("custom", "")}}
	slices.SortFunc(forget, func(a, b helpers.RowRef) int { return int(a.ID - b.ID) })
	if !slices.Equal(p.Forget, forget) || !slices.Equal(p.Restart, []string{"r1-0"}) {
		t.Errorf("forget %v and restart %v, want %v and r1-0", p.Forget, p.Restart, forget)
	}
	for _, row := range p.Rows {
		if (row.Action == "set_mac" || row.Action == "custom") && (!row.Restart || row.Reason == "" || row.Undo != nil) {
			t.Errorf("a row nothing undoes: %+v", row)
		}
	}

	// Asked to go by a restart, a row with an undo is forgotten with what
	// stands on it, and nothing is sent for it.
	rows := []helpers.RowAsk{ask("r1-0", id("isis_set_router", "")), ask("r1-0", id("ospf_add_network", "10.0.6.0/24"))}
	rows[0].Restart = true
	p, err = helpers.PlanUndoOf("lab", ops, rows, driverOf, linkOnEth1)
	if err != nil {
		t.Fatal(err)
	}
	if got := undos(p); !slices.Equal(got, []string{"r1-0 ospf_remove_network 10.0.6.0/24"}) {
		t.Errorf("only the other row is undone: %v", got)
	}
	forget = []helpers.RowRef{{Pod: "r1-0", ID: id("isis_set_router", "")}, {Pod: "r1-0", ID: id("isis_add_interface", "eth1")}, {Pod: "r1-0", ID: id("isis_add_interface", "eth2")}, {Pod: "r1-0", ID: id("isis_set_metric", "eth2")}}
	slices.SortFunc(forget, func(a, b helpers.RowRef) int { return int(a.ID - b.ID) })
	if !slices.Equal(p.Forget, forget) || !slices.Equal(p.Restart, []string{"r1-0"}) || len(p.Takes) != 3 {
		t.Errorf("forget %v, restart %v and takes %v, want %v, r1-0 and the three rows of IS-IS", p.Forget, p.Restart, p.Takes, forget)
	}
	for _, row := range p.Rows {
		if row.Action == "isis_set_router" && (!row.Restart || !strings.Contains(row.Reason, "isis_remove_router") || row.Undo != nil) {
			t.Errorf("a row asked to go by a restart: %+v", row)
		}
	}

	for name, rows := range map[string][]helpers.RowAsk{
		"an id that is none":         {ask("r1-0", 1), ask("r1-0", id("set_mac", "eth2"))},
		"a row asked of another pod": {ask("r2-0", id("set_mac", "eth2"))},
	} {
		if _, err := helpers.PlanUndoOf("lab", ops, rows, driverOf, linkOnEth1); err == nil || !strings.Contains(err.Error(), "no such row in the history of lab: ") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Two pods may hold rows with one id, as histories written before the ids
// were the backend's alone: each row is its pod's, and only the one asked goes.
func TestPlanUndoWithAnIDTwoPodsHold(t *testing.T) {
	registerDrivers.Do(drivers_base.RegisterAllDrivers)
	frr, _ := drivers_registry.NewByName("FRRRouterDriver")
	driverOf := func(string) (any, error) { return frr, nil }
	none := func(string, string) (string, []string, bool) { return "", nil, true }
	a := historyOf(t, frr, "r1-0", none, types.ActionEntry{Type: "ospf_add_network", CIDR: "10.0.1.0/24", OSPFArea: "0"})
	b := historyOf(t, frr, "r2-0", none, types.ActionEntry{Type: "ospf_add_network", CIDR: "10.0.2.0/24", OSPFArea: "0"})
	b[0].ID = a[0].ID
	p, err := helpers.PlanUndoOf("lab", append(a, b...), []helpers.RowAsk{ask("r2-0", a[0].ID)}, driverOf, none)
	if err != nil || len(p.Configure) != 1 || p.Configure[0].Pod != "r2-0" || p.Configure[0].Actions[0].CIDR != "10.0.2.0/24" || len(p.Takes) != 0 {
		t.Errorf("the row of the pod asked, and no other: %+v %v", p, err)
	}
}

// A row of the history says by itself how it goes.
func TestRowRemoval(t *testing.T) {
	registerDrivers.Do(drivers_base.RegisterAllDrivers)
	frr, _ := drivers_registry.NewByName("FRRRouterDriver")
	ops := historyOf(t, frr, "r1-0", linkOnEth1,
		types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.5.1/24"},
		types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.1/24"},
		types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0001.00"},
		types.ActionEntry{Type: "isis_add_interface", Iface: "eth1"},
		types.ActionEntry{Type: "set_mac", Iface: "eth2", MAC: "02:00:00:00:00:02"},
	)
	h := helpers.DryHistory("lab", "r1-0", ops, frr).WithLinks(linkOnEth1)
	removal := func(actionType string) helpers.RowRemoval {
		return h.Removal(frr, helpers.HistoryDriverType(frr), ops[slices.IndexFunc(ops, func(op helpers.PersistedDriverOperation) bool { return op.ActionType == actionType })])
	}
	if r := removal("set_ip"); r.Undo == nil || r.Undo.Type != "remove_ip" || len(r.Takes) != 0 || r.UndoStays {
		t.Errorf("an address an action put: %+v", r)
	}
	if r := removal("isis_set_router"); r.Undo == nil || !reflect.DeepEqual(r.Takes, []int64{rowID(t, ops, "isis_add_interface", "eth1")}) {
		t.Errorf("a process: %+v", r)
	}
	// The link's address taken off, and a MAC: nothing undoes either.
	for _, actionType := range []string{"remove_ip", "set_mac"} {
		if r := removal(actionType); r.Undo != nil || len(r.Takes) != 0 {
			t.Errorf("%s: %+v", actionType, r)
		}
	}
	if len(h.Operations()) != len(ops) {
		t.Errorf("asking changes nothing: %d rows, were %d", len(h.Operations()), len(ops))
	}
}
