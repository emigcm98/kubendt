// Package actions is the one declaration of every configuration action: its
// type, label, parameters and the capability method that builds its commands.
// Dispatch, validation and GET /drivers derive from it, so an action is added
// in one place and a driver supports it by implementing the interface.
package actions

import (
	"fmt"
	"reflect"
	"sort"
	"sync"

	"kubendt/types"
)

// Capability groups the actions behind one interface. The ID is what
// GET /drivers shows and what an error names when a driver lacks it.
type Capability struct {
	ID          string
	Family      CapabilityFamily
	Label       string
	Description string
}

// Action declares one action of the capability interface C. Run gets the
// driver already asserted to C and the action as the API received it.
type Action[C any] struct {
	Type   string
	Label  string
	Params []Param
	// Executor pins the executor for actions that run in the pod's netns
	// whatever the driver. Empty leaves the choice to the driver.
	Executor string
	// ExecutorFromRequest lets the request pick the executor in its
	// `executor` field, checked against the registered ones.
	ExecutorFromRequest bool
	// Repeatable actions are never skipped as already applied: the user
	// asked for the command to run, not for a state.
	Repeatable bool
	// AllowProtectedIface lets the action name eth0, the pod's cluster
	// interface. The SNAT toggles and a firewall rule do.
	AllowProtectedIface bool
	// State names what the action sets or clears on the node (an address,
	// the default route, the link state of an interface), so the history
	// keeps the last word on each piece of state instead of stacking a set,
	// its undo and a set again. Key tells two pieces of the same state
	// apart; nil when a node has one. An action without a State is
	// independent of the others.
	State string
	Key   func(a types.ActionEntry) string
	// Clears marks the side of a pair that undoes the state.
	Clears bool
	// UndoPersists keeps a clearing action in the history, for state the
	// platform or the cluster would put back on their own: an address the
	// link declares, the cluster's default route, an interface that comes
	// up by itself. Otherwise an undo and the action it undoes cancel each
	// other and neither is kept, since nothing would put the state back.
	UndoPersists bool
	// ClearsAlso names the states this action takes down with its own: on
	// its own key when it has one (an interface leaving IS-IS takes its
	// passive flag and metric), on every key when it has none (stopping a
	// routing process removes its neighbours and what it announced).
	ClearsAlso []string
	// RemovesIface marks an action that deletes the interface its key names.
	// The history forgets the interface as it does one a removed link took:
	// replaying an action on it would fail on a node that no longer has it.
	RemovesIface bool
	// Accumulates marks an action that adds to what an earlier one on its
	// state and key left, where the others replace it: an interface that is
	// already there gains the new address. The history keeps every row, the
	// first in its place, ahead of what was configured on the interface since.
	Accumulates bool
	// KeepsPlace marks an action other rows are built on: a routing process,
	// a neighbour its policy hangs from. Sent again with other values, its row
	// stays where the first was instead of going to the end, so a replay
	// still makes it before what needs it.
	KeepsPlace bool
	// BridgePort marks a state an interface holds as a port of a bridge, its
	// VLANs or its spanning tree cost: the node loses it when the interface
	// leaves the bridge or the bridge goes, and the history with it.
	BridgePort bool
	// LeavesBridge marks an action that takes the interface it names out of
	// the bridge it names: the lists of that bridge's rows lose it, and what
	// it held as a port goes.
	LeavesBridge bool
	// Undo builds the action that takes this one back when its own fields
	// under the type that clears its state do not say it: a default route's
	// family is in its gateway. Nil leaves it to UndoOf.
	Undo func(a types.ActionEntry) types.ActionEntry
	Run  func(c C, a types.ActionEntry) ([][]string, error)
}

// Descriptor is a registered action, usable without knowing C.
type Descriptor struct {
	Type                string
	Label               string
	Capability          string
	Params              []Param
	Executor            string
	ExecutorFromRequest bool
	Repeatable          bool
	AllowProtectedIface bool
	State               string
	Key                 func(a types.ActionEntry) string
	Clears              bool
	UndoPersists        bool
	ClearsAlso          []string
	RemovesIface        bool
	Accumulates         bool
	KeepsPlace          bool
	BridgePort          bool
	LeavesBridge        bool
	// Universal actions are declared against any driver: they match every
	// driver and a pod without one.
	Universal bool
	supports  func(driver any) bool
	run       func(driver any, a types.ActionEntry) ([][]string, error)
	undo      func(a types.ActionEntry) types.ActionEntry
}

