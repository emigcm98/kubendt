package drivers_base

import (
	"testing"

	caps "kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
)

// A driver still being written is registered only when asked for. First in
// the file on purpose: the tests below register it for their own checks, and
// the registry keeps what it is given.
func TestExperimentalDriversStayOutUnlessAsked(t *testing.T) {
	t.Setenv(ExperimentalDriversEnv, "")
	RegisterAllDrivers()
	stable := len(drivers_registry.ListAll())
	if stable != 12 {
		t.Fatalf("expected the twelve finished drivers, got %d", stable)
	}
	// No driver is being written right now, so asking for them adds none.
	t.Setenv(ExperimentalDriversEnv, "true")
	RegisterAllDrivers()
	if got := len(drivers_registry.ListAll()); got != stable {
		t.Errorf("with %s=true there are %d drivers, and none is unfinished", ExperimentalDriversEnv, got)
	}
}

// TestRegisterAllDriversSatisfyContract ensures every real driver registers
// without tripping the per-type capability contract enforced in Register (which
// panics on violation), and pins the minimums: all drivers speak L2, routers
// and hosts speak L3, switches provide bridge ops. Minimums, not limits: a
// switch may also route (an SVI on a VLAN).
func TestRegisterAllDriversSatisfyContract(t *testing.T) {
	// Register panics on a contract violation; a clean call is itself the
	// baseline assertion. The unfinished drivers are held to it as well.
	RegisterAllDrivers()
	registerExperimental()

	for _, d := range drivers_registry.ListAll() {
		inst, err := drivers_registry.NewByName(d.Name)
		if err != nil {
			t.Fatalf("driver %q registered but NewByName failed: %v", d.Name, err)
		}

		if _, ok := inst.(caps.L2Capable); !ok {
			t.Errorf("driver %q (type %s) must be L2Capable", d.Name, d.Type)
		}

		_, isL3 := inst.(caps.L3Capable)
		_, isSwitch := inst.(caps.SwitchCapable)

		switch d.Type {
		case "router", "host":
			if !isL3 {
				t.Errorf("driver %q (type %s) must be L3Capable", d.Name, d.Type)
			}
		case "switch":
			if !isSwitch {
				t.Errorf("driver %q (type switch) must be SwitchCapable", d.Name)
			}
		default:
			t.Errorf("driver %q has unexpected type %q", d.Name, d.Type)
		}
	}
}

// TestLiveLinksPerDriver pins which nodes take a link added or removed while
// they run: a guest VM whose image cannot give it a NIC, a NOS that maps its
// interfaces at start and a router process that binds them then do not. A VyOS guest does, through its image's
// helper, which is why it attaches, releases and is probed.
func TestLiveLinksPerDriver(t *testing.T) {
	RegisterAllDrivers()
	registerExperimental()
	notLive := map[string]bool{"EXOSSwitchDriver": true, "XRDRouterDriver": true, "FreeRtrRouterDriver": true}
	for _, d := range drivers_registry.ListAll() {
		inst, err := drivers_registry.NewByName(d.Name)
		if err != nil {
			t.Fatalf("driver %q: %v", d.Name, err)
		}
		if got := drivers_meta.TakesLinksLive(inst); got == notLive[d.Name] {
			t.Errorf("driver %q takes links live: %v", d.Name, got)
		}
		rp, _ := inst.(drivers_meta.RuntimeProvider)
		if rp == nil || rp.Runtime() != drivers_meta.RuntimeQEMU || notLive[d.Name] {
			continue
		}
		// A guest that takes links live has to say how, and on which image.
		_, attaches := inst.(drivers_meta.InterfaceAttacher)
		_, releases := inst.(drivers_meta.InterfaceReleaser)
		_, probed := inst.(drivers_meta.LiveLinksProber)
		if !attaches || !releases || !probed {
			t.Errorf("guest driver %q takes links live without attach (%v), release (%v) or probe (%v)", d.Name, attaches, releases, probed)
		}
	}
}
