package actions

import (
	"fmt"
	"strings"
	"testing"

	"kubendt/types"
)

type pinger interface {
	Ping(iface, cidr string) [][]string
}

type fakeDriver struct{}

func (fakeDriver) Ping(iface, cidr string) [][]string { return [][]string{{"ping", iface, cidr}} }

type otherDriver struct{}

func init() {
	Register[pinger](
		Capability{ID: "PingCapable", Label: "Ping"},
		Action[pinger]{Type: "test_ping", Label: "Ping", Params: P(Iface, CIDR, Gateway.Optional(), ExternalPort.Optional(), Cost.Optional(), Priority.Optional()),
			Run: func(c pinger, a types.ActionEntry) ([][]string, error) { return c.Ping(a.Iface, a.CIDR), nil }},
		Action[pinger]{Type: "test_ping_eth0", Label: "Ping from eth0", Params: P(Iface), AllowProtectedIface: true,
			Run: func(c pinger, a types.ActionEntry) ([][]string, error) { return c.Ping(a.Iface, ""), nil }},
	)
	Register[any](
		Capability{ID: "test_universal", Label: "Universal"},
		Action[any]{Type: "test_echo", Label: "Echo", Params: P(Iface, Ifaces.Optional(), Executor), Executor: "kubectl", ExecutorFromRequest: true,
			Run: func(_ any, a types.ActionEntry) ([][]string, error) {
				return [][]string{append([]string{"echo", a.Iface}, a.Ifaces...)}, nil
			}},
	)
}

