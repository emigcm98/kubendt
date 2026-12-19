package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeRouterAdvert struct{ got RouterAdvert }

func (f *fakeRouterAdvert) RAAddInterface(ra RouterAdvert) [][]string {
	f.got = ra
	return [][]string{{"add"}}
}

func (*fakeRouterAdvert) RARemoveInterface(iface string) [][]string {
	return [][]string{{"remove", iface}}
}

func TestRouterAdvertAction(t *testing.T) {
	d, ok := actions.Lookup("ra_add_interface")
	if !ok {
		t.Fatal("ra_add_interface is not registered")
	}
	add := func(a types.ActionEntry) (RouterAdvert, error) {
		a.Type, a.Iface = "ra_add_interface", "eth1"
		if err := d.Validate(a); err != nil {
			return RouterAdvert{}, err
		}
		f := &fakeRouterAdvert{}
		_, err := d.Run(f, a)
		return f.got, err
	}
	prefixes := []string{"fd00:10::/64", "fd00:11::/64"}
	for _, a := range []types.ActionEntry{
		{},
		{Prefixes: prefixes},
		{Interval: 4},
		{Prefixes: prefixes, Interval: 1800, Lifetime: 1800},
		// With no interval the router's own counts, ten minutes.
		{Prefixes: prefixes, Lifetime: 600},
	} {
		got, err := add(a)
		want := RouterAdvert{Iface: "eth1", Prefixes: a.Prefixes, Interval: a.Interval, Lifetime: a.Lifetime}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%+v: got %+v, %v", a, got, err)
		}
	}
	for _, c := range []struct {
		a    types.ActionEntry
		word string
	}{
		{types.ActionEntry{Prefixes: []string{"fd00:10::/48"}}, "64 bits"},
		{types.ActionEntry{Prefixes: []string{"10.1.0.0/16"}}, "64 bits"},
		{types.ActionEntry{Prefixes: []string{"fd00:10::1/64"}}, "network prefixes"},
		{types.ActionEntry{Prefixes: []string{"fd00:10::/64", "fd00:10::/64"}}, "twice"},
		{types.ActionEntry{Prefix: "fd00:10::/64"}, "and not in prefix"},
		{types.ActionEntry{Interval: 3}, "between 4 and 1800"},
		{types.ActionEntry{Interval: 1801}, "between 4 and 1800"},
		{types.ActionEntry{Lifetime: 3600}, "there are none"},
		{types.ActionEntry{Prefixes: prefixes, Lifetime: 599}, "between the interval (600 seconds)"},
		{types.ActionEntry{Prefixes: prefixes, Interval: 30, Lifetime: 20}, "between the interval (30 seconds)"},
	} {
		if _, err := add(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%+v should fail with %q, got %v", c.a, c.word, err)
		}
	}
	// The pod's cluster interface is nobody's LAN.
	if err := d.Validate(types.ActionEntry{Type: "ra_add_interface", Iface: "eth0"}); err == nil {
		t.Error("ra_add_interface took eth0")
	}
}

func TestParseFRRRouterAdverts(t *testing.T) {
	config := `Building configuration...

Current configuration:
!
frr version 10.7.1
ipv6 route fd00:60:2::/64 fd00:60::2
!
interface eth1
 ipv6 nd prefix fd00:60:1::/64 60 60
 ipv6 nd prefix fd00:60:1a::/64
 ipv6 nd ra-interval 5
 no ipv6 nd suppress-ra
exit
!
interface eth1.10
 ipv6 ospf6 area 0
 no ipv6 nd suppress-ra
exit
!
interface eth2
 ipv6 nd prefix fd00:62::/64
exit
!
interface eth3
 ipv6 nd prefix fd00:63::/64 3600 3600
 ipv6 nd ra-interval msec 500
 no ipv6 nd suppress-ra
exit
!
router ospf6
 ospf6 router-id 1.1.1.1
exit
!
end
`
	// zebra lists apart the interfaces whose interval is in milliseconds.
	live := "VRF: default\n  Interfaces:\n    eth1\n    eth1.10\n\n  Interfaces(msec):\n    eth3\n"
	want := Rows{
		{"interface": "eth1", "prefixes": "fd00:60:1::/64, fd00:60:1a::/64", "interval": "5", "lifetime": "60, 2592000"},
		{"interface": "eth1.10", "prefixes": "", "interval": "600", "lifetime": ""},
		{"interface": "eth3", "prefixes": "fd00:63::/64", "interval": "500 ms", "lifetime": "3600"},
	}
	if got := parseFRRRouterAdverts(live, config); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	// The config still names an interface that is gone, with its link or its
	// subinterface: zebra does not list it, and it is not a row.
	gone := "VRF: default\n  Interfaces:\n    eth1\n\n  Interfaces(msec):\n"
	if got := parseFRRRouterAdverts(gone, config); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("with eth1.10 and eth3 gone: %v", got)
	}
	if got := parseFRRRouterAdverts("VRF: default\n  Interfaces:\n\n  Interfaces(msec):\n", ""); len(got) != 0 {
		t.Errorf("a router that advertises nothing: %v", got)
	}
}
