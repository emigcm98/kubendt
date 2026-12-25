package helpers

import (
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/types"
)

type consoleDriver struct{}

func (consoleDriver) Shells() []drivers_meta.ShellSpec {
	return []drivers_meta.ShellSpec{{Mode: "cli", Label: "vendor CLI", Command: []string{"cli"}}}
}

func modes(shells []drivers_meta.ShellSpec) string {
	out := []string{}
	for _, s := range shells {
		out = append(out, s.Mode)
	}
	return strings.Join(out, ",")
}

func TestShellsFor(t *testing.T) {
	if got := modes(shellsFor(struct{}{}, false, false)); got != "sh,toolbox" {
		t.Errorf("a plain container has the pod shell and the toolbox's, got %s", got)
	}
	if got := modes(shellsFor(struct{}{}, true, false)); got != "sh,serial,toolbox" {
		t.Errorf("a container that asked for the console keeps the toolbox shell, got %s", got)
	}
	if got := modes(shellsFor(struct{}{}, true, true)); got != "sh,serial" {
		t.Errorf("a guest VM has no toolbox shell, got %s", got)
	}
	if got := modes(shellsFor(consoleDriver{}, false, true)); got != "sh,cli" {
		t.Errorf("a container with its own dataplane has neither the console nor the toolbox shell, got %s", got)
	}
	if got := modes(shellsFor(consoleDriver{}, false, false)); got != "sh,cli,toolbox" {
		t.Errorf("a driver adds what it declares, got %s", got)
	}
	shells := shellsFor(consoleDriver{}, true, true)
	if DefaultShell(shells).Mode != "serial" {
		t.Errorf("auto opens the serial console when there is one")
	}
	if DefaultShell(shellsFor(consoleDriver{}, false, false)).Mode != "sh" {
		t.Errorf("auto opens the pod shell otherwise")
	}
	if s, ok := FindShell(shells, "cli"); !ok || strings.Join(s.Command, " ") != "cli" {
		t.Errorf("a declared mode is found with its command, got %v %v", s, ok)
	}
	if _, ok := FindShell(shells, "vtysh"); ok {
		t.Errorf("an undeclared mode is not found")
	}
	if _, ok := FindShell(shells, "toolbox"); ok {
		t.Errorf("a guest VM does not take the toolbox mode")
	}
	// The toolbox shell names its command, so the bash probe of the pod's
	// own container is never applied to it.
	if s, ok := FindShell(shellsFor(struct{}{}, false, false), "toolbox"); !ok || !s.Toolbox || len(s.Command) == 0 {
		t.Errorf("the toolbox shell runs its own command in the toolbox, got %+v %v", s, ok)
	}
}

// A container whose driver says its terminal is its node's console is
// attached to as a VM is, without the topology asking.
func TestNodeShellMode(t *testing.T) {
	drivers_base.RegisterAllDrivers()
	for name, c := range map[string]struct {
		node types.NodeSpec
		want string
	}{
		"a plain container":                {types.NodeSpec{Driver: "FRRRouterDriver"}, "sh"},
		"a VM":                             {types.NodeSpec{Driver: "VyOSRouterDriver", Qemu: true}, "serial"},
		"a container that is its console":  {types.NodeSpec{Driver: "XRDRouterDriver"}, "serial"},
		"a container whose topology asks":  {types.NodeSpec{Driver: "HostDriver", ShellMode: " Serial "}, "serial"},
		"a node with no driver of its own": {types.NodeSpec{}, "sh"},
	} {
		if got := nodeShellMode(c.node); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	xrd, err := drivers_registry.NewByName("XRDRouterDriver")
	if err != nil {
		t.Fatal(err)
	}
	if got := modes(shellsFor(xrd, true, true)); got != "sh,serial,xr" {
		t.Errorf("an XRd node offers its console and its CLI, and no toolbox shell, got %s", got)
	}
}
