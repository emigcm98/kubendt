package helpers

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// DryHistory is a pod's history from rows already read, to try changes on:
// nothing done to it is written.
func DryHistory(namespace, pod string, ops []PersistedDriverOperation, driver any) *PodHistory {
	h := &PodHistory{Namespace: namespace, Pod: pod, ops: slices.Clone(ops)}
	if driver != nil {
		h.Of(driver)
	}
	return h
}

// RowRemoval is how one row of a history is taken away. With no Undo it goes
// only by being forgotten and its pod made again, whose replay runs the
// rest. Takes is the other rows that leave with it, and UndoStays says its
// undo is kept as a row, for a state that would come back by itself.
type RowRemoval struct {
	Undo      *types.ActionEntry
	Takes     []int64
	UndoStays bool
}

func (h *PodHistory) ids() map[int64]bool {
	out := make(map[int64]bool, len(h.ops))
	for _, op := range h.ops {
		out[op.ID] = true
	}
	return out
}

// undoOn is the action that takes a row back on a driver, when one does and
// the driver takes it.
func undoOn(driver any, action types.ActionEntry) (types.ActionEntry, bool) {
	d, ok := actions.Lookup(action.Type)
	if !ok {
		return types.ActionEntry{}, false
	}
	u, ok := d.UndoOf(action)
	if !ok {
		return types.ActionEntry{}, false
	}
	undo, ok := actions.Lookup(u.Type)
	return u, ok && undo.Supports(driver)
}

// remove takes a row out as its removal would: by its undo, saved as
// configure saves it, or forgotten with what only stood on it. It answers
// the rows that left besides it and whether a new one came.
func (h *PodHistory) remove(driver any, driverType string, op PersistedDriverOperation) (undo *types.ActionEntry, took []int64, stays bool) {
	before := h.ids()
	action := opAction(op)
	if u, ok := undoOn(driver, action); ok {
		h.Save(driverType, u)
		undo = &u
	} else {
		drop := map[int64]bool{op.ID: true}
		if d, known := actions.Lookup(action.Type); known && !d.Clears {
			for _, with := range rowsOnStates(h.ops, d.ClearsAlso, d.StateKey(action), d.Key != nil) {
				drop[with.ID] = true
			}
		}
		h.ops = withoutIDs(h.ops, drop)
	}
	after := h.ids()
	for id := range before {
		if !after[id] && id != op.ID {
			took = append(took, id)
		}
	}
	slices.Sort(took)
	for id := range after {
		stays = stays || !before[id]
	}
	// An undo that left its row where it was undoes nothing.
	if undo != nil && after[op.ID] {
		return nil, nil, false
	}
	return undo, took, stays
}

// Removal is how the row goes, tried on a copy of the history.
func (h *PodHistory) Removal(driver any, driverType string, op PersistedDriverOperation) RowRemoval {
	undo, took, stays := h.Dry().remove(driver, driverType, op)
	return RowRemoval{Undo: undo, Takes: took, UndoStays: stays}
}

