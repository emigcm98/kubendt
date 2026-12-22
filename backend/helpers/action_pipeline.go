package helpers

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

// PlannedAction is one action resolved for a pod: the executor it runs
// through and its commands, or the reason it cannot run. Skip marks an
// action that is reported but not run, a duplicate for instance.
type PlannedAction struct {
	Action   types.ActionEntry
	Flags    types.ActionFlags
	Desc     *actions.Descriptor // nil for an unknown action
	Executor string
	Exec     executor.CommandExecutor
	Commands [][]string
	// Container runs the kubectl commands: the pod's own when empty, its
	// toolbox when the image lacks the netns tool the action needs.
	Container    string
	Precondition *Precondition
	Skip         string
	Err          error
	// Declared marks a qdisc action whose shaping the link's Topology
	// declares: it succeeds with nothing to run, and is persisted as usual.
	Declared bool
	// AtTurn is what the driver settles from what only the node can tell,
	// read when the action's turn comes and not when it is planned: what ran
	// ahead of it is then in what the node shows. It takes the planned
	// commands and gives the ones to run.
	AtTurn func(planned [][]string) ([][]string, error)
}

// Precondition is what the action's capability needs on the pod, checked
// right before its commands: a command that exits 0 when the need is met,
// and the message the action fails with otherwise. With no message the
// command says why itself, as one that looks at more than one thing does.
type Precondition struct {
	Command []string
	Failure string
}

// preconditionRC is the exit status the guard leaves, so the batch parser
// reports the message as the error rather than an exit status.
const preconditionRC = 96

// The check runs in a subshell so its exit ends the action, not the script.
func preconditionGuard(pc *Precondition) string {
	rc := strconv.Itoa(preconditionRC)
	if pc.Failure == "" {
		return "( " + shellJoin(pc.Command) + " || exit " + rc + "; )"
	}
	return "( " + shellJoin(pc.Command) + " || { echo " + shellQuote(pc.Failure) + "; exit " + rc + "; }; )"
}

// CommandStrings renders the commands the way the executor runs them, for
// reports and logs.
func (p PlannedAction) CommandStrings() []string {
	if len(p.Commands) == 0 {
		return nil
	}
	structured := executor.CommandsFromLegacyForExecutor(p.Commands, p.Executor)
	out := make([]string, 0, len(structured))
	for _, cmd := range structured {
		out = append(out, cmd.String())
	}
	return out
}

