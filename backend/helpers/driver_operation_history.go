package helpers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"kubendt/actions"
	"kubendt/applog"
	"kubendt/types"
)

type PersistedDriverOperation struct {
	ID         int64
	Namespace  string
	PodName    string
	DriverType string
	ActionType string
	Action     types.ActionEntry
	ExecutedAt string
}

// HistoryDriverType is the driver's name as history rows and configure
// answers carry it: Go's name for its type from when every driver was in one
// package. Rows are matched on it, so it stays whatever package a driver is in.
func HistoryDriverType(driver any) string {
	if named, ok := driver.(interface{ Name() string }); ok {
		return "*drivers." + named.Name()
	}
	return fmt.Sprintf("%T", driver)
}

type DriverReplayStats struct {
	Total    int `json:"total"`
	Replayed int `json:"replayed"`
	Pruned   int `json:"pruned"`
}

// The history keeps the last word on each piece of state an action declares
// (actions.Action.State): saving an action drops the earlier rows on the same
// state and key, so a set, its undo and a set again never stack, and an undo
// nothing would reverse is not kept at all.

// stateOf is the state an operation writes or clears and its key, "" for an
// action independent of the others or unknown to this build.
func stateOf(action types.ActionEntry) (state, key string, clears, undoPersists bool) {
	d, ok := actions.Lookup(action.Type)
	if !ok || d.State == "" {
		return "", "", false, false
	}
	return d.State, d.StateKey(action), d.Clears, d.UndoPersists
}

// opAction is the action a row holds, with its type filled in for rows from
// the earliest releases, which only carried action_type.
func opAction(op PersistedDriverOperation) types.ActionEntry {
	a := op.Action
	if a.Type == "" {
		a.Type = op.ActionType
	}
	return a
}

// rowsOnState picks the rows that write or clear the same state and key.
func rowsOnState(ops []PersistedDriverOperation, state, key string) []PersistedDriverOperation {
	var out []PersistedDriverOperation
	for _, op := range ops {
		if s, k, _, _ := stateOf(opAction(op)); s == state && k == key {
			out = append(out, op)
		}
	}
	return out
}

// clearedWith is the list of states an action takes down besides its own,
// and whether only the rows on the action's own key go.
func clearedWith(action types.ActionEntry) ([]string, bool) {
	if d, ok := actions.Lookup(action.Type); ok {
		return d.ClearsAlso, d.Key != nil
	}
	return nil, false
}

// rowsOnStates is every row on any of the states, on the given key when
// keyed and whatever its key otherwise.
func rowsOnStates(ops []PersistedDriverOperation, states []string, key string, keyed bool) []PersistedDriverOperation {
	var out []PersistedDriverOperation
	for _, op := range ops {
		s, k, _, _ := stateOf(opAction(op))
		if keyed && k != key {
			continue
		}
		for _, want := range states {
			if s == want {
				out = append(out, op)
				break
			}
		}
	}
	return out
}

// removedBy is the interface an action deletes, nil when it deletes none,
// with what the history says went with it: the subnets of its addresses, and
// the ports of the bridge when it was one. The history forgets it as it does
// an interface a removed link took.
func removedBy(action types.ActionEntry, ops []PersistedDriverOperation) *RemovedEnds {
	d, ok := actions.Lookup(action.Type)
	if !ok || !d.RemovesIface {
		return nil
	}
	gone := &RemovedEnds{Ifaces: map[string]bool{d.StateKey(action): true}, Ports: map[string]bool{}}
	for _, op := range ops {
		a := opAction(op)
		if a.Bridge != "" && gone.has(a.Bridge) {
			for _, port := range append([]string{a.Iface}, a.Ifaces...) {
				if port != "" {
					gone.Ports[port] = true
				}
			}
		}
		if iface, subnet, ok := addressOf(a); ok && gone.has(iface) {
			gone.Subnets = append(gone.Subnets, subnet)
		}
	}
	return gone
}

// addressOf is the address an operation puts on an interface and its
// subnet: set_ip on it, or what creates the interface with one, a
// subinterface or a loopback, whose key is its name.
func addressOf(a types.ActionEntry) (iface string, subnet netip.Prefix, ok bool) {
	d, known := actions.Lookup(a.Type)
	if !known || d.Clears || a.Iface == "" || a.CIDR == "" {
		return "", netip.Prefix{}, false
	}
	p, err := netip.ParsePrefix(strings.TrimSpace(a.CIDR))
	if err != nil {
		return "", netip.Prefix{}, false
	}
	iface = a.Iface
	if d.Accumulates && d.Key != nil {
		iface = d.StateKey(a)
	}
	return iface, p.Masked(), true
}

