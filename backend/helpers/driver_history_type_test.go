package helpers_test

import (
	"testing"

	"kubendt/helpers"
)

// History rows in running clusters name their driver this way and are
// matched on it, so a driver that moves or is renamed in Go keeps its line.
func TestHistoryDriverTypeKeepsTheStoredNames(t *testing.T) {
	want := map[string]string{
		"HostDriver":             "*drivers.HostDriver",
		"FaucetControllerDriver": "*drivers.FaucetControllerDriver",
		"LinuxSwitchDriver":      "*drivers.LinuxSwitchDriver",
		"OpenVSwitchDriver":      "*drivers.OpenVSwitchDriver",
		"P4SwitchDriver":         "*drivers.P4SwitchDriver",
		"LinuxRouterDriver":      "*drivers.LinuxRouterDriver",
		"FRRRouterDriver":        "*drivers.FRRRouterDriver",
		"VyOSRouterDriver":       "*drivers.VyOSRouterDriver",
		"OpenWrtRouterDriver":    "*drivers.OpenWrtRouterDriver",
		"FreeRtrRouterDriver":    "*drivers.FreeRtrRouterDriver",
		"EXOSSwitchDriver":       "*drivers.EXOSSwitchDriver",
		"XRDRouterDriver":        "*drivers.XRDRouterDriver",
	}
	if len(want) != len(plannedDrivers) {
		t.Fatalf("%d names pinned for %d drivers", len(want), len(plannedDrivers))
	}
	for _, name := range plannedDrivers {
		if got := helpers.HistoryDriverType(loadDriver(t, name)); got != want[name] {
			t.Errorf("%s is %q in the history, want %q", name, got, want[name])
		}
	}
}