func TestValidate(t *testing.T) {
	d, _ := Lookup("test_ping")
	cases := []struct {
		name   string
		action types.ActionEntry
		want   string // substring of the error, empty for a valid request
	}{
		{"valid", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24"}, ""},
		{"bare address is a cidr", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1"}, ""},
		{"optional absent", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24", Gateway: ""}, ""},
		{"missing required", types.ActionEntry{Iface: "eth1"}, `missing required field "cidr"`},
		{"bad cidr", types.ActionEntry{Iface: "eth1", CIDR: "nope"}, `field "cidr" must be an address`},
		{"bad iface", types.ActionEntry{Iface: "eth/1", CIDR: "10.0.0.1/24"}, `field "iface"`},
		{"bad gateway", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24", Gateway: "router"}, `field "gateway" must be an IP`},
		{"port out of range", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24", ExternalPort: 70000}, `between 1 and 65535`},
		{"negative number", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24", Cost: -1}, `must not be negative`},
		{"zero through a pointer is present and fine", types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24", Priority: new(int)}, ""},
		{"protected iface", types.ActionEntry{Iface: "eth0", CIDR: "10.0.0.1/24"}, "protected interface eth0 (only test_ping_eth0)"},
	}
	for _, c := range cases {
		c.action.Type = "test_ping"
		err := d.Validate(c.action)
		if c.want == "" && err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: want error containing %q, got %v", c.name, c.want, err)
		}
	}
}

func TestProtectedIfaceAllowed(t *testing.T) {
	d, _ := Lookup("test_ping_eth0")
	if err := d.Validate(types.ActionEntry{Type: "test_ping_eth0", Iface: "eth0"}); err != nil {
		t.Errorf("eth0 should be allowed here, got %v", err)
	}
}

func TestSupportsAndRun(t *testing.T) {
	d, ok := Lookup("test_ping")
	if !ok {
		t.Fatal("test_ping not registered")
	}
	if !d.Supports(fakeDriver{}) || d.Supports(otherDriver{}) {
		t.Errorf("Supports should follow the interface")
	}
	cmds, err := d.Run(fakeDriver{}, types.ActionEntry{Iface: "eth1", CIDR: "10.0.0.1/24"})
	if err != nil || len(cmds) != 1 || strings.Join(cmds[0], " ") != "ping eth1 10.0.0.1/24" {
		t.Errorf("Run: got %v, %v", cmds, err)
	}
	if _, err := d.Run(otherDriver{}, types.ActionEntry{}); err == nil {
		t.Errorf("Run on a driver without the capability should fail")
	}
	if _, ok := Lookup("no_such_action"); ok {
		t.Errorf("unknown action found")
	}
}

func TestForDriver(t *testing.T) {
	ids := func(driver any) string {
		var out []string
		for _, c := range ForDriver(driver) {
			out = append(out, c.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(fakeDriver{}); got != "PingCapable,test_universal" {
		t.Errorf("ForDriver: got %v", got)
	}
	if got := ids(otherDriver{}); got != "test_universal" {
		t.Errorf("ForDriver on a driver without capabilities: got %v", got)
	}
}

func TestUniversal(t *testing.T) {
	d, _ := Lookup("test_echo")
	if !d.Universal || !d.Supports(nil) || !d.Supports(otherDriver{}) {
		t.Errorf("a capability declared against any must match every driver and none")
	}
	cmds, err := d.Run(nil, types.ActionEntry{Iface: "eth1"})
	if err != nil || strings.Join(cmds[0], " ") != "echo eth1" {
		t.Errorf("Run without a driver: got %v, %v", cmds, err)
	}
	if err := d.Validate(types.ActionEntry{Iface: "eth1", Executor: "nope"}); err == nil || !strings.Contains(err.Error(), `field "executor" must name a registered executor`) {
		t.Errorf("unknown executor should fail validation, got %v", err)
	}
	if err := d.Validate(types.ActionEntry{Iface: "eth1", Executor: "kubectl"}); err != nil {
		t.Errorf("a registered executor should pass, got %v", err)
	}
}

func TestMapInterfaces(t *testing.T) {
	d, _ := Lookup("test_echo")
	original := types.ActionEntry{Iface: "eth1", Ifaces: []string{"eth2", "eth3"}}
	mapped, err := d.MapInterfaces(original, func(name string) (string, error) { return "Gig-" + name, nil })
	if err != nil {
		t.Fatal(err)
	}
	if mapped.Iface != "Gig-eth1" || strings.Join(mapped.Ifaces, ",") != "Gig-eth2,Gig-eth3" {
		t.Errorf("mapped: %+v", mapped)
	}
	if original.Iface != "eth1" || strings.Join(original.Ifaces, ",") != "eth2,eth3" {
		t.Errorf("the request must stay untouched: %+v", original)
	}
	if _, err := d.MapInterfaces(original, func(name string) (string, error) { return "", fmt.Errorf("no map for %s", name) }); err == nil {
		t.Errorf("a mapping error must surface")
	}
}

func TestRegisterRejectsUnknownParam(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), `"nope"`) {
			t.Errorf("expected a panic naming the param, got %v", r)
		}
	}()
	Register[pinger](Capability{ID: "Bad"}, Action[pinger]{Type: "test_bad", Params: P(Param{Name: "nope"})})
}

type beeper interface{ Beep() [][]string }

type beeping struct{}

func (beeping) Beep() [][]string { return nil }

type declining struct{ beeping }

func (declining) Declines(capability string) bool { return capability == "decliner-test" }

// A driver that carries a capability's methods and declines it is not
// offered its actions or its reads, and one that does not decline is.
func TestADriverMayDeclineACapability(t *testing.T) {
	Register[beeper](Capability{ID: "decliner-test", Label: "Decline"}, Action[beeper]{Type: "decliner_test_beep", Label: "Beep",
		Run: func(c beeper, _ types.ActionEntry) ([][]string, error) { return c.Beep(), nil }})
	RegisterInspections[beeper]("decliner-test", Inspection[beeper]{ID: "decliner_test_read", Label: "Read",
		Run: func(beeper, string, string) ([]map[string]string, error) { return nil, nil }})
	d, _ := Lookup("decliner_test_beep")
	if !d.Supports(beeping{}) || d.Supports(declining{}) {
		t.Errorf("the action: plain %v, declining %v", d.Supports(beeping{}), d.Supports(declining{}))
	}
	in, _ := LookupInspection("decliner_test_read")
	if !in.Supports(beeping{}) || in.Supports(declining{}) {
		t.Errorf("the read: plain %v, declining %v", in.Supports(beeping{}), in.Supports(declining{}))
	}
}

type halfBeeping struct{ beeping }

func (halfBeeping) DeclinesAction(actionType string) string {
	if actionType == "decliner_test_honk" {
		return "it has no horn"
	}
	return ""
}

// A driver that leaves one action of a capability out keeps the others, and
// the one it leaves is not offered and says why.
func TestADriverMayDeclineOneAction(t *testing.T) {
	Register[beeper](Capability{ID: "decliner-test-one", Label: "Decline one"},
		Action[beeper]{Type: "decliner_test_toot", Label: "Toot", Run: func(c beeper, _ types.ActionEntry) ([][]string, error) { return c.Beep(), nil }},
		Action[beeper]{Type: "decliner_test_honk", Label: "Honk", Run: func(c beeper, _ types.ActionEntry) ([][]string, error) { return c.Beep(), nil }})
	toot, _ := Lookup("decliner_test_toot")
	honk, _ := Lookup("decliner_test_honk")
	if !toot.Supports(halfBeeping{}) || honk.Supports(halfBeeping{}) || !honk.Supports(beeping{}) {
		t.Errorf("toot %v, honk %v, honk on a plain driver %v", toot.Supports(halfBeeping{}), honk.Supports(halfBeeping{}), honk.Supports(beeping{}))
	}
	if why := honk.Declined(halfBeeping{}); why != "it has no horn" || toot.Declined(halfBeeping{}) != "" || honk.Declined(beeping{}) != "" {
		t.Errorf("the reason: %q", why)
	}
	offered := func(driver any) []string {
		var types []string
		for _, c := range ForDriver(driver) {
			if c.ID == "decliner-test-one" {
				for _, a := range c.Actions {
					types = append(types, a.Type)
				}
			}
		}
		return types
	}
	if got := offered(halfBeeping{}); len(got) != 1 || got[0] != "decliner_test_toot" {
		t.Errorf("offered to the driver that declines: %v", got)
	}
	if got := offered(beeping{}); len(got) != 2 {
		t.Errorf("offered to a plain driver: %v", got)
	}
}

type setter interface{ Set() [][]string }

func init() {
	none := func(setter, types.ActionEntry) ([][]string, error) { return nil, nil }
	family := func(a types.ActionEntry) string {
		if strings.Contains(a.Gateway, ":") || a.Family == "6" {
			return "6"
		}
		return "4"
	}
	Register[setter](
		Capability{ID: "UndoCapable", Label: "Undo"},
		Action[setter]{Type: "test_add_address", Params: P(Iface, CIDR, Cost.Optional()), State: "test_address", Key: func(a types.ActionEntry) string { return a.Iface + " " + a.CIDR }, Run: none},
		Action[setter]{Type: "test_remove_address", Params: P(Iface, CIDR), State: "test_address", Key: func(a types.ActionEntry) string { return a.Iface + " " + a.CIDR }, Clears: true, Run: none},
		Action[setter]{Type: "test_set_gateway", Params: P(Gateway), State: "test_gateway", Key: family, Run: none,
			Undo: func(a types.ActionEntry) types.ActionEntry {
				return types.ActionEntry{Type: "test_remove_gateway", Family: family(a)}
			}},
		Action[setter]{Type: "test_remove_gateway", Params: P(AddressFamily), State: "test_gateway", Key: family, Clears: true, Run: none},
		Action[setter]{Type: "test_set_mac", Params: P(Iface, MAC), State: "test_mac", Key: func(a types.ActionEntry) string { return a.Iface }, Run: none},
		Action[setter]{Type: "test_set_name", Params: P(Hostname), State: "test_name", Run: none},
		Action[setter]{Type: "test_remove_name", Params: P(Hostname, Iface), State: "test_name", Clears: true, Run: none},
	)
}

// The undo of an action is the one that clears its state on its key, with
// its own fields, or what the action builds when those do not say it.
func TestUndoOf(t *testing.T) {
	undo := func(a types.ActionEntry) (types.ActionEntry, bool) {
		d, _ := Lookup(a.Type)
		return d.UndoOf(a)
	}
	u, ok := undo(types.ActionEntry{Type: "test_add_address", Iface: "eth1", CIDR: "10.0.0.1/24", Cost: 5})
	if !ok || u.Type != "test_remove_address" || u.Iface != "eth1" || u.CIDR != "10.0.0.1/24" || u.Cost != 0 {
		t.Errorf("the fields the undo declares, and no other: %+v %v", u, ok)
	}
	if u, ok := undo(types.ActionEntry{Type: "test_set_gateway", Gateway: "fd00::1"}); !ok || u.Type != "test_remove_gateway" || u.Family != "6" {
		t.Errorf("an undo the action builds: %+v %v", u, ok)
	}
	for name, a := range map[string]types.ActionEntry{
		"what nothing clears":         {Type: "test_set_mac", Iface: "eth1", MAC: "02:00:00:00:00:01"},
		"an undo itself":              {Type: "test_remove_address", Iface: "eth1", CIDR: "10.0.0.1/24"},
		"an action with no state":     {Type: "test_ping", Iface: "eth1", CIDR: "10.0.0.1/24"},
		"an undo that asks for more":  {Type: "test_set_name", Hostname: "r1"},
		"a set with a field left out": {Type: "test_add_address", Iface: "eth1"},
	} {
		if u, ok := undo(a); ok {
			t.Errorf("%s: undone by %+v", name, u)
		}
	}
	for action, want := range map[string]string{"test_add_address": "test_remove_address", "test_set_gateway": "test_remove_gateway", "test_set_mac": "", "test_set_name": "", "test_remove_address": "", "test_ping": ""} {
		d, _ := Lookup(action)
		if got := d.UndoType(); got != want {
			t.Errorf("%s is undone by %q, want %q", action, got, want)
		}
	}
}

func TestRegisterRejectsAnUndoOfNothing(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "builds the undo of a state it does not write") {
			t.Errorf("got %v", r)
		}
	}()
	Register[setter](Capability{ID: "BadUndo"}, Action[setter]{Type: "test_bad_undo", Undo: func(a types.ActionEntry) types.ActionEntry { return a }})
}