// keptSubnets is the subnets of the addresses the history holds on the
// interfaces that stay. The ones a link's end declares are not in it.
func keptSubnets(ops []PersistedDriverOperation, gone *RemovedEnds) []netip.Prefix {
	var out []netip.Prefix
	for _, op := range ops {
		if iface, subnet, ok := addressOf(opAction(op)); ok && !gone.has(iface) {
			out = append(out, subnet)
		}
	}
	return out
}

// leftBridge is the history after an interface left a bridge: the lists of
// that bridge's rows without it, and what it held as a port gone, unless
// the node's ports keep it. The interface itself stays, with the rest of
// what is on it.
func leftBridge(ops []PersistedDriverOperation, action types.ActionEntry, portsKeep bool) []PersistedDriverOperation {
	out := make([]PersistedDriverOperation, 0, len(ops))
	for _, op := range ops {
		a := opAction(op)
		if d, ok := actions.Lookup(a.Type); ok && d.BridgePort && a.Iface == action.Iface && !portsKeep {
			continue
		}
		if a.Bridge == action.Bridge && slices.Contains(a.Ifaces, action.Iface) {
			op.Action.Type = a.Type
			op.Action.Ifaces = slices.DeleteFunc(slices.Clone(a.Ifaces), func(i string) bool { return i == action.Iface })
		}
		out = append(out, op)
	}
	return out
}

// leavesBridge says whether the action takes an interface out of a bridge.
func leavesBridge(action types.ActionEntry) bool {
	d, ok := actions.Lookup(action.Type)
	return ok && d.LeavesBridge
}

// accumulates says whether the action adds to what an earlier one on its
// state and key left (actions.Action.Accumulates), so both rows stand.
func accumulates(action types.ActionEntry) bool {
	d, ok := actions.Lookup(action.Type)
	return ok && d.Accumulates
}

// keepsPlace says whether the action's row stays where the one it replaces
// was (actions.Action.KeepsPlace), since later rows are built on it.
func keepsPlace(action types.ActionEntry) bool {
	d, ok := actions.Lookup(action.Type)
	return ok && d.KeepsPlace
}

// ClearsStateOf says whether running prior takes down the state action
// writes, as saving prior to the history does: its own state and key when it
// clears, the states it clears besides, on its key when it is keyed, and
// what goes with an interface it deletes or takes out of a bridge, which ops,
// the pod's history, tells. Configure asks so an action that follows its
// undo, or a program load, in the same request is not skipped as already
// applied.
func ClearsStateOf(prior, action types.ActionEntry, ops []PersistedDriverOperation) bool {
	state, key, _, _ := stateOf(action)
	if state == "" {
		return false
	}
	pState, pKey, pClears, _ := stateOf(prior)
	if pClears && pState == state && pKey == key {
		return true
	}
	if gone := removedBy(prior, ops); gone != nil {
		if drop, cut := forgets(action, gone, keptSubnets(ops, gone)); drop || len(cut) > 0 {
			return true
		}
	}
	if leavesBridge(prior) {
		d, _ := actions.Lookup(action.Type)
		if d != nil && d.BridgePort && action.Iface == prior.Iface || action.Bridge == prior.Bridge && slices.Contains(action.Ifaces, prior.Iface) {
			return true
		}
	}
	states, keyed := clearedWith(prior)
	if keyed && pKey != key {
		return false
	}
	for _, s := range states {
		if s == state {
			return true
		}
	}
	return false
}

// supersededAfter says whether another operation on the same state ran after
// appliedAt with a different payload, so the applied one no longer stands.
// Histories written before the state rule could hold such pairs.
func supersededAfter(ops []PersistedDriverOperation, state, key, payload string, appliedAt time.Time) bool {
	for _, op := range rowsOnState(ops, state, key) {
		raw, err := json.Marshal(opAction(op))
		if err != nil || string(raw) == payload {
			continue
		}
		if at, ok := parseExecutedAt(op.ExecutedAt); ok && at.After(appliedAt) {
			return true
		}
	}
	return false
}

