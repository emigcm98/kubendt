package capabilities

import (
	"strings"
	"testing"

	"kubendt/types"
)

func TestLabelSwapChecks(t *testing.T) {
	ok := types.ActionEntry{Type: "mpls_add_label_swap", Label: 2003, Gateway: "10.0.0.2", OutLabel: 2004}
	with := func(change func(*types.ActionEntry)) types.ActionEntry {
		a := ok
		change(&a)
		return a
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string // substring of the error, empty when it is taken
	}{
		"one label for another":       {ok, ""},
		"the label taken off":         {with(func(a *types.ActionEntry) { a.OutLabel = 0 }), ""},
		"the same label out":          {with(func(a *types.ActionEntry) { a.OutLabel = a.Label }), ""},
		"the last label there is":     {with(func(a *types.ActionEntry) { a.Label = MaxLabel }), ""},
		"no label":                    {with(func(a *types.ActionEntry) { a.Label = 0 }), "label is a label between 16 and 1048575"},
		"one MPLS keeps for itself":   {with(func(a *types.ActionEntry) { a.Label = 3 }), "label is a label between 16 and 1048575"},
		"one past twenty bits":        {with(func(a *types.ActionEntry) { a.Label = MaxLabel + 1 }), "between 16 and 1048575"},
		"a reserved label out":        {with(func(a *types.ActionEntry) { a.OutLabel = 7 }), "out_label is a label"},
		"no next router":              {with(func(a *types.ActionEntry) { a.Gateway = "" }), "gateway is the IPv4 address of the next router"},
		"a next router over IPv6":     {with(func(a *types.ActionEntry) { a.Gateway = "fd00::2" }), "gateway is the IPv4 address"},
		"a network for a next router": {with(func(a *types.ActionEntry) { a.Gateway = "10.0.0.0/24" }), "gateway is the IPv4 address"},
	} {
		s, err := labelSwap(c.a)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
		if err == nil && (s.Label != c.a.Label || s.OutLabel != c.a.OutLabel || s.Gateway != c.a.Gateway) {
			t.Errorf("%s: read as %+v", name, s)
		}
	}
}

// Labels on a static route make it the first step of a path written by
// hand, over IPv4 and with no bfd beside it. More than one names the
// routers on the way, the outermost first.
func TestLabelledRouteChecks(t *testing.T) {
	ok := types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.4/32", Gateway: "10.0.0.2", Labels: []int{2003}}
	with := func(change func(*types.ActionEntry)) types.ActionEntry {
		a := ok
		change(&a)
		return a
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"a loopback with a label":  {ok, ""},
		"a network with one":       {with(func(a *types.ActionEntry) { a.DstCIDR = "10.9.0.0/16" }), ""},
		"two labels":               {with(func(a *types.ActionEntry) { a.Labels = []int{16005, 16004} }), ""},
		"as many as a route takes": {with(func(a *types.ActionEntry) { a.Labels = []int{16, 17, 18, 19, 20, 21, 22, 23} }), ""},
		"one more than that":       {with(func(a *types.ActionEntry) { a.Labels = []int{16, 17, 18, 19, 20, 21, 22, 23, 24} }), "a route carries up to 8 labels, got 9"},
		"a reserved label":         {with(func(a *types.ActionEntry) { a.Labels = []int{15} }), "labels is a label between 16 and 1048575"},
		"a reserved one under it":  {with(func(a *types.ActionEntry) { a.Labels = []int{16005, 3} }), "labels is a label between 16 and 1048575"},
		"an IPv6 destination":      {with(func(a *types.ActionEntry) { a.DstCIDR = "fd00::4/128" }), "an IPv4 prefix"},
		"an IPv6 gateway":          {with(func(a *types.ActionEntry) { a.Gateway = "fd00::2" }), "an IPv4 gateway"},
		"bfd watching the gateway": {with(func(a *types.ActionEntry) { a.BFD = true }), "not watched with bfd"},
	} {
		err := labelledRoute(c.a)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestLabelOut(t *testing.T) {
	for in, want := range map[string]string{"3": "none", "": "none", "2004": "2004", "16005/24001": "16005/24001"} {
		if got := LabelOut(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// zebra's table as `show mpls table json` prints it: an entry by hand that
// swaps, one that takes the label off, and one a protocol wrote that is not
// in the kernel.
func TestFRRLabelTable(t *testing.T) {
	const sample = `{
  "4003":{"inLabel":4003,"installed":true,"nexthops":[{"type":"Static","outLabel":4444,"outLabelStack":[4444],"distance":1,"installed":true,"nexthop":"10.81.3.1","interface":"eth1"}]},
  "2003":{"inLabel":2003,"installed":true,"nexthops":[{"type":"Static","outLabel":3,"outLabelStack":[3],"distance":1,"installed":true,"nexthop":"10.81.4.2","interface":"eth2"}]},
  "16005":{"inLabel":16005,"installed":false,"nexthops":[{"type":"SR (IS-IS)","outLabel":16005,"outLabelStack":[16005,24001],"distance":150,"installed":false,"nexthop":"10.81.4.2","interface":"eth2"}]}
}`
	rows, err := parseFRRMPLSLabels([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{
		{"label": "2003", "out_label": "none", "gateway": "10.81.4.2", "interface": "eth2", "origin": "static", "status": "installed"},
		{"label": "4003", "out_label": "4444", "gateway": "10.81.3.1", "interface": "eth1", "origin": "static", "status": "installed"},
		{"label": "16005", "out_label": "16005/24001", "gateway": "10.81.4.2", "interface": "eth2", "origin": "sr (is-is)", "status": "not installed"},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows: %v", rows)
	}
	for i := range want {
		for k, v := range want[i] {
			if rows[i][k] != v {
				t.Errorf("row %d %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
	if rows, err := parseFRRMPLSLabels([]byte("{}\n")); err != nil || len(rows) != 0 {
		t.Errorf("an empty table: %v %v", rows, err)
	}
}
