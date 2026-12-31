package helpers_test

import (
	"slices"
	"sort"
	"testing"

	"kubendt/actions"
	drivers_base "kubendt/drivers"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/helpers"
)

// What a setter writes and nothing takes back alone: it is replaced. A new
// action joins this list on purpose or gets an undo.
var replacedNotUndone = []string{
	"controller_apply_config", "firewall_set_policy", "load_program", "set_datapath_id", "set_fail_mode",
	"set_mac", "stp_set_bridge_priority", "stp_set_port", "table_set_default",
}

// Every action that writes a state is taken back by one the registry finds:
// it validates, names the same piece of state, and the driver that takes the
// action takes its undo and plans it.
func TestEverySetterHasItsUndo(t *testing.T) {
	registerDrivers.Do(drivers_base.RegisterAllDrivers)
	without := map[string]bool{}
	for _, name := range drivers_registry.ValidDrivers() {
		drv, err := drivers_registry.NewByName(name)
		if err != nil {
			t.Fatal(err)
		}
		for actionType, sample := range helpers.SamplesFor(drv) {
			d, ok := actions.Lookup(actionType)
			if !ok || d.State == "" || d.Clears || !d.Supports(drv) {
				continue
			}
			u, ok := d.UndoOf(sample)
			if !ok {
				without[actionType] = true
				if d.UndoType() != "" {
					t.Errorf("%s on %s: listed as undone by %s, and its sample is not", actionType, name, d.UndoType())
				}
				continue
			}
			undo, _ := actions.Lookup(u.Type)
			if u.Type != d.UndoType() {
				t.Errorf("%s on %s: undone by %s, listed as %q", actionType, name, u.Type, d.UndoType())
			}
			if err := undo.Validate(u); err != nil {
				t.Errorf("%s on %s: its undo %+v is refused: %v", actionType, name, u, err)
			}
			if undo.StateKey(u) != d.StateKey(sample) {
				t.Errorf("%s on %s: its undo names %q, not %q", actionType, name, undo.StateKey(u), d.StateKey(sample))
			}
			if !undo.Supports(drv) {
				t.Errorf("%s on %s: the driver does not take %s", actionType, name, u.Type)
				continue
			}
			if helpers.PlansOffline(drv) {
				// A plan may be empty with no pod to read: XRd clears its resolver line by line.
				if _, _, err := helpers.ResolveDriverExecutionPlanForPod("", "", drv, u); err != nil {
					t.Errorf("%s on %s: %s does not plan: %v", actionType, name, u.Type, err)
				}
			}
		}
	}
	got := make([]string, 0, len(without))
	for a := range without {
		got = append(got, a)
	}
	sort.Strings(got)
	if !slices.Equal(got, replacedNotUndone) {
		t.Errorf("setters with no undo: %v, want %v", got, replacedNotUndone)
	}
}
