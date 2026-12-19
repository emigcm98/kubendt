package helpers_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	frrdriver "kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/executor"
	"kubendt/helpers"
	"kubendt/types"
)

// recordingExecutor stands in for a pod: it records what it is asked to run
// and fails on the commands told to.
type recordingExecutor struct {
	name string
	mu   sync.Mutex
	ran  []string
	fail map[string]error
}

func (e *recordingExecutor) Name() string { return e.name }

func (e *recordingExecutor) ExecCommand(podName, namespace string, command executor.Command) error {
	_, err := e.ExecCommandAndGet(podName, namespace, command)
	return err
}

func (e *recordingExecutor) ExecCommandAndGet(podName, namespace string, command executor.Command) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	line := command.String()
	e.ran = append(e.ran, line)
	for needle, err := range e.fail {
		if strings.Contains(line, needle) {
			return "", err
		}
	}
	return "ran: " + line, nil
}

func (e *recordingExecutor) reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ran = nil
	e.fail = map[string]error{}
}

var (
	plainExec = &recordingExecutor{name: "test_plain", fail: map[string]error{}}
	batchExec = &recordingExecutor{name: "test_batch", fail: map[string]error{}}
)

func init() {
	executor.MustRegister(plainExec)
	executor.MustRegister(batchExec)
	executor.BatchableExecutors[batchExec.name] = true
}

// custom actions route to the test executors by name, so the pipeline runs
// end to end without a cluster.
func customOn(execName, command string, capture bool) types.ActionEntry {
	a := types.ActionEntry{Type: "custom", Command: json.RawMessage(fmt.Sprintf("%q", command)), Executor: execName}
	if capture {
		a.Options = &types.ActionOptions{CaptureOutput: &capture}
	}
	return a
}

