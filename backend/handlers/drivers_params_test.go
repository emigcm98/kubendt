package handlers

import (
	"reflect"
	"testing"

	drivers "kubendt/drivers"
	helpers "kubendt/helpers"
)

// GET /drivers says what each parameter takes: a closed set, a range, and
// the set a driver gives of its own.
func TestDriverParamsSayWhatTheyTake(t *testing.T) {
	drivers.RegisterAllDrivers()
	param := func(driver, action, name string) ParamInfo {
		t.Helper()
		caps, err := helpers.ResolveDriverCaps(driver)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range driverCapsToResponse(caps).Capabilities {
			for _, m := range c.Methods {
				if m.Name != action {
					continue
				}
				for _, p := range m.Params {
					if p.Name == name {
						return p
					}
				}
			}
		}
		t.Fatalf("%s has no %s.%s", driver, action, name)
		return ParamInfo{}
	}
	if p := param("FRRRouterDriver", "ospf_set_network_type", "network_type"); !reflect.DeepEqual(p.Choices, []string{"broadcast", "non-broadcast", "point-to-multipoint", "point-to-point"}) {
		t.Errorf("a closed set: %+v", p)
	}
	if p := param("FRRRouterDriver", "ospf_set_cost", "cost"); p.Min == nil || p.Max == nil || *p.Min != 1 || *p.Max != 65535 {
		t.Errorf("a range: %+v", p)
	}
	if p := param("FRRRouterDriver", "ospf_set_cost", "iface"); p.Choices != nil || p.Min != nil || p.Max != nil || p.Hint != "" {
		t.Errorf("a field that takes anything says nothing: %+v", p)
	}
	if p := param("FRRRouterDriver", "bfd_set_profile", "transmit_interval"); p.Hint != "milliseconds" {
		t.Errorf("a hint: %+v", p)
	}
	if p := param("FRRRouterDriver", "rip_redistribute", "family"); !reflect.DeepEqual(p.Choices, []string{"4", "6"}) {
		t.Errorf("the address family: %+v", p)
	}
	// A bridge's modes are the driver's own.
	linux, ovs := param("LinuxSwitchDriver", "stp_enable", "mode"), param("OpenVSwitchDriver", "stp_enable", "mode")
	if len(linux.Choices) == 0 || len(ovs.Choices) == 0 {
		t.Errorf("the modes of a bridge: linux %v, ovs %v", linux.Choices, ovs.Choices)
	}
}

// GET /drivers says which action takes each one back, and which are undos.
func TestDriverActionsSayTheirUndo(t *testing.T) {
	drivers.RegisterAllDrivers()
	caps, err := helpers.ResolveDriverCaps("FRRRouterDriver")
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]MethodInfo{}
	for _, c := range driverCapsToResponse(caps).Capabilities {
		for _, m := range c.Methods {
			methods[m.Name] = m
		}
	}
	for action, undo := range map[string]string{"set_ip": "remove_ip", "set_default_route": "remove_default_route", "ospf_add_network": "ospf_remove_network", "set_mac": "", "remove_ip": ""} {
		if got := methods[action].Undo; got != undo {
			t.Errorf("%s is undone by %q, want %q", action, got, undo)
		}
	}
	if !methods["remove_ip"].IsUndo || methods["set_ip"].IsUndo {
		t.Errorf("which ones undo: remove_ip %v, set_ip %v", methods["remove_ip"].IsUndo, methods["set_ip"].IsUndo)
	}
}