// parseExecutedAt reads a stamp. Go writes RFC3339Nano, rows from the
// earliest releases carried SQLite's CURRENT_TIMESTAMP layout.
func parseExecutedAt(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// TransientReplayError wraps an exec error that is considered transient
// (pod executor not yet ready, e.g. SSH in a QEMU pod still booting).
// The operations stay in the history so they can be retried.
type TransientReplayError struct {
	Namespace string
	PodName   string
	Err       error
}

func (e *TransientReplayError) Error() string {
	return fmt.Sprintf("transient exec error for %s/%s: %v", e.Namespace, e.PodName, e.Err)
}

func (e *TransientReplayError) Unwrap() error { return e.Err }

// isTransientExecError reports whether err is a temporary connectivity failure
// (executor / SSH not yet available) rather than a permanent config error.
func isTransientExecError(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "exit status 255") ||
		strings.Contains(s, "Connection timed out") ||
		strings.Contains(s, "banner exchange") ||
		strings.Contains(s, "Connection refused")
}

func ReplayDriverOperationsForPod(namespace, podName string) (int, error) {
	stats, err := ReplayDriverOperationsForPodWithStats(namespace, podName, nil)
	return stats.Replayed, err
}

// replayExecAttempts is how many times a failing replay command is tried
// before its operation is treated as permanently broken and pruned. Right
// after a restart the pod is Ready but its daemons may still be coming up
// (ovsdb, the VyOS HTTP API answering 502), and pruning history on that race
// destroys the very state replay exists to restore.
const replayExecAttempts = 4

// execWithReplayRetry runs fn until it succeeds, gives up after
// replayExecAttempts with a growing pause in between, and returns transient
// transport errors immediately so the caller can abort and keep the history.
func execWithReplayRetry(fn func() error) error {
	var err error
	for attempt := 1; attempt <= replayExecAttempts; attempt++ {
		if err = fn(); err == nil || isTransientExecError(err) {
			return err
		}
		if attempt < replayExecAttempts {
			time.Sleep(time.Duration(2*attempt) * time.Second)
		}
	}
	return err
}

// ReplayDriverOperationsForPodWithStats runs the pod's history again. declared
// names its link ends whose shaping the Topology declares, which run nothing.
// The pod is stamped around it, whoever asked: applying while it runs, then
// applied or failed, on the pod as it was when the replay began.
func ReplayDriverOperationsForPodWithStats(namespace, podName string, declared map[string]bool) (DriverReplayStats, error) {
	return stampedReplay(namespace, podName, declared, false)
}

// ReplayKeepingHistory is the replay for when nobody asked for it, the
// recovery of a pod Kubernetes recreated: an operation that fails stays in
// the history and the replay ends in an error, where the one a user starts
// drops it. A history is never made shorter with no one looking.
func ReplayKeepingHistory(namespace, podName string, declared map[string]bool) (DriverReplayStats, error) {
	return stampedReplay(namespace, podName, declared, true)
}

func stampedReplay(namespace, podName string, declared map[string]bool, keep bool) (DriverReplayStats, error) {
	pod := IdentifyPod(namespace, podName)
	pod.Stamp(PodStampApplying)
	stats, err := replayPodHistory(namespace, podName, declared, keep)
	if err != nil {
		pod.Stamp(PodStampFailed)
	} else {
		pod.Applied()
	}
	return stats, err
}