func TestPlanActions(t *testing.T) {
	// A host: it has L3 and no switching, so setup_bridge is the unsupported one.
	driver := loadDriver(t, "HostDriver")
	plans := helpers.PlanActions("ns", "pod", driver, nil, []types.ActionEntry{
		{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"},
		{Type: "set_ip", Iface: "eth1"},
		{Type: "setup_bridge", Bridge: "br0"},
		{Type: "nope"},
	})
	if plans[0].Err != nil || plans[0].Executor != "kubectl" || plans[0].Exec == nil || plans[0].Desc == nil {
		t.Errorf("valid action: %+v", plans[0])
	}
	if got := strings.Join(plans[0].CommandStrings(), ";"); got != "ip addr replace 10.0.0.1/24 dev eth1" {
		t.Errorf("command strings: %q", got)
	}
	if plans[1].Err == nil || !strings.Contains(plans[1].Err.Error(), `"cidr"`) {
		t.Errorf("invalid action should carry its error: %v", plans[1].Err)
	}
	if plans[2].Err == nil || !strings.Contains(plans[2].Err.Error(), "does not support Switch") {
		t.Errorf("unsupported action: %v", plans[2].Err)
	}
	if plans[3].Err == nil || plans[3].Desc != nil {
		t.Errorf("unknown action: %+v", plans[3])
	}

	// Without a driver only universal actions plan.
	noDriver := helpers.PlanActions("ns", "pod", nil, fmt.Errorf("no label"), []types.ActionEntry{
		{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"},
		customOn("kubectl", "echo hi", false),
	})
	if noDriver[0].Err == nil || !strings.Contains(noDriver[0].Err.Error(), "no driver for pod") {
		t.Errorf("driver action without driver: %v", noDriver[0].Err)
	}
	if noDriver[1].Err != nil {
		t.Errorf("universal action without driver: %v", noDriver[1].Err)
	}
}

// forgettingRouter is a Linux router whose node names its interfaces in a
// config of its own, as a VyOS guest does.
type forgettingRouter struct {
	*linuxrouter.LinuxRouterDriver
	stays error
}

func (f forgettingRouter) ForgetInterfaceCommands(namespace, pod string, ifaces []string) ([][]string, error) {
	return [][]string{{"forget", strings.Join(ifaces, ","), "of", namespace + "/" + pod}}, f.stays
}

// An action that deletes an interface runs first what takes it out of the
// node's config, and is refused when the driver says something cannot go.
func TestPlanActionsLeavesTheConfigFirst(t *testing.T) {
	router := forgettingRouter{LinuxRouterDriver: linuxrouter.NewLinuxRouterDriver()}
	acts := []types.ActionEntry{
		{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10},
		{Type: "remove_loopback", Iface: "dum0"},
		{Type: "add_loopback", Iface: "dum1"},
	}
	plans := helpers.PlanActions("ns", "pod", router, nil, acts)
	for i, want := range []string{"forget eth1.10 of ns/pod;ip link del eth1.10", "forget dum0 of ns/pod;ip link del dum0"} {
		if got := strings.Join(plans[i].CommandStrings(), ";"); plans[i].Err != nil || got != want {
			t.Errorf("%s: got %q (%v), want %q", acts[i].Type, got, plans[i].Err, want)
		}
	}
	if got := strings.Join(plans[2].CommandStrings(), ";"); strings.Contains(got, "forget") {
		t.Errorf("an action that deletes nothing asked the forgetter: %q", got)
	}
	router.stays = fmt.Errorf("eth1.10 is the only IS-IS interface")
	plans = helpers.PlanActions("ns", "pod", router, nil, acts[:1])
	if plans[0].Err == nil || plans[0].Commands != nil || !strings.Contains(plans[0].Err.Error(), "eth1.10 cannot be removed: eth1.10 is the only IS-IS interface") {
		t.Errorf("want the action refused with the driver's reason, got %+v", plans[0])
	}
	// A driver with no config of its own plans the plain delete.
	plain := helpers.PlanActions("ns", "pod", loadDriver(t, "LinuxRouterDriver"), nil, acts[:1])
	if got := strings.Join(plain[0].CommandStrings(), ";"); got != "ip link del eth1.10" {
		t.Errorf("plain router: %q", got)
	}
}

func TestRunPlannedActionsBatchesAndCaptures(t *testing.T) {
	plainExec.reset()
	batchExec.reset()
	plans := helpers.PlanActions("ns", "pod", nil, nil, []types.ActionEntry{
		customOn("test_batch", "set a", false),
		customOn("test_batch", "set b", false),
		customOn("test_plain", "echo one", true),
		customOn("test_batch", "set c", true),
		customOn("test_batch", "set d", false),
		{Type: "nope"},
		customOn("test_plain", "echo two", false),
	})
	plans[6].Skip = "not today"

	outcomes, abortErr := helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{})
	if abortErr != nil {
		t.Fatalf("unexpected abort: %v", abortErr)
	}
	// a and b go as one batch, c captures output so it runs alone, d alone again.
	if got := strings.Join(batchExec.ran, " | "); got != "sh -c set a sh -c set b | sh -c set c | sh -c set d" {
		t.Errorf("batch executor ran: %q", got)
	}
	if got := strings.Join(plainExec.ran, " | "); got != "sh -c echo one" {
		t.Errorf("plain executor ran: %q", got)
	}
	for i := 0; i < 5; i++ {
		if !outcomes[i].Ran || outcomes[i].Err != nil {
			t.Errorf("action %d: %+v", i, outcomes[i])
		}
	}
	if outcomes[2].Output != "ran: sh -c echo one" || outcomes[3].Output != "ran: sh -c set c" || outcomes[0].Output != "" {
		t.Errorf("captured outputs: %q %q %q", outcomes[0].Output, outcomes[2].Output, outcomes[3].Output)
	}
	if outcomes[5].Ran || outcomes[5].Err == nil {
		t.Errorf("unknown action must not run: %+v", outcomes[5])
	}
	if outcomes[6].Ran || outcomes[6].Err != nil {
		t.Errorf("skipped action must not run: %+v", outcomes[6])
	}
}

func TestRunPlannedActionsFailures(t *testing.T) {
	plainExec.reset()
	batchExec.reset()
	batchExec.fail["set b"] = fmt.Errorf("commit failed")
	plainExec.fail["echo bad"] = fmt.Errorf("exit status 1")
	plans := helpers.PlanActions("ns", "pod", nil, nil, []types.ActionEntry{
		customOn("test_batch", "set a", false),
		customOn("test_batch", "set b", false),
		customOn("test_plain", "echo bad", false),
		customOn("test_plain", "echo fine", false),
	})
	outcomes, abortErr := helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{})
	if abortErr != nil {
		t.Fatalf("unexpected abort: %v", abortErr)
	}
	// Every action of a failed batch fails, the ones after it still run.
	for i := 0; i < 2; i++ {
		if !outcomes[i].Ran || outcomes[i].Err == nil || !strings.Contains(outcomes[i].Err.Error(), "commit failed") {
			t.Errorf("batched action %d: %+v", i, outcomes[i])
		}
	}
	if !outcomes[2].Ran || outcomes[2].Err == nil {
		t.Errorf("failing action: %+v", outcomes[2])
	}
	if !outcomes[3].Ran || outcomes[3].Err != nil {
		t.Errorf("action after a failure: %+v", outcomes[3])
	}
}

