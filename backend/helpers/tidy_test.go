package helpers

import (
	"errors"
	"slices"
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/executor"
)

type tidyDriver struct{ rows [][]string }

func (d tidyDriver) TidyCommands(string, string) [][]string { return d.rows }

type tidyRun struct {
	executor.CommandExecutor
	ran [][]string
	err error
}

func (r *tidyRun) ExecCommandAndGet(pod, namespace string, command executor.Command) (string, error) {
	r.ran = append(r.ran, command.Args)
	return "", r.err
}

func TestTidyGoesOnceAfterSomethingWasCleared(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	run := &tidyRun{}
	prev := tidyExecutor
	tidyExecutor = func(any) (executor.CommandExecutor, error) { return run, nil }
	t.Cleanup(func() { tidyExecutor = prev })
	d := tidyDriver{rows: [][]string{{"delete protocols static"}, {"delete nat"}}}

	if w := Tidy("lab", "r1-0", d, false); w != nil || len(run.ran) != 0 {
		t.Errorf("nothing cleared, nothing tidied: %v %v", w, run.ran)
	}
	if w := Tidy("lab", "r1-0", struct{}{}, true); w != nil || len(run.ran) != 0 {
		t.Errorf("a driver that tidies nothing: %v %v", w, run.ran)
	}
	if w := Tidy("lab", "r1-0", tidyDriver{}, true); w != nil || len(run.ran) != 0 {
		t.Errorf("a node with nothing left empty: %v %v", w, run.ran)
	}
	if w := Tidy("lab", "r1-0", d, true); w != nil || len(run.ran) != 1 || !slices.Equal(run.ran[0], []string{"delete protocols static", "delete nat"}) {
		t.Errorf("what was left goes in one run: %v %v", w, run.ran)
	}
	run.err = errors.New("commit failed")
	w := Tidy("lab", "r1-0", d, true)
	if len(w) != 1 || w[0].Kind != "configuration_not_tidied" || w[0].Node != "r1-0" || !strings.Contains(w[0].Detail, "commit failed") {
		t.Errorf("a refusal is a warning and no more: %+v", w)
	}
	for action, clears := range map[string]bool{"remove_static_route": true, "add_static_route": false, "ospf_remove_network": true, "custom": false, "no_such_action": false} {
		if ClearsState(action) != clears {
			t.Errorf("%s clears a state: %v", action, !clears)
		}
	}
}
