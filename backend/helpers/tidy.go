package helpers

import (
	"fmt"

	"kubendt/actions"
	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/types"
)

// ClearsState says whether an action takes back what another wrote.
func ClearsState(actionType string) bool {
	d, ok := actions.Lookup(actionType)
	return ok && d.Clears
}

// tidyExecutor resolves the executor a driver's own commands go through, a
// variable so the tests run none.
var tidyExecutor = func(driver any) (executor.CommandExecutor, error) {
	exec, _, err := executor.ResolveForDriver(driver)
	return exec, err
}

// Tidy runs, once a pod's actions are done and one of them cleared a state,
// what its driver says the node still keeps of them. The actions stand
// whatever comes of it: a failure is a warning.
func Tidy(namespace, pod string, driver any, cleared bool) []types.Warning {
	tidier, ok := driver.(drivers_meta.Tidier)
	if !ok || !cleared {
		return nil
	}
	commands := tidier.TidyCommands(namespace, pod)
	if len(commands) == 0 {
		return nil
	}
	var args []string
	for _, row := range commands {
		args = append(args, row...)
	}
	exec, err := tidyExecutor(driver)
	if err == nil {
		_, err = exec.ExecCommandAndGet(pod, namespace, executor.NewArgsCommand(args))
	}
	if err != nil {
		applog.Warnf("What the undos left empty on %s/%s stays: %v", namespace, pod, err)
		return []types.Warning{{Node: pod, Kind: "configuration_not_tidied",
			Detail: fmt.Sprintf("the configuration was taken away, and %d nodes it left empty stay in the node's config: %v", len(commands), err)}}
	}
	applog.Infof("%d nodes the undos left empty taken out of %s/%s", len(commands), namespace, pod)
	return nil
}
