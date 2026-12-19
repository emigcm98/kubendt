package capabilities

import (
	"reflect"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

func TestLoopbackBaseCommands(t *testing.T) {
	var lb LoopbackBase
	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{"add", lb.AddLoopback("dum0", ""), [][]string{
			{"sh", "-c", "ip link show dum0 >/dev/null 2>&1 || ip link add dum0 type dummy"},
			{"ip", "link", "set", "dum0", "up"},
		}},
		{"add with an address", lb.AddLoopback("dum1", "10.0.50.1/24"), [][]string{
			{"sh", "-c", "ip link show dum1 >/dev/null 2>&1 || ip link add dum1 type dummy"},
			{"ip", "link", "set", "dum1", "up"},
			{"ip", "addr", "replace", "10.0.50.1/24", "dev", "dum1"},
		}},
		{"remove", lb.RemoveLoopback("dum0"), [][]string{{"ip", "link", "del", "dum0"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// The actions only take dum<N>: any other name could be a cable's end, which
// add would configure and remove would delete.
func TestLoopbackActionsOnlyTakeTheirNames(t *testing.T) {
	for _, typ := range []string{"add_loopback", "remove_loopback"} {
		d, ok := actions.Lookup(typ)
		if !ok {
			t.Fatalf("%s is not registered", typ)
		}
		for _, name := range []string{"dum0", "dum12"} {
			if _, err := d.Run(LoopbackBase{}, types.ActionEntry{Type: typ, Iface: name}); err != nil {
				t.Errorf("%s on %s: %v", typ, name, err)
			}
		}
		for _, name := range []string{"eth1", "lo", "lo1", "dum", "dum0.10", "xdum0"} {
			if got, err := d.Run(LoopbackBase{}, types.ActionEntry{Type: typ, Iface: name}); err == nil {
				t.Errorf("%s on %s should fail, got %v", typ, name, got)
			}
		}
	}
}