// UndoRow is one row asked to go and how it does: by its undo, with the
// commands it runs, with another row's undo, or by a restart.
type UndoRow struct {
	ID       int64              `json:"id"`
	Pod      string             `json:"pod"`
	Action   string             `json:"action"`
	Undo     *types.ActionEntry `json:"undo,omitempty"`
	Commands []string           `json:"commands,omitempty"`
	// With is the row whose undo takes this one too, so nothing is sent for it.
	With int64 `json:"with,omitempty"`
	// Restart says nothing undoes the row: it is forgotten and its pod made again.
	Restart bool   `json:"restart,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// UndoStays says the undo is kept as a row of its own.
	UndoStays bool `json:"undo_stays,omitempty"`
}

// TakenRow is a row nobody asked to remove that leaves with one that was.
type TakenRow struct {
	ID     int64  `json:"id"`
	Pod    string `json:"pod"`
	Action string `json:"action"`
	By     int64  `json:"by"`
}

// UndoPlan is what taking rows away comes to: a configure request with their
// undos in the order to run, the rows to forget and the pods to make again
// after it, and what else leaves.
type UndoPlan struct {
	Rows      []UndoRow         `json:"rows"`
	Configure []types.PodConfig `json:"-"`
	Forget    []RowRef          `json:"forget"`
	Restart   []string          `json:"restart"`
	Takes     []TakenRow        `json:"takes"`
}

// RowRef names a row of a history: an id is its pod's to tell apart, since
// histories written before ids were the backend's alone may repeat one
// between two pods.
type RowRef struct {
	Pod string `json:"pod"`
	ID  int64  `json:"id"`
}

// RowAsk is a row asked to go. Restart has it forgotten and its pod made
// again though an action undoes it, for an undo the node refuses.
type RowAsk struct {
	RowRef
	Restart bool `json:"restart,omitempty"`
}

// PlanUndo plans the removal of rows of a namespace's histories, each by its
// pod and id. Nothing is run or written.
func PlanUndo(namespace string, rows []RowAsk, driverOf func(pod string) (any, error)) (UndoPlan, error) {
	all, err := ListDriverOperationsForNamespace(namespace)
	if err != nil {
		return UndoPlan{}, err
	}
	return PlanUndoOf(namespace, all, rows, driverOf, DeclaredAddresses(namespace))
}

// PlanUndoOf is PlanUndo on rows already read, with who says what a link
// declares. The rows of a pod go last first.
func PlanUndoOf(namespace string, all []PersistedDriverOperation, rows []RowAsk, driverOf func(pod string) (any, error), links func(pod, iface string) (string, []string, bool)) (UndoPlan, error) {
	plan := UndoPlan{Rows: []UndoRow{}, Configure: []types.PodConfig{}, Forget: []RowRef{}, Restart: []string{}, Takes: []TakenRow{}}
	byPod := map[string][]PersistedDriverOperation{}
	for _, op := range all {
		byPod[op.PodName] = append(byPod[op.PodName], op)
	}
	askedOf := map[string]map[int64]bool{}
	byRestart := map[RowRef]bool{}
	var unknown []string
	for _, row := range rows {
		if !slices.ContainsFunc(byPod[row.Pod], func(op PersistedDriverOperation) bool { return op.ID == row.ID }) {
			unknown = append(unknown, fmt.Sprintf("%d of %s", row.ID, row.Pod))
			continue
		}
		if askedOf[row.Pod] == nil {
			askedOf[row.Pod] = map[int64]bool{}
		}
		askedOf[row.Pod][row.ID] = true
		byRestart[row.RowRef] = byRestart[row.RowRef] || row.Restart
	}
	if len(unknown) > 0 {
		return plan, fmt.Errorf("no such row in the history of %s: %s", namespace, strings.Join(unknown, ", "))
	}
	pods := make([]string, 0, len(askedOf))
	for pod := range askedOf {
		pods = append(pods, pod)
	}
	sort.Strings(pods)

	for _, pod := range pods {
		driver, err := driverOf(pod)
		if err != nil {
			return plan, fmt.Errorf("pod %s: %w", pod, err)
		}
		driverType := HistoryDriverType(driver)
		ops, asked := byPod[pod], askedOf[pod]
		h := DryHistory(namespace, pod, ops, driver).WithLinks(links)
		var undos []types.ActionEntry
		// A row that the undo of another asked row takes goes with that one
		// and has no undo of its own: a node may refuse them one by one, as
		// VyOS does an IS-IS process left with no interface.
		goneWith := map[int64]int64{}
		for _, op := range ops {
			if _, taken := goneWith[op.ID]; taken || !asked[op.ID] {
				continue
			}
			u, ok := undoOn(driver, opAction(op))
			if !ok {
				continue
			}
			_, took, _ := h.Dry().remove(driver, driverType, op)
			took = slices.DeleteFunc(took, func(id int64) bool { return !asked[id] })
			if len(took) == 0 {
				continue
			}
			// Only an undo that is going to run, or a restart asked in its place.
			if !byRestart[RowRef{Pod: pod, ID: op.ID}] {
				if _, _, err := ResolveDriverExecutionPlanForPod(namespace, pod, driver, u); err != nil {
					continue
				}
			}
			for _, id := range took {
				goneWith[id] = op.ID
			}
		}
		restart := false
		for i := len(ops) - 1; i >= 0; i-- {
			op := ops[i]
			if !asked[op.ID] {
				continue
			}
			row := UndoRow{ID: op.ID, Pod: pod, Action: opAction(op).Type}
			if by, gone := goneWith[op.ID]; gone {
				row.With = by
				plan.Rows = append(plan.Rows, row)
				continue
			}
			// An undo the driver cannot plan is no undo: the row goes by a restart.
			reason := "nothing undoes it"
			var with []int64
			if u, ok := undoOn(driver, opAction(op)); ok && byRestart[RowRef{Pod: pod, ID: op.ID}] {
				reason = fmt.Sprintf("a restart was asked for in place of its undo, %s", u.Type)
				// What its undo would take stands on it, and is forgotten with it.
				_, with, _ = h.Dry().remove(driver, driverType, op)
				gone := make(map[int64]bool, len(with))
				for _, id := range with {
					gone[id] = true
				}
				h.ops = withoutIDs(h.ops, gone)
			} else if ok {
				if _, commands, err := ResolveDriverExecutionPlanForPod(namespace, pod, driver, u); err != nil {
					reason = fmt.Sprintf("its undo, %s, is refused: %v", u.Type, err)
					h.ops = withoutIDs(h.ops, map[int64]bool{op.ID: true})
				} else {
					undo, took, stays := h.remove(driver, driverType, op)
					if undo != nil {
						row.Undo, row.UndoStays = undo, stays
						for _, c := range commands {
							row.Commands = append(row.Commands, strings.Join(c, " "))
						}
						undos = append(undos, *undo)
						for _, id := range took {
							goneWith[id] = op.ID
						}
						plan.Rows = append(plan.Rows, row)
						continue
					}
				}
			}
			_, took, _ := h.remove(nil, driverType, op)
			took = append(took, with...)
			row.Restart, row.Reason = true, reason
			restart = true
			plan.Forget = append(plan.Forget, RowRef{Pod: pod, ID: op.ID})
			for _, id := range took {
				goneWith[id] = op.ID
				plan.Forget = append(plan.Forget, RowRef{Pod: pod, ID: id})
			}
			plan.Rows = append(plan.Rows, row)
		}
		if len(undos) > 0 {
			plan.Configure = append(plan.Configure, types.PodConfig{Pod: pod, Actions: undos})
		}
		if restart {
			plan.Restart = append(plan.Restart, pod)
		}
		for _, op := range ops {
			if by, gone := goneWith[op.ID]; gone && !asked[op.ID] {
				plan.Takes = append(plan.Takes, TakenRow{ID: op.ID, Pod: pod, Action: opAction(op).Type, By: by})
			}
		}
	}
	slices.SortFunc(plan.Forget, func(a, b RowRef) int {
		if c := strings.Compare(a.Pod, b.Pod); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	plan.Forget = slices.Compact(plan.Forget)
	return plan, nil
}