func TestRunPlannedActionsRetryAndAbort(t *testing.T) {
	plainExec.reset()
	calls := 0
	plans := helpers.PlanActions("ns", "pod", nil, nil, []types.ActionEntry{
		customOn("test_plain", "echo first", false),
		customOn("test_plain", "echo flaky", false),
		customOn("test_plain", "echo never", false),
	})
	plainExec.fail["echo flaky"] = fmt.Errorf("Connection refused")
	retry := func(run func() error) error {
		calls++
		return run()
	}
	outcomes, abortErr := helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{
		Exec:  retry,
		Abort: func(err error) bool { return strings.Contains(err.Error(), "Connection refused") },
	})
	if abortErr == nil || calls != 2 {
		t.Fatalf("expected an abort on the second command, got %v after %d calls", abortErr, calls)
	}
	if !outcomes[0].Ran || outcomes[0].Err != nil {
		t.Errorf("first action: %+v", outcomes[0])
	}
	if outcomes[1].Ran || outcomes[1].Err == nil {
		t.Errorf("the aborting action is reported as not run, with the error: %+v", outcomes[1])
	}
	if outcomes[2].Ran || outcomes[2].Err != nil {
		t.Errorf("actions after the abort are left alone: %+v", outcomes[2])
	}
	if got := strings.Join(plainExec.ran, " | "); got != "sh -c echo first | sh -c echo flaky" {
		t.Errorf("ran: %q", got)
	}
}

// sweepingRouter is a router whose node keeps something past an action.
type sweepingRouter struct{ *linuxrouter.LinuxRouterDriver }

func (sweepingRouter) LeavesLeftovers(a types.ActionEntry) bool { return a.Type == "remove_ip" }

func (sweepingRouter) LeftoverCommands(namespace, pod string, a types.ActionEntry) [][]string {
	return [][]string{{"sweep", a.Iface, "of", namespace + "/" + pod}}
}

