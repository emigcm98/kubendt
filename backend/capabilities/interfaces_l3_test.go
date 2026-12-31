package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

// v4Only has exactly the L3Capable method set, promoted from the embedded
// interface, so it lacks RemoveDefaultRoute6.
type v4Only struct{ L3Capable }

func TestRemoveDefaultRouteFamily(t *testing.T) {
	d, ok := actions.Lookup("remove_default_route")
	if !ok {
		t.Fatal("remove_default_route is not registered")
	}
	cases := []struct {
		name   string
		driver any
		family string
		want   [][]string
		fails  bool
	}{
		{"v4 by default", L3Base{}, "", [][]string{{"sh", "-c", "ip route show default | grep '^default ' | grep -v ' metric ' | " +
			`while read -r _ line; do set -- $line; hop=; while [ $# -gt 1 ]; do case $1 in via|dev|metric) hop="$hop $1 $2";; esac; shift; done; ip route del default $hop || exit 1; done`}}, false},
		{"v4 explicit", L3Base{}, "4", [][]string{{"sh", "-c", "ip route show default | grep '^default ' | grep -v ' metric ' | " +
			`while read -r _ line; do set -- $line; hop=; while [ $# -gt 1 ]; do case $1 in via|dev|metric) hop="$hop $1 $2";; esac; shift; done; ip route del default $hop || exit 1; done`}}, false},
		{"v6", L3Base{}, "6", [][]string{{"sh", "-c", "ip -6 route show default | grep '^default ' | grep -E ' metric 1024( |$)' | grep -v -e ' proto ra ' -e ' expires ' | " +
			`while read -r _ line; do set -- $line; hop=; while [ $# -gt 1 ]; do case $1 in via|dev|metric) hop="$hop $1 $2";; esac; shift; done; ip -6 route del default $hop || exit 1; done`}}, false},
		{"v6 on a driver without it", v4Only{L3Base{}}, "6", nil, true},
	}
	if err := d.Validate(types.ActionEntry{Type: "remove_default_route", Family: "5"}); err == nil {
		t.Error("family 5 should fail validation")
	}
	for _, c := range cases {
		got, err := d.Run(c.driver, types.ActionEntry{Type: "remove_default_route", Family: c.family})
		if c.fails {
			if err == nil {
				t.Errorf("%s: expected an error, got %v", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, got, c.want)
		}
	}
}

func TestIsIPv6(t *testing.T) {
	cases := map[string]bool{
		"fd00::1":        true,
		"fd00:1::2/64":   true,
		"::1":            true,
		"10.0.0.1":       false,
		"10.0.0.1/24":    false,
		"::ffff:1.2.3.4": false,
		"":               false,
		"eth1":           false,
	}
	for addr, want := range cases {
		if got := IsIPv6(addr); got != want {
			t.Errorf("IsIPv6(%q) = %v, want %v", addr, got, want)
		}
	}
}

// redistStub answers the redistribute methods, so only the checks decide.
type redistStub struct {
	OSPFCapable
	RIPCapable
	ISISCapable
}

func (redistStub) OSPFRedistribute(r Redistribution) [][]string { return [][]string{{r.Source}} }
func (redistStub) RIPRedistribute(r Redistribution, _ bool) [][]string {
	return [][]string{{r.Source}}
}
func (redistStub) ISISRedistribute(r Redistribution, _ string, _ bool) [][]string {
	return [][]string{{r.Source}}
}

func TestRouteAndMetricChecks(t *testing.T) {
	one, zero, big := 1, 0, 17
	for name, tc := range map[string]struct {
		driver any
		action types.ActionEntry
		want   string
	}{
		"a distance":          {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254", Distance: 200}, ""},
		"a distance of 256":   {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254", Distance: 256}, "between 1 and 255"},
		"a blackhole":         {L3Base{}, types.ActionEntry{Type: "add_blackhole_route", DstCIDR: "10.9.0.0/16"}, ""},
		"a blackhole too far": {L3Base{}, types.ActionEntry{Type: "add_blackhole_route", DstCIDR: "10.9.0.0/16", Distance: 300}, "between 1 and 255"},
		"a negative distance": {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254", Distance: -1}, "negative"},
		// A route to everything on the default distance is the default route's
		// place: set_default_route sets that one, a backup carries its distance.
		"to everything, no distance":  {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "0.0.0.0/0", Gateway: "10.0.0.254"}, "set_default_route"},
		"to everything, distance 1":   {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "0.0.0.0/0", Gateway: "10.0.0.254", Distance: 1}, "2 or more"},
		"to everything in IPv6":       {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "::/0", Gateway: "fd00:1::2"}, "set_default_route"},
		"a backup of the default":     {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "0.0.0.0/0", Gateway: "10.0.0.254", Distance: 2}, ""},
		"a backup of the IPv6 one":    {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "::/0", Gateway: "fd00:1::2", Distance: 200}, ""},
		"half of everything":          {L3Base{}, types.ActionEntry{Type: "add_static_route", DstCIDR: "0.0.0.0/1", Gateway: "10.0.0.254"}, ""},
		"a blackhole for everything":  {L3Base{}, types.ActionEntry{Type: "add_blackhole_route", DstCIDR: "0.0.0.0/0"}, ""},
		"taking one out stays as was": {L3Base{}, types.ActionEntry{Type: "remove_static_route", DstCIDR: "0.0.0.0/0", Gateway: "10.0.0.254"}, ""},
		// A default route watched by BFD needs a router that runs it.
		"a plain default route":         {L3Base{}, types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.254"}, ""},
		"a watched one on a Linux node": {L3Base{}, types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.254", BFD: true}, "bfd needs a router that runs BFD"},
		"a profile and no bfd":          {L3Base{}, types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.254", BFDProfile: "fast"}, "bfd_profile needs bfd"},
		"ospf, metric and type":         {redistStub{}, types.ActionEntry{Type: "ospf_redistribute", Redistribute: "rip", Metric: &zero, MetricType: 1}, ""},
		"ospf, a type of 3":             {redistStub{}, types.ActionEntry{Type: "ospf_redistribute", Redistribute: "rip", MetricType: 3}, "metric_type must be between 1 and 2"},
		"rip, a metric of 1":            {redistStub{}, types.ActionEntry{Type: "rip_redistribute", Redistribute: "ospf", Metric: &one}, ""},
		"rip, a metric of 0":            {redistStub{}, types.ActionEntry{Type: "rip_redistribute", Redistribute: "ospf", Metric: &zero}, "between 1 and 16"},
		"rip, a metric of 17":           {redistStub{}, types.ActionEntry{Type: "rip_redistribute", Redistribute: "ospf", Metric: &big}, "between 1 and 16"},
		"is-is, a metric of 0":          {redistStub{}, types.ActionEntry{Type: "isis_redistribute", Redistribute: "connected", Metric: &zero}, ""},
		"is-is, a metric of 2^24":       {redistStub{}, types.ActionEntry{Type: "isis_redistribute", Redistribute: "connected", Metric: func() *int { n := 1 << 24; return &n }()}, "metric must be"},
	} {
		d, ok := actions.Lookup(tc.action.Type)
		if !ok {
			t.Fatalf("%s: %s is not registered", name, tc.action.Type)
		}
		err := d.Validate(tc.action)
		if err == nil {
			_, err = d.Run(tc.driver, tc.action)
		}
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want an error with %q", name, err, tc.want)
		}
	}
}

// A default route is taken back in the family of its gateway.
func TestDefaultRouteUndo(t *testing.T) {
	set, _ := actions.Lookup("set_default_route")
	for gateway, family := range map[string]string{"10.0.0.1": "", "fd00::1": "6"} {
		u, ok := set.UndoOf(types.ActionEntry{Type: "set_default_route", Gateway: gateway})
		if !ok || u.Type != "remove_default_route" || u.Family != family {
			t.Errorf("%s: %+v %v", gateway, u, ok)
		}
	}
}
