package helpers

import (
	"fmt"
	"strings"
	"testing"

	"kubendt/executor"
	"kubendt/types"
)

func tcPlan(iface string, p *types.TCParamEntry) PlannedAction {
	exec, _ := executor.Get(executor.TCUniversalExecutorName)
	rows, _ := buildShapingCommands(iface, p)
	return PlannedAction{Action: types.ActionEntry{Type: "add_qdisc", Iface: iface, TCParams: p}, Executor: executor.TCUniversalExecutorName, Exec: exec, Commands: rows}
}

// fakeTC counts what each hook is asked and answers the script as a pod's
// sh would, failing the actions whose command names a bad interface.
func fakeTC(t *testing.T) (scripts *[]string, batches *int) {
	t.Helper()
	prevScript, prevBatch := executor.RunTCScriptHook, executor.RunTCBatchHook
	t.Cleanup(func() { executor.RunTCScriptHook, executor.RunTCBatchHook = prevScript, prevBatch })
	scripts, batches = &[]string{}, new(int)
	executor.RunTCScriptHook = func(_, _, script string) (string, string, error) {
		*scripts = append(*scripts, script)
		var out []string
		for k, line := range strings.Split(strings.TrimSpace(script), "\n") {
			if strings.Contains(line, "eth9") {
				out = append(out, `Cannot find device "eth9"`, fmt.Sprintf("%s %d 1", batchMarker, k))
				continue
			}
			out = append(out, fmt.Sprintf("%s %d 0", batchMarker, k))
		}
		return strings.Join(out, "\n"), "", nil
	}
	executor.RunTCBatchHook = func(string, string, []string) (string, string, error) {
		*batches++
		return "", "", nil
	}
	return scripts, batches
}

func TestTCActionsOfAPodShareOneExec(t *testing.T) {
	scripts, batches := fakeTC(t)
	plans := []PlannedAction{
		tcPlan("eth1", &types.TCParamEntry{Delay: "4ms", Rate: "300kbit"}),
		tcPlan("eth9", &types.TCParamEntry{Loss: "100%"}),
		tcPlan("eth3", &types.TCParamEntry{Qdisc: "tbf", Rate: "1mbit"}),
	}
	outcomes, err := RunPlannedActions("lab", "gnb-0", plans, RunOptions{})
	if err != nil || len(*scripts) != 1 || *batches != 0 {
		t.Fatalf("one script and no batch of its own: %d scripts, %d batches, %v", len(*scripts), *batches, err)
	}
	if lines := strings.Split(strings.TrimSpace((*scripts)[0]), "\n"); len(lines) != 3 || !strings.Contains(lines[0], "'handle' '7008:' 'netem' 'delay' '4ms' 'rate' '300kbit'") {
		t.Errorf("the script: %q", (*scripts)[0])
	}
	if !outcomes[0].Ran || outcomes[0].Err != nil || !outcomes[2].Ran || outcomes[2].Err != nil {
		t.Errorf("the actions around a failed one still stand: %+v %+v", outcomes[0], outcomes[2])
	}
	if e := outcomes[1].Err; e == nil || e.Error() != `command terminated with exit code 1: Cannot find device "eth9"` {
		t.Errorf("the failed one says so in a single action's words: %v", e)
	}
}

func TestTCGroupBoundaries(t *testing.T) {
	scripts, batches := fakeTC(t)
	declared := tcPlan("eth2", &types.TCParamEntry{Delay: "1ms"})
	declared.Commands, declared.Declared = nil, true
	plans := []PlannedAction{
		tcPlan("eth1", &types.TCParamEntry{Delay: "1ms"}),
		declared,
		tcPlan("eth3", &types.TCParamEntry{Delay: "1ms"}),
		tcPlan("eth4", &types.TCParamEntry{Delay: "1ms"}),
	}
	outcomes, err := RunPlannedActions("lab", "a-0", plans, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// eth1 alone keeps its batch, the declared one runs nothing, eth3 and
	// eth4 share a script.
	if *batches != 1 || len(*scripts) != 1 || strings.Count((*scripts)[0], batchMarker) != 2 {
		t.Errorf("%d batches, scripts %q", *batches, *scripts)
	}
	if outcomes[1].Output != declaredShapingOutput {
		t.Errorf("the declared one: %+v", outcomes[1])
	}
	for i, o := range outcomes {
		if !o.Ran || o.Err != nil {
			t.Errorf("action %d: %+v", i, o)
		}
	}
	if tcGroupEnd(plans, 1) != 1 || tcGroupEnd(plans, 2) != 4 {
		t.Errorf("a group ends at a declared action and at the end: %d %d", tcGroupEnd(plans, 1), tcGroupEnd(plans, 2))
	}
}

// A script that never reached its actions, as on a pod whose exec failed,
// fails every action of the group.
func TestTCGroupExecError(t *testing.T) {
	fakeTC(t)
	executor.RunTCScriptHook = func(string, string, string) (string, string, error) {
		return "", "boom", fmt.Errorf("exec failed")
	}
	plans := []PlannedAction{tcPlan("eth1", &types.TCParamEntry{Delay: "1ms"}), tcPlan("eth2", &types.TCParamEntry{Delay: "1ms"})}
	outcomes, err := RunPlannedActions("lab", "a-0", plans, RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range outcomes {
		if !o.Ran || o.Err == nil || !strings.Contains(o.Err.Error(), "exec failed: boom") {
			t.Errorf("action %d: %+v", i, o)
		}
	}
}

// An error the caller aborts on, as a replay does while a guest is not up,
// stops at the group and comes back, with the actions left as not run.
func TestTCGroupAbort(t *testing.T) {
	fakeTC(t)
	executor.RunTCScriptHook = func(string, string, string) (string, string, error) {
		return "", "", fmt.Errorf("not up yet")
	}
	plans := []PlannedAction{tcPlan("eth1", &types.TCParamEntry{Delay: "1ms"}), tcPlan("eth2", &types.TCParamEntry{Delay: "1ms"})}
	outcomes, err := RunPlannedActions("lab", "a-0", plans, RunOptions{Abort: func(error) bool { return true }})
	if err == nil || !strings.Contains(err.Error(), "not up yet") {
		t.Fatalf("the error must come back: %v", err)
	}
	if outcomes[0].Ran || outcomes[0].Err == nil || outcomes[1].Ran || outcomes[1].Err != nil {
		t.Errorf("the first carries the error, the second is left alone: %+v %+v", outcomes[0], outcomes[1])
	}
}
