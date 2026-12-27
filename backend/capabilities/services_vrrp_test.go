package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeVRRP struct{ got VRRPGroup }

func (f *fakeVRRP) VRRPAddGroup(g VRRPGroup) [][]string {
	f.got = g
	return [][]string{{"add"}}
}

func (*fakeVRRP) VRRPRemoveGroup(iface string, vrid int) [][]string {
	return [][]string{{"remove", iface, VRRPInterfaceName(iface, vrid)}}
}

// keeperVRRP is a router that answers for a group from the interface itself.
type keeperVRRP struct{ fakeVRRP }

func (*keeperVRRP) KeepsVRRPGroups() bool { return true }

func TestVRRPAction(t *testing.T) {
	d, ok := actions.Lookup("vrrp_add_group")
	if !ok {
		t.Fatal("vrrp_add_group is not registered")
	}
	prio := func(n int) *int { return &n }
	add := func(a types.ActionEntry) (VRRPGroup, error) {
		a.Type = "vrrp_add_group"
		if a.Iface == "" {
			a.Iface = "eth1"
		}
		if err := d.Validate(a); err != nil {
			return VRRPGroup{}, err
		}
		f := &fakeVRRP{}
		_, err := d.Run(f, a)
		return f.got, err
	}
	one := []string{"10.0.1.254"}
	for _, c := range []struct {
		a    types.ActionEntry
		want VRRPGroup
	}{
		{types.ActionEntry{VRID: 1, Addresses: one}, VRRPGroup{Iface: "eth1", VRID: 1, Addresses: one}},
		{types.ActionEntry{VRID: 255, Addresses: []string{"10.0.1.254", "10.0.1.253"}, Priority: prio(254), Interval: 40, NoPreempt: true},
			VRRPGroup{Iface: "eth1", VRID: 255, Addresses: []string{"10.0.1.254", "10.0.1.253"}, Priority: 254, Interval: 40, NoPreempt: true}},
		{types.ActionEntry{Iface: "eth1.4094", VRID: 255, Addresses: one, Priority: prio(1), Interval: 1}, VRRPGroup{Iface: "eth1.4094", VRID: 255, Addresses: one, Priority: 1, Interval: 1}},
	} {
		if got, err := add(c.a); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: got %+v, %v", c.a, got, err)
		}
	}
	for _, c := range []struct {
		a    types.ActionEntry
		word string
	}{
		{types.ActionEntry{Addresses: one}, "vrid"},
		{types.ActionEntry{VRID: 256, Addresses: one}, "between 1 and 255"},
		{types.ActionEntry{VRID: 1}, "addresses"},
		{types.ActionEntry{VRID: 1, Addresses: []string{"fd00:10::254"}}, "IPv4"},
		{types.ActionEntry{VRID: 1, Addresses: []string{"10.0.1.254/24"}}, "IP addresses"},
		{types.ActionEntry{VRID: 1, Addresses: []string{"10.0.1.254", "10.0.1.254"}}, "twice"},
		{types.ActionEntry{VRID: 1, Addresses: one, Priority: prio(0)}, "between 1 and 254"},
		// 255 is the owner of the address, which no router here is.
		{types.ActionEntry{VRID: 1, Addresses: one, Priority: prio(255)}, "between 1 and 254"},
		{types.ActionEntry{VRID: 1, Addresses: one, Interval: 41}, "between 1 and 40"},
		// eth10.1000v255v4 is one character too many for an interface.
		{types.ActionEntry{Iface: "eth10.1000", VRID: 255, Addresses: one}, "15 characters"},
	} {
		if _, err := add(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%+v should fail with %q, got %v", c.a, c.word, err)
		}
	}
	// A router that makes no interface for the group takes a name of any length.
	if _, err := d.Run(&keeperVRRP{}, types.ActionEntry{Type: "vrrp_add_group", Iface: "ethernet10.1000", VRID: 255, Addresses: one}); err != nil {
		t.Errorf("a group on a router that keeps it in itself: %v", err)
	}
	if err := d.Validate(types.ActionEntry{Type: "vrrp_add_group", Iface: "eth0", VRID: 1, Addresses: one}); err == nil {
		t.Error("vrrp_add_group took eth0")
	}

	remove, _ := actions.Lookup("vrrp_remove_group")
	if err := remove.Validate(types.ActionEntry{Type: "vrrp_remove_group", Iface: "eth1"}); err == nil {
		t.Error("vrrp_remove_group took no vrid")
	}
	if got, err := remove.Run(&fakeVRRP{}, types.ActionEntry{Type: "vrrp_remove_group", Iface: "eth1.10", VRID: 7}); err != nil || !reflect.DeepEqual(got, [][]string{{"remove", "eth1.10", "eth1.10v7v4"}}) {
		t.Errorf("vrrp_remove_group: %v, %v", got, err)
	}
	// Two groups of an interface are two pieces of state, and a remove clears its own.
	a, b := types.ActionEntry{Iface: "eth1", VRID: 1}, types.ActionEntry{Iface: "eth1", VRID: 11}
	if d.StateKey(a) == d.StateKey(b) || d.StateKey(a) != remove.StateKey(a) || !remove.Clears || d.State != remove.State {
		t.Errorf("state %q/%q, keys %q %q %q", d.State, remove.State, d.StateKey(a), d.StateKey(b), remove.StateKey(a))
	}
	if got := VRRPVirtualMAC(10); got != "00:00:5e:00:01:0a" {
		t.Errorf("the MAC of group 10: %s", got)
	}
}