// PlanActions resolves every action of a pod. A planning failure is recorded
// on its item and never stops the rest. driverErr says why the pod has no
// driver, only universal actions run without one.
func PlanActions(namespace, podName string, driver any, driverErr error, acts []types.ActionEntry) []PlannedAction {
	out := make([]PlannedAction, 0, len(acts))
	for _, a := range acts {
		p := PlannedAction{Action: a, Flags: ResolveActionFlags(a)}
		p.Desc, _ = actions.Lookup(a.Type)
		if driverErr != nil && (p.Desc == nil || !p.Desc.Universal) {
			p.Err = fmt.Errorf("no driver for pod '%s': %v", podName, driverErr)
			out = append(out, p)
			continue
		}
		execName, commands, err := ResolveDriverExecutionPlanForPod(namespace, podName, driver, a)
		if err == nil && p.Desc != nil && p.Desc.RemovesIface {
			commands, err = leavingConfig(namespace, podName, driver, p.Desc.StateKey(a), commands)
		}
		if err == nil && commands == nil {
			err = fmt.Errorf("action %q produced no commands", a.Type)
		}
		if err == nil {
			p.AtTurn = atTurn(namespace, podName, driver, a)
		}
		if err == nil {
			p.Exec, err = executor.Get(execName)
		}
		p.Executor = execName
		p.Commands = commands
		p.Err = err
		if err == nil && execName == executor.DefaultExecutorName && p.Desc != nil {
			if pc, ok := driver.(drivers_meta.CapabilityPrecondition); ok {
				if cmd, failure, has := pc.CapabilityPrecondition(p.Desc.Capability, a); has {
					p.Precondition = &Precondition{Command: cmd, Failure: failure}
					// Outside the batch the guard is the action's first command.
					if p.Flags.Get {
						p.Commands = append([][]string{{"sh", "-c", preconditionGuard(p.Precondition)}}, p.Commands...)
					}
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// atTurn is what a driver leaves for the action's turn, nil for most: a
// reader builds the commands from its node, a sweeper adds to the planned.
func atTurn(namespace, pod string, driver any, a types.ActionEntry) func([][]string) ([][]string, error) {
	if reader, ok := driver.(drivers_meta.NodeReader); ok && reader.ReadsNode(a) {
		return func([][]string) ([][]string, error) { return reader.CommandsFromNode(namespace, pod, a) }
	}
	if sweeper, ok := driver.(drivers_meta.LeftoverSweeper); ok && sweeper.LeavesLeftovers(a) {
		return func(planned [][]string) ([][]string, error) {
			return append(planned, sweeper.LeftoverCommands(namespace, pod, a)...), nil
		}
	}
	return nil
}

// leavingConfig puts ahead of an action that deletes an interface what takes
// it out of the rest of the node's config, read from the node. What cannot go
// refuses the action: a VyOS commit that fails past the delete is not undone.
func leavingConfig(namespace, pod string, driver any, iface string, commands [][]string) ([][]string, error) {
	forgetter, ok := driver.(drivers_meta.InterfaceForgetter)
	if !ok {
		return commands, nil
	}
	forget, err := forgetter.ForgetInterfaceCommands(namespace, pod, []string{iface})
	if err != nil {
		return nil, fmt.Errorf("%s cannot be removed: %w", iface, err)
	}
	return append(forget, commands...), nil
}

// RoutesLeaveWithInterfaces puts, ahead of each planned action that deletes
// an interface, what takes the routes that went with it, by name or through
// the subnets of its addresses, out of a node that keeps its routes beyond
// the kernel: the history forgets them with the interface, and the node
// would go on holding them. ops is the pod's history.
func RoutesLeaveWithInterfaces(namespace, pod string, driver any, plans []PlannedAction, ops []PersistedDriverOperation) {
	if !drivers_meta.KeepsStaticRoutes(driver) {
		return
	}
	for i := range plans {
		p := &plans[i]
		if p.Err != nil || p.Desc == nil || !p.Desc.RemovesIface {
			continue
		}
		gone := removedBy(p.Action, ops)
		kept := keptSubnets(ops, gone)
		var forgotten []Forgotten
		for _, op := range ops {
			if a := opAction(op); routeLost(a, gone, kept) {
				forgotten = append(forgotten, Forgotten{Action: a})
			}
		}
		var ahead [][]string
		for _, undo := range routeUndos(forgotten) {
			_, commands, err := ResolveDriverExecutionPlanForPod(namespace, pod, driver, undo)
			if late := atTurn(namespace, pod, driver, undo); err == nil && late != nil {
				commands, err = late(commands)
			}
			if err == nil {
				ahead = append(ahead, commands...)
			}
		}
		p.Commands = append(ahead, p.Commands...)
	}
}

// ActionOutcome is what running one planned action produced. Ran is false
// for an action that was skipped, failed to plan, or was left untouched
// after an abort.
type ActionOutcome struct {
	Ran    bool
	Output string
	Err    error
}

// RunOptions tunes the execute phase for its caller.
type RunOptions struct {
	// Exec wraps every command execution, for retries. nil runs it once.
	Exec func(run func() error) error
	// Abort says which execution error stops the run. The action it hit is
	// reported as not run with that error, the ones after it are left alone,
	// and the error comes back from RunPlannedActions.
	Abort func(error) bool
}

// RunPlannedActions executes planned actions in order and returns one
// outcome per action. Consecutive actions that share a batchable executor
// (a guest commit) and capture no output go as one command, so a run of
// VyOS actions is one commit; consecutive kubectl actions go as one shell
// script, and so do consecutive tc ones, so a configure or a replay is one
// exec per pod. An action stops at its first failing command.
func RunPlannedActions(namespace, podName string, plans []PlannedAction, opts RunOptions) ([]ActionOutcome, error) {
	exec := opts.Exec
	if exec == nil {
		exec = func(run func() error) error { return run() }
	}
	outcomes := make([]ActionOutcome, len(plans))
	for i := range plans {
		outcomes[i].Err = plans[i].Err
	}
	// Where each kubectl action runs: the pod, or its toolbox when the image
	// lacks the netns tool the action needs. Decided here, at run time, so
	// planning never touches the cluster.
	for i := range plans {
		p := &plans[i]
		if p.Err != nil || p.Skip != "" || p.Declared || p.Executor != executor.DefaultExecutorName {
			continue
		}
		class := toolClassOfRows(p.Commands)
		if class == toolNone {
			continue
		}
		c, err := NetnsContainer(namespace, podName, class)
		if err != nil {
			p.Err = fmt.Errorf("the pod has no %s and no toolbox could be injected: %w", toolProbe(class), err)
			outcomes[i].Err = p.Err
			continue
		}
		p.Container = c
	}

	i := 0
	for i < len(plans) {
		p := plans[i]
		if p.Skip != "" || p.Err != nil {
			i++
			continue
		}
		if p.Declared {
			outcomes[i] = ActionOutcome{Ran: true, Output: declaredShapingOutput}
			i++
			continue
		}
		// Its turn has come: what ran ahead of it is in what the node shows.
		// No group below takes in a later action that still has to read it.
		if p.AtTurn != nil {
			commands, err := p.AtTurn(p.Commands)
			plans[i].AtTurn = nil
			if err != nil {
				if opts.Abort != nil && opts.Abort(err) {
					outcomes[i].Err = err
					return outcomes, err
				}
				applog.Errorf("%s on %s/%s: %v", p.Action.Type, namespace, podName, err)
				outcomes[i] = ActionOutcome{Ran: true, Err: err}
				i++
				continue
			}
			plans[i].Commands = commands
			p = plans[i]
			// The node already holds what the action asks for.
			if len(commands) == 0 {
				outcomes[i] = ActionOutcome{Ran: true}
				i++
				continue
			}
		}

		if executor.BatchableExecutors[p.Executor] && !p.Flags.Get {
			j := i
			var allArgs []string
			for j < len(plans) {
				gp := plans[j]
				if gp.Skip != "" || gp.Err != nil || gp.Executor != p.Executor || gp.Flags.Get || gp.AtTurn != nil {
					break
				}
				for _, row := range gp.Commands {
					allArgs = append(allArgs, row...)
				}
				j++
			}
			var output string
			execErr := exec(func() error {
				var err error
				output, err = p.Exec.ExecCommandAndGet(podName, namespace, executor.NewArgsCommand(allArgs))
				return err
			})
			if output != "" {
				applog.Debugf("Batch exec output [%s] pod=%s:\n%s", p.Executor, podName, output)
			}
			if execErr != nil && opts.Abort != nil && opts.Abort(execErr) {
				outcomes[i].Err = execErr
				return outcomes, execErr
			}
			for k := i; k < j; k++ {
				outcomes[k] = ActionOutcome{Ran: true, Err: execErr}
				if execErr != nil {
					applog.Errorf("%s on %s/%s: %v", plans[k].Action.Type, namespace, podName, execErr)
				}
			}
			i = j
			continue
		}

		// Consecutive tc actions go as one script too, where the pod's tc
		// is. One alone keeps its own batch, which needs no sh.
		if j := tcGroupEnd(plans, i); j-i > 1 {
			var output string
			execErr := exec(func() error {
				var err error
				output, err = p.Exec.ExecCommandAndGet(podName, namespace, executor.NewLineCommand(shellScript(plans[i:j])))
				return err
			})
			if execErr != nil && opts.Abort != nil && opts.Abort(execErr) {
				outcomes[i].Err = execErr
				return outcomes, execErr
			}
			results := parseShellScript(output, j-i)
			for k := i; k < j; k++ {
				err := execErr
				if err == nil {
					err = results[k-i].tcErr()
				}
				outcomes[k] = ActionOutcome{Ran: true, Output: results[k-i].Output, Err: err}
				if err != nil {
					outcomes[k].Output = ""
					applog.Errorf("%s on %s/%s: %v", plans[k].Action.Type, namespace, podName, err)
				}
			}
			i = j
			continue
		}

		if p.Executor == executor.DefaultExecutorName && !p.Flags.Get {
			j := i
			for j < len(plans) {
				gp := plans[j]
				if gp.Skip != "" || gp.Err != nil || gp.Executor != p.Executor || gp.Flags.Get || gp.Container != p.Container || gp.AtTurn != nil {
					break
				}
				j++
			}
			var output string
			execErr := exec(func() error {
				var err error
				cmd := executor.NewArgsCommand([]string{"sh", "-c", shellScript(plans[i:j])})
				cmd.Container = p.Container
				output, err = p.Exec.ExecCommandAndGet(podName, namespace, cmd)
				return err
			})
			if execErr != nil {
				if opts.Abort != nil && opts.Abort(execErr) {
					outcomes[i].Err = execErr
					return outcomes, execErr
				}
				for k := i; k < j; k++ {
					outcomes[k] = ActionOutcome{Ran: true, Err: execErr}
					applog.Errorf("%s on %s/%s: %v", plans[k].Action.Type, namespace, podName, execErr)
				}
				i = j
				continue
			}
			results := parseShellScript(output, j-i)
			for k := i; k < j; k++ {
				r := results[k-i]
				outcomes[k] = ActionOutcome{Ran: true, Output: r.Output, Err: r.err()}
				if r.err() != nil {
					applog.Errorf("%s on %s/%s: %v", plans[k].Action.Type, namespace, podName, r.err())
				}
			}
			i = j
			continue
		}

		var outputs []string
		var actionErr error
		for _, cmd := range executor.CommandsFromLegacyForExecutor(p.Commands, p.Executor) {
			cmd.Container = p.Container
			var output string
			execErr := exec(func() error {
				var err error
				if p.Flags.Get {
					output, err = p.Exec.ExecCommandAndGet(podName, namespace, cmd)
				} else {
					err = p.Exec.ExecCommand(podName, namespace, cmd)
				}
				return err
			})
			if execErr != nil {
				if opts.Abort != nil && opts.Abort(execErr) {
					outcomes[i].Err = execErr
					return outcomes, execErr
				}
				applog.Errorf("%s on %s/%s: %v", p.Action.Type, namespace, podName, execErr)
				actionErr = execErr
				break
			}
			if out := strings.TrimSpace(output); out != "" {
				outputs = append(outputs, out)
			}
		}
		outcomes[i] = ActionOutcome{Ran: true, Output: strings.Join(outputs, "\n"), Err: actionErr}
		i++
	}
	return outcomes, nil
}

// Consecutive kubectl actions of a pod run as one shell script, one exec
// instead of one per command (each exec is a round trip to the API server
// and the kubelet). The commands of an action run in order and stop at the
// first failure, as they do one by one, and a marker after each action
// carries its index and exit status so the outcomes come apart again. The
// pod's sh is part of the baseline every node image has.

const batchMarker = "__kubendt_rc__"

// shellJoin quotes an argv for sh, with the tool runner's shellQuote.
func shellJoin(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = shellQuote(a)
	}
	return strings.Join(words, " ")
}

func shellScript(plans []PlannedAction) string {
	var b strings.Builder
	for k, p := range plans {
		cmds := make([]string, 0, len(p.Commands)+1)
		if p.Precondition != nil {
			cmds = append(cmds, preconditionGuard(p.Precondition))
		}
		for _, row := range p.Commands {
			if len(row) > 0 {
				cmds = append(cmds, shellJoin(row))
			}
		}
		if len(cmds) == 0 {
			cmds = []string{"true"}
		}
		fmt.Fprintf(&b, "{ %s; } 2>&1; echo \"%s %d $?\"\n", strings.Join(cmds, " && "), batchMarker, k)
	}
	return b.String()
}

// tcGroupEnd is where the run of tc actions that starts at i ends: the ones
// that run in the pod one after another, with nothing declared, skipped or
// read in between.
func tcGroupEnd(plans []PlannedAction, i int) int {
	j := i
	for j < len(plans) {
		p := plans[j]
		if p.Executor != executor.TCUniversalExecutorName || p.Skip != "" || p.Err != nil || p.Declared || p.Flags.Get || p.AtTurn != nil {
			break
		}
		j++
	}
	return j
}

// batchResult is what one action of the script produced.
type batchResult struct {
	Output string
	RC     int
	Seen   bool
}

func (r batchResult) err() error {
	switch {
	case !r.Seen:
		return errors.New("exec error: the action left no result in the batch")
	case r.RC == 0:
		return nil
	case r.RC == preconditionRC && r.Output != "":
		return errors.New(r.Output)
	case r.RC == 127:
		if prog := executor.MissingProgram(r.Output); prog != "" {
			return fmt.Errorf("'%s' is not in the pod's image: add it to the image or install it from the node's commands (%s)", prog, r.Output)
		}
	}
	return fmt.Errorf("exec error: exit status %d | output: %s", r.RC, r.Output)
}

// tcErr is err in the words a tc action alone fails with.
func (r batchResult) tcErr() error {
	if !r.Seen || r.RC == 0 {
		return r.err()
	}
	return fmt.Errorf("command terminated with exit code %d: %s", r.RC, r.Output)
}

// parseShellScript splits the script's output back into one result per
// action, by the marker lines.
func parseShellScript(out string, n int) []batchResult {
	res := make([]batchResult, n)
	var cur []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == batchMarker {
			k, errK := strconv.Atoi(f[1])
			rc, errRC := strconv.Atoi(f[2])
			if errK == nil && errRC == nil && k >= 0 && k < n {
				res[k] = batchResult{Output: strings.TrimSpace(strings.Join(cur, "\n")), RC: rc, Seen: true}
				cur = nil
				continue
			}
		}
		cur = append(cur, line)
	}
	return res
}