// StateKey is the key of the state a sets or clears, "" when the state is
// one per node or the action has none.
func (d *Descriptor) StateKey(a types.ActionEntry) string {
	if d.Key == nil {
		return ""
	}
	return d.Key(a)
}

// CapabilityActions is a capability with the actions it declares and, for
// one driver, the inspections it offers of it.
type CapabilityActions struct {
	Capability
	Actions     []*Descriptor
	Inspections []*InspectionDescriptor
}

type registered struct {
	CapabilityActions
	supports func(driver any) bool
}

var (
	mu           sync.RWMutex
	byType       = map[string]*Descriptor{}
	capabilities []*registered
)

// Decliner is implemented by a driver built on another one, which carries a
// capability's methods with it and does not offer the capability: its node
// does that another way, or not at all.
type Decliner interface {
	Declines(capability string) bool
}

func declines(driver any, capability string) bool {
	d, ok := driver.(Decliner)
	return ok && d.Declines(capability)
}

// As is the driver as a capability's interface, when it offers the
// capability: one built on another carries the methods of what it declines.
func As[T any](driver any, capability string) (T, bool) {
	c, ok := driver.(T)
	if !ok || declines(driver, capability) {
		var none T
		return none, false
	}
	return c, true
}

// ActionDecliner is implemented by a driver that offers a capability short
// of an action or two its node has no way to do. It answers why for one of
// those, which a request for it is told, and "" for any other.
type ActionDecliner interface {
	DeclinesAction(actionType string) string
}

func declinedAction(driver any, actionType string) string {
	if d, ok := driver.(ActionDecliner); ok {
		return d.DeclinesAction(actionType)
	}
	return ""
}

// Register declares the actions of one capability. It panics on an action
// type registered twice or a param that is not a field of ActionEntry, so a
// bad declaration fails at startup and in every test, not on a request.
func Register[C any](capability Capability, acts ...Action[C]) {
	mu.Lock()
	defer mu.Unlock()
	universal := isUniversal[C]()
	supports := func(driver any) bool {
		if universal {
			return true
		}
		if declines(driver, capability.ID) {
			return false
		}
		_, ok := driver.(C)
		return ok
	}
	entry := &registered{CapabilityActions: CapabilityActions{Capability: capability}, supports: supports}
	for _, act := range acts {
		if _, dup := byType[act.Type]; dup {
			panic(fmt.Sprintf("actions: %q is registered twice", act.Type))
		}
		for _, p := range act.Params {
			if !hasField(p.Name) {
				panic(fmt.Sprintf("actions: %s declares param %q, which is not a field of ActionEntry", act.Type, p.Name))
			}
			if why := p.misdeclared(); why != "" {
				panic(fmt.Sprintf("actions: %s declares param %q with %s", act.Type, p.Name, why))
			}
		}
		if (act.Clears || act.UndoPersists) && act.State == "" {
			panic(fmt.Sprintf("actions: %s clears a state it does not name", act.Type))
		}
		if act.RemovesIface && act.Key == nil {
			panic(fmt.Sprintf("actions: %s removes an interface its key does not name", act.Type))
		}
		if act.Accumulates && (act.State == "" || act.Clears) {
			panic(fmt.Sprintf("actions: %s accumulates on a state it does not write", act.Type))
		}
		if act.KeepsPlace && (act.State == "" || act.Clears || act.Accumulates) {
			panic(fmt.Sprintf("actions: %s keeps the place of a state it does not replace", act.Type))
		}
		if act.UndoPersists && !act.Clears {
			panic(fmt.Sprintf("actions: %s is not an undo, UndoPersists means nothing on it", act.Type))
		}
		if act.Undo != nil && (act.State == "" || act.Clears) {
			panic(fmt.Sprintf("actions: %s builds the undo of a state it does not write", act.Type))
		}
		if (act.BridgePort || act.LeavesBridge) && !declares(act.Params, "iface") || act.LeavesBridge && !declares(act.Params, "bridge") {
			panic(fmt.Sprintf("actions: %s is about a port of a bridge and does not name it", act.Type))
		}
		run := act.Run
		actionType := act.Type
		d := &Descriptor{
			Type:                act.Type,
			Label:               act.Label,
			Capability:          capability.ID,
			Params:              act.Params,
			Executor:            act.Executor,
			ExecutorFromRequest: act.ExecutorFromRequest,
			Repeatable:          act.Repeatable,
			AllowProtectedIface: act.AllowProtectedIface,
			State:               act.State,
			Key:                 act.Key,
			Clears:              act.Clears,
			UndoPersists:        act.UndoPersists,
			ClearsAlso:          act.ClearsAlso,
			RemovesIface:        act.RemovesIface,
			Accumulates:         act.Accumulates,
			KeepsPlace:          act.KeepsPlace,
			BridgePort:          act.BridgePort,
			LeavesBridge:        act.LeavesBridge,
			Universal:           universal,
			supports:            func(driver any) bool { return supports(driver) && declinedAction(driver, actionType) == "" },
			undo:                act.Undo,
			run: func(driver any, a types.ActionEntry) ([][]string, error) {
				c, ok := driver.(C)
				if !ok && !universal {
					return nil, fmt.Errorf("driver does not implement %s", capability.ID)
				}
				return run(c, a)
			},
		}
		byType[act.Type] = d
		entry.Actions = append(entry.Actions, d)
	}
	capabilities = append(capabilities, entry)
}