func replayPodHistory(namespace, podName string, declared map[string]bool, keep bool) (DriverReplayStats, error) {
	h, err := OpenPodHistory(namespace, podName)
	if err != nil {
		return DriverReplayStats{}, err
	}
	ops := h.Operations()
	if len(ops) == 0 {
		return DriverReplayStats{}, nil
	}

	driver, err := GetDriverForPod(namespace, podName)
	if err != nil {
		return DriverReplayStats{}, fmt.Errorf("cannot resolve driver for replay in %s/%s: %w", namespace, podName, err)
	}

	// ── RESOLVE PHASE ────────────────────────────────────────────────────────
	// Non-persist ops and ops that no longer resolve are pruned here, the
	// rest are planned in order.
	plans := make([]PlannedAction, 0, len(ops))
	planOps := make([]PersistedDriverOperation, 0, len(ops))
	pruned := 0
	errs := make([]string, 0)
	prune := func(op PersistedDriverOperation, why string, cause error) {
		if keep {
			errs = append(errs, fmt.Sprintf("%s (id %d): %s: %v", op.ActionType, op.ID, why, cause))
			applog.Warnf("Persisted operation id=%d of %s/%s kept after %s: %v", op.ID, namespace, podName, why, cause)
			return
		}
		h.Delete(op.ID)
		pruned++
		applog.Infof("Removed persisted operation id=%d for %s/%s after %s: %v", op.ID, namespace, podName, why, cause)
	}

	for _, op := range ops {
		action := op.Action
		if action.Type == "" {
			action.Type = op.ActionType
		}
		if !ResolveActionFlags(action).Persist {
			if !keep {
				h.Delete(op.ID)
				pruned++
				applog.Infof("Removed persisted non-persist operation id=%d for %s/%s", op.ID, namespace, podName)
			}
			continue
		}
		p := PlanActions(namespace, podName, driver, nil, []types.ActionEntry{action})[0]
		if p.Err != nil {
			prune(op, "resolve error", p.Err)
			continue
		}
		plans = append(plans, p)
		planOps = append(planOps, op)
	}
	GateDeclaredShaping(plans, declared, ops)

	// ── EXECUTE PHASE ────────────────────────────────────────────────────────
	// Consecutive ops on one guest commit go as a single batch, like the first
	// apply. A transient transport error aborts the replay and keeps the ops,
	// a permanent error prunes the op (every op of a failed batch).
	for i := range plans {
		applog.Debugf("Replaying persisted operation id=%d type=%s for pod %s/%s", planOps[i].ID, plans[i].Action.Type, namespace, podName)
	}
	outcomes, abortErr := RunPlannedActions(namespace, podName, plans, RunOptions{Exec: execWithReplayRetry, Abort: isTransientExecError})
	replayed := 0
	for i, o := range outcomes {
		if !o.Ran {
			continue
		}
		if o.Err != nil {
			prune(planOps[i], "replay error", o.Err)
			continue
		}
		replayed++
		h.Touch(planOps[i].ID)
		applog.Debugf("Replayed persisted operation id=%d for pod %s/%s", planOps[i].ID, namespace, podName)
	}
	// The history goes back in one write whatever the outcome: the pruned
	// entries are gone and the replayed ones carry today's stamp.
	if err := h.Commit(); err != nil {
		errs = append(errs, fmt.Sprintf("could not write the history back: %v", err))
	}
	if abortErr != nil {
		applog.Infof("Transient executor error replaying %s/%s, aborting replay (ops preserved): %v", namespace, podName, abortErr)
		return DriverReplayStats{Total: len(ops), Replayed: replayed, Pruned: pruned},
			&TransientReplayError{Namespace: namespace, PodName: podName, Err: abortErr}
	}

	if len(errs) > 0 {
		return DriverReplayStats{Total: len(ops), Replayed: replayed, Pruned: pruned}, fmt.Errorf("errors replaying operations for %s/%s: %s", namespace, podName, strings.Join(errs, " | "))
	}

	applog.Infof("Persisted operations replay summary for pod %s/%s: total=%d replayed=%d pruned=%d", namespace, podName, len(ops), replayed, pruned)
	return DriverReplayStats{Total: len(ops), Replayed: replayed, Pruned: pruned}, nil
}

// ReplayDriverOperationsForPods replays several pods at once, declared being
// DeclaredEnds on KubeNDT Meshnet's path and nil on the stock one.
func ReplayDriverOperationsForPods(namespace string, podNames []string, declared map[string]map[string]bool) error {
	failed := replayPods(namespace, podNames, declared, false)
	errs := make([]string, 0, len(failed))
	for _, pod := range podNames {
		if err := failed[pod]; err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, " | "))
	}
	return nil
}

// ReplayUpdatedPods replays the pods of nodes a modify updated. What a node no
// longer takes stays in its history and is a warning: it may well take it
// again with the next image.
func ReplayUpdatedPods(namespace string, podNames []string, declared map[string]map[string]bool) []types.Warning {
	failed := replayPods(namespace, podNames, declared, true)
	var warnings []types.Warning
	for _, pod := range podNames {
		if err := failed[pod]; err != nil {
			warnings = append(warnings, types.Warning{Node: pod, Kind: "configuration_incomplete",
				Detail: fmt.Sprintf("part of its configuration did not go back on it and stays in its history: %v", err)})
		}
	}
	return warnings
}

func replayPods(namespace string, podNames []string, declared map[string]map[string]bool, keep bool) map[string]error {
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	failed := map[string]error{}
	jobs := make(chan string, len(podNames))
	for range min(runtime.NumCPU(), len(podNames)) {
		wg.Go(func() {
			for pod := range jobs {
				if _, err := stampedReplay(namespace, pod, declared[pod], keep); err != nil {
					mu.Lock()
					failed[pod] = err
					mu.Unlock()
				}
			}
		})
	}
	for _, pod := range podNames {
		jobs <- pod
	}
	close(jobs)
	wg.Wait()
	return failed
}