// What a node keeps past an action is not asked of it when the action is
// planned: the plan carries the question for its turn, and an action that
// leaves nothing carries none.
func TestPlanActionsLeavesTheLeftoversForTheRun(t *testing.T) {
	router := sweepingRouter{LinuxRouterDriver: linuxrouter.NewLinuxRouterDriver()}
	plans := helpers.PlanActions("ns", "pod", router, nil, []types.ActionEntry{
		{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.1/24"},
		{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"},
	})
	got := plans[0].CommandStrings()
	if plans[0].Err != nil || len(got) != 1 || !strings.Contains(got[0], "ip addr del") || plans[0].AtTurn == nil {
		t.Fatalf("remove_ip: got %q (%v), leftovers to read: %v", got, plans[0].Err, plans[0].AtTurn != nil)
	}
	// They go after the action's own commands.
	if late, err := plans[0].AtTurn(plans[0].Commands); err != nil || len(late) != 2 || strings.Join(late[1], " ") != "sweep eth1 of ns/pod" {
		t.Errorf("its leftovers: %q (%v)", late, err)
	}
	if got := strings.Join(plans[1].CommandStrings(), ";"); got != "ip addr replace 10.0.0.1/24 dev eth1" || plans[1].AtTurn != nil {
		t.Errorf("an action that leaves nothing: %q, leftovers to read: %v", got, plans[1].AtTurn != nil)
	}
}

// A route that went with an interface an action deletes, by naming it or
// through the subnet of its address, leaves the history with it: on a node
// that keeps its routes beyond the kernel it is taken out first, by its
// gateway.
func TestRoutesLeaveWithInterfaces(t *testing.T) {
	op := func(id int64, a types.ActionEntry) helpers.PersistedDriverOperation {
		return helpers.PersistedDriverOperation{ID: id, ActionType: a.Type, Action: a}
	}
	ops := []helpers.PersistedDriverOperation{
		op(1, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.0.0/16", Gateway: "10.0.10.2", Device: "eth1.10"}),
		op(2, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.8.0.0/16", Gateway: "10.0.1.2", Device: "eth1"}),
		op(3, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.7.0.0/16", Gateway: "10.0.10.3"}),
		op(4, types.ActionEntry{Type: "replace_ip", Iface: "eth1.10", CIDR: "10.0.10.1/24"}),
		op(5, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.6.0.0/16", Gateway: "10.0.2.2"}),
	}
	acts := []types.ActionEntry{{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}, {Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"}}

	frr := loadDriver(t, "FRRRouterDriver")
	plans := helpers.PlanActions("ns", "pod", frr, nil, acts)
	if plans[0].Err != nil {
		t.Fatal(plans[0].Err)
	}
	own := len(plans[0].Commands)
	helpers.RoutesLeaveWithInterfaces("ns", "pod", frr, plans, ops)
	var ahead []string
	for _, c := range plans[0].Commands[:len(plans[0].Commands)-own] {
		ahead = append(ahead, strings.Join(c, " "))
	}
	// The one that names the subinterface and the one through its subnet; not
	// the one on its parent nor the one through another subnet.
	want := []string{"vtysh -c configure terminal -c no ip route 10.9.0.0/16 10.0.10.2 eth1.10", "vtysh -c configure terminal -c no ip route 10.7.0.0/16 10.0.10.3"}
	if strings.Join(ahead, "\n") != strings.Join(want, "\n") {
		t.Errorf("FRR, ahead of its own commands:\n got  %q\n want %q", ahead, want)
	}
	if got := strings.Join(plans[0].Commands[len(ahead)], " "); got != "ip link del eth1.10" {
		t.Errorf("FRR: the interface should go after its routes, got %q", got)
	}
	if len(plans[1].Commands) != 1 {
		t.Errorf("an action that deletes no interface was touched: %v", plans[1].Commands)
	}

	// The kernel of a Linux router drops the route with the interface.
	linux := loadDriver(t, "LinuxRouterDriver")
	plans = helpers.PlanActions("ns", "pod", linux, nil, acts)
	own = len(plans[0].Commands)
	helpers.RoutesLeaveWithInterfaces("ns", "pod", linux, plans, ops)
	if len(plans[0].Commands) != own {
		t.Errorf("Linux router: %v", plans[0].Commands)
	}
}

// lateSweeper is a driver whose "late" actions leave what only the node can
// tell: here, what the batch executor had run when it was asked.
type lateSweeper struct{ asked int }

func (*lateSweeper) LeavesLeftovers(a types.ActionEntry) bool {
	return strings.Contains(string(a.Command), "late")
}

func (s *lateSweeper) LeftoverCommands(namespace, pod string, a types.ActionEntry) [][]string {
	s.asked++
	return [][]string{{fmt.Sprintf("saw %d", len(batchExec.ran))}}
}

// What only the node can tell is read when the action's turn comes, after
// what runs ahead of it: the action starts a batch of its own, and the ones
// behind it join that batch.
func TestLeftoversAreReadAtTheActionsTurn(t *testing.T) {
	batchExec.reset()
	driver := &lateSweeper{}
	plans := helpers.PlanActions("ns", "pod", driver, nil, []types.ActionEntry{
		customOn("test_batch", "set a", false),
		customOn("test_batch", "set b", false),
		customOn("test_batch", "late c", false),
		customOn("test_batch", "set d", false),
		customOn("test_batch", "late e", false),
	})
	if driver.asked != 0 {
		t.Fatalf("the node was read %d times while planning", driver.asked)
	}
	if plans[0].AtTurn != nil || plans[2].AtTurn == nil {
		t.Fatalf("which plans read the node late: %v %v", plans[0].AtTurn != nil, plans[2].AtTurn != nil)
	}
	outcomes, abortErr := helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{})
	if abortErr != nil {
		t.Fatalf("unexpected abort: %v", abortErr)
	}
	// c saw the batch of a and b, e the one of c and d.
	want := "sh -c set a sh -c set b | sh -c late c saw 1 sh -c set d | sh -c late e saw 2"
	if got := strings.Join(batchExec.ran, " | "); got != want {
		t.Errorf("batch executor ran:\n got  %q\n want %q", got, want)
	}
	for i, o := range outcomes {
		if !o.Ran || o.Err != nil {
			t.Errorf("action %d: %+v", i, o)
		}
	}
	// The caller reports what ran, the late part with it.
	if got := strings.Join(plans[2].CommandStrings(), ";"); !strings.Contains(got, "saw 1") {
		t.Errorf("the plan does not show what was added at its turn: %q", got)
	}
}

// lateReader is a driver whose "read" actions depend on what the node holds:
// here, on what the executor had run when it was asked.
type lateReader struct{ asked int }

func (*lateReader) ReadsNode(a types.ActionEntry) bool {
	return strings.Contains(string(a.Command), "read")
}

func (r *lateReader) CommandsFromNode(namespace, pod string, a types.ActionEntry) ([][]string, error) {
	r.asked++
	switch {
	case strings.Contains(string(a.Command), "held"):
		return nil, nil
	case strings.Contains(string(a.Command), "refused"):
		return nil, errors.New("the node holds another")
	case strings.Contains(string(a.Command), "unreachable"):
		return nil, errors.New("exec timeout")
	}
	return [][]string{{"sh", "-c", fmt.Sprintf("after %d", len(plainExec.ran))}}, nil
}

// An action whose commands depend on what the node holds is built when its
// turn comes, in place of what was planned: nothing to send is done, and a
// refusal fails that action alone.
func TestCommandsAreBuiltFromTheNodeAtTheActionsTurn(t *testing.T) {
	plainExec.reset()
	driver := &lateReader{}
	plans := helpers.PlanActions("ns", "pod", driver, nil, []types.ActionEntry{
		customOn("test_plain", "set a", false),
		customOn("test_plain", "read b", false),
		customOn("test_plain", "read held", false),
		customOn("test_plain", "read refused", false),
		customOn("test_plain", "set c", false),
	})
	if driver.asked != 0 || plans[0].AtTurn != nil || plans[1].AtTurn == nil {
		t.Fatalf("the node was read %d times while planning, late plans: %v %v", driver.asked, plans[0].AtTurn != nil, plans[1].AtTurn != nil)
	}
	// Until then the plan shows what a node that holds nothing would get.
	if got := strings.Join(plans[1].CommandStrings(), ";"); got != "sh -c read b" {
		t.Errorf("planned: %q", got)
	}
	outcomes, abortErr := helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{})
	if abortErr != nil {
		t.Fatalf("unexpected abort: %v", abortErr)
	}
	if got := strings.Join(plainExec.ran, " | "); got != "sh -c set a | sh -c after 1 | sh -c set c" {
		t.Errorf("ran: %q", got)
	}
	for i, o := range outcomes {
		if refused := i == 3; !o.Ran || (o.Err != nil) != refused {
			t.Errorf("action %d: %+v", i, o)
		}
	}
	if got := strings.Join(plans[1].CommandStrings(), ";"); got != "sh -c after 1" {
		t.Errorf("the plan does not show what ran: %q", got)
	}
	if len(plans[2].Commands) != 0 {
		t.Errorf("an action with nothing to do kept its planned commands: %v", plans[2].Commands)
	}

	// A node that cannot be read stops a run that asks to be stopped, as a
	// command that cannot be sent does.
	plainExec.reset()
	plans = helpers.PlanActions("ns", "pod", driver, nil, []types.ActionEntry{
		customOn("test_plain", "read unreachable", false),
		customOn("test_plain", "set d", false),
	})
	outcomes, abortErr = helpers.RunPlannedActions("ns", "pod", plans, helpers.RunOptions{
		Abort: func(err error) bool { return strings.Contains(err.Error(), "timeout") },
	})
	if abortErr == nil || outcomes[0].Ran || outcomes[0].Err == nil || outcomes[1].Ran || len(plainExec.ran) != 0 {
		t.Errorf("abort %v, outcomes %+v, ran %q", abortErr, outcomes, plainExec.ran)
	}
}

// readingRouter keeps its routes beyond the kernel and removes one by what
// its node holds of it.
type readingRouter struct{ *frrdriver.FRRRouterDriver }

func (readingRouter) ReadsNode(a types.ActionEntry) bool { return a.Type == "remove_static_route" }

func (readingRouter) CommandsFromNode(namespace, pod string, a types.ActionEntry) ([][]string, error) {
	return [][]string{{"forget", a.DstCIDR, "as", namespace + "/" + pod, "holds", "it"}}, nil
}

// The undo of a route that goes with an interface is read from the node too.
func TestRoutesLeaveWithInterfacesAsTheNodeHoldsThem(t *testing.T) {
	router := readingRouter{FRRRouterDriver: frrdriver.NewFRRRouterDriver()}
	ops := []helpers.PersistedDriverOperation{{ID: 1, ActionType: "add_static_route",
		Action: types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.0.0/16", Gateway: "10.0.10.2", Device: "eth1.10", Distance: 7}}}
	plans := helpers.PlanActions("ns", "pod", router, nil, []types.ActionEntry{{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}})
	if plans[0].Err != nil {
		t.Fatal(plans[0].Err)
	}
	helpers.RoutesLeaveWithInterfaces("ns", "pod", router, plans, ops)
	if got := strings.Join(plans[0].Commands[0], " "); got != "forget 10.9.0.0/16 as ns/pod holds it" {
		t.Errorf("ahead of the interface's removal: %q", got)
	}
}