func declares(params []Param, name string) bool {
	for _, p := range params {
		if p.Name == name {
			return true
		}
	}
	return false
}

// isUniversal reports whether C is the empty interface, the capability of
// the actions that need no driver.
func isUniversal[C any]() bool {
	t := reflect.TypeOf((*C)(nil)).Elem()
	return t.Kind() == reflect.Interface && t.NumMethod() == 0
}

// Lookup returns the action registered under actionType.
func Lookup(actionType string) (*Descriptor, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := byType[actionType]
	return d, ok
}

// Types lists every registered action type, sorted.
func Types() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(byType))
	for t := range byType {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ForDriver returns the capabilities the driver implements with their
// actions, by family and then by ID. Universal capabilities match every
// driver.
func ForDriver(driver any) []CapabilityActions {
	mu.RLock()
	defer mu.RUnlock()
	var out []CapabilityActions
	for _, c := range capabilities {
		if c.supports(driver) {
			ca := c.CapabilityActions
			ca.Actions = nil
			for _, a := range c.Actions {
				if declinedAction(driver, a.Type) == "" {
					ca.Actions = append(ca.Actions, a)
				}
			}
			ca.Inspections = inspectionsOf(c.ID, driver)
			out = append(out, ca)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := familyRank(out[i].Family), familyRank(out[j].Family); a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// clearing lists the actions that clear a state, in the order they were
// registered. The caller holds the lock.
func clearing(state string) []*Descriptor {
	var out []*Descriptor
	for _, c := range capabilities {
		for _, a := range c.Actions {
			if a.Clears && a.State == state {
				out = append(out, a)
			}
		}
	}
	return out
}

// UndoOf is the action that takes a back: the one that clears its state on
// its key, with the fields it declares taken from a. False when a writes no
// state, is an undo itself, or nothing clears what it wrote alone: a MAC or
// a chain's policy is replaced, never removed.
func (d *Descriptor) UndoOf(a types.ActionEntry) (types.ActionEntry, bool) {
	if d.State == "" || d.Clears {
		return types.ActionEntry{}, false
	}
	mu.RLock()
	defer mu.RUnlock()
	if d.undo != nil {
		u := d.undo(a)
		c, ok := byType[u.Type]
		return u, ok && c.Clears && c.State == d.State && c.StateKey(u) == d.StateKey(a)
	}
	for _, c := range clearing(d.State) {
		u := types.ActionEntry{Type: c.Type}
		if copyParams(a, c.Params, &u) && c.StateKey(u) == d.StateKey(a) {
			return u, true
		}
	}
	return types.ActionEntry{}, false
}

// UndoType is the type of the action that undoes this one whatever its
// fields hold, for a listing. "" when none does.
func (d *Descriptor) UndoType() string {
	if d.State == "" || d.Clears {
		return ""
	}
	if d.undo != nil {
		return d.undo(types.ActionEntry{Type: d.Type}).Type
	}
	mu.RLock()
	defer mu.RUnlock()
	for _, c := range clearing(d.State) {
		fits := true
		for _, p := range c.Params {
			if p.Required && !declares(d.Params, p.Name) {
				fits = false
			}
		}
		if fits {
			return c.Type
		}
	}
	return ""
}

// Supports reports whether the driver implements the action's capability
// and takes the action.
func (d *Descriptor) Supports(driver any) bool { return d.supports(driver) }

// Declined is why the driver leaves the action out, "" when it does not.
func (d *Descriptor) Declined(driver any) string { return declinedAction(driver, d.Type) }

// Run builds the commands of the action on the driver. Validate first, Run
// trusts the request.
func (d *Descriptor) Run(driver any, a types.ActionEntry) ([][]string, error) {
	return d.run(driver, a)
}