func TestParseFRRVRRPGroups(t *testing.T) {
	// As vrrpd gives them, a group by hand in version 3 among them.
	out := `[
	  {"vrid":10,"version":2,"autoconfigured":false,"shutdown":false,"preemptMode":false,"acceptMode":true,"checksumWithIpv4Pseudoheader":true,
	   "interface":"eth1","advertisementInterval":2000,"priority":200,
	   "v4":{"interface":"eth1v10v4","vmac":"00:00:5e:00:01:0a","primaryAddress":"10.50.0.2","status":"Master","effectivePriority":200,
	         "stats":{"adverTx":298,"adverRx":49,"garpTx":3,"transitions":4},"addresses":["10.50.0.253","10.50.0.254"]},
	   "v6":{"interface":"","vmac":"00:00:5e:00:02:0a","primaryAddress":"::","status":"Initialize","addresses":[]}},
	  {"vrid":7,"version":3,"preemptMode":true,"interface":"eth1","advertisementInterval":500,"priority":100,
	   "v4":{"interface":"eth1v7v4","status":"Backup","addresses":["10.50.0.250"]},"v6":{"status":"Initialize","addresses":[]}},
	  {"vrid":3,"version":2,"preemptMode":true,"interface":"eth1.10","advertisementInterval":1000,"priority":100,
	   "v4":{"interface":"","status":"Initialize","addresses":[]},"v6":{"status":"Initialize","addresses":[]}}
	]`
	got, err := parseFRRVRRPGroups([]byte(out))
	want := Rows{
		{"interface": "eth1", "vrid": "7", "state": "Backup", "priority": "100", "addresses": "10.50.0.250", "interval": "0.5", "preempt": "yes"},
		{"interface": "eth1", "vrid": "10", "state": "Master", "priority": "200", "addresses": "10.50.0.253, 10.50.0.254", "interval": "2", "preempt": "no"},
		{"interface": "eth1.10", "vrid": "3", "state": "Initialize", "priority": "100", "addresses": "", "interval": "1", "preempt": "yes"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v\nwant %v", got, err, want)
	}
	if got, err := parseFRRVRRPGroups([]byte("[]\n")); err != nil || len(got) != 0 {
		t.Errorf("no groups: %v, %v", got, err)
	}
}
