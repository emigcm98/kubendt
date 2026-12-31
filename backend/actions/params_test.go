package actions

import (
	"reflect"
	"testing"
)

func TestCheckKindAddressFamily(t *testing.T) {
	for _, ok := range []string{"4", "6"} {
		if err := checkKind(KindAddressFamily, reflect.ValueOf(ok)); err != nil {
			t.Errorf("family %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"5", "ipv6", "v4"} {
		if err := checkKind(KindAddressFamily, reflect.ValueOf(bad)); err == nil {
			t.Errorf("family %q should be rejected", bad)
		}
	}
}

func TestCheckKindMAC(t *testing.T) {
	for _, ok := range []string{"02:00:00:00:01:01", "08-00-00-00-00-fe", "0800.0000.00fe"} {
		if err := checkKind(KindMAC, reflect.ValueOf(ok)); err != nil {
			t.Errorf("mac %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"02:00:00:00:01", "02:00:00:00:01:01:00:00", "zz:00:00:00:01:01", "10.0.0.1"} {
		if err := checkKind(KindMAC, reflect.ValueOf(bad)); err == nil {
			t.Errorf("mac %q should be rejected", bad)
		}
	}
}

func TestCheckKindPrefixList(t *testing.T) {
	if err := checkKind(KindPrefixList, reflect.ValueOf([]string{"10.1.0.0/16", "0.0.0.0/0", "fd00:1::/32", "10.0.0.1/32"})); err != nil {
		t.Errorf("networks: %v", err)
	}
	for _, bad := range []string{"10.1.2.3/16", "10.1.0.0", "fd00:1::1/32", "ten"} {
		if err := checkKind(KindPrefixList, reflect.ValueOf([]string{"10.1.0.0/16", bad})); err == nil {
			t.Errorf("prefix %q should be rejected", bad)
		}
	}
}

// A declared set and a declared range are held by the param itself, on a
// word, a number, a pointer to one and each element of a list.
func TestCheckDeclared(t *testing.T) {
	seven, zero := 7, 0
	for name, tc := range map[string]struct {
		p    Param
		v    any
		want string
	}{
		"a word of the set":       {NetworkType.OneOf("broadcast", "point-to-point"), "broadcast", ""},
		"a word out of it":        {NetworkType.OneOf("broadcast", "point-to-point"), "ring", `network_type must be one of broadcast, point-to-point, got "ring"`},
		"a list with one out":     {ConnState.OneOf("new", "established"), []string{"new", "old"}, `state must be one of new, established, got "old"`},
		"a number inside":         {Cost.Between(1, 10), 10, ""},
		"a number past the end":   {Cost.Between(1, 10), 11, "cost must be between 1 and 10, got 11"},
		"a pointer inside":        {Priority.Between(0, 255), &zero, ""},
		"a pointer under":         {Priority.Between(5, 255), &zero, "priority must be between 5 and 255, got 0"},
		"a pointer over":          {Metric.Between(0, 5), &seven, "metric must be between 0 and 5, got 7"},
		"a list with one over":    {Ports.Between(1, 511), []int{1, 512}, "ports must be between 1 and 511, got 512"},
		"the hint told with it":   {Interval.Between(4, 1800).Hinted("seconds"), 2, "interval must be between 4 and 1800 (seconds), got 2"},
		"nothing declared":        {Bridge, "anything", ""},
		"a set the driver gives":  {Mode.OneOfDriver(func(any) []string { return []string{"stp"} }), "rstp", ""},
		"the driver's set, asked": {Mode.OneOfDriver(func(any) []string { return []string{"stp"} }), "stp", ""},
	} {
		err := tc.p.checkDeclared(reflect.ValueOf(tc.v))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || err.Error() != tc.want):
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
	if got := Mode.OneOfDriver(func(any) []string { return []string{"stp", "rstp"} }).ChoicesFor(nil); !reflect.DeepEqual(got, []string{"stp", "rstp"}) {
		t.Errorf("the driver's set: %v", got)
	}
}

// A declaration that cannot hold is refused when the action is registered.
func TestMisdeclared(t *testing.T) {
	for name, p := range map[string]Param{
		"words on a number":     Cost.OneOf("a"),
		"a range on a word":     Bridge.Between(1, 2),
		"a range upside down":   Cost.Between(2, 1),
		"two sets":              Mode.OneOf("a").OneOfDriver(func(any) []string { return nil }),
		"the driver's on an ip": Gateway.OneOfDriver(func(any) []string { return nil }),
	} {
		if p.misdeclared() == "" {
			t.Errorf("%s: taken", name)
		}
	}
	for name, p := range map[string]Param{"a set": NetworkType.OneOf("a"), "a list's": ConnState.OneOf("a"), "a range": Cost.Between(1, 2), "a list's range": Ports.Between(1, 2), "plain": Iface} {
		if why := p.misdeclared(); why != "" {
			t.Errorf("%s: %s", name, why)
		}
	}
}
