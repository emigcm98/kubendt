package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestSRBlock(t *testing.T) {
	for name, c := range map[string]struct {
		first, last int
		want        [2]int
		err         string
	}{
		"none given":          {0, 0, [2]int{16000, 23999}, ""},
		"one of its own":      {17000, 17999, [2]int{17000, 17999}, ""},
		"the first alone":     {17000, 0, [2]int{}, "first_label and last_label together"},
		"the last alone":      {0, 17999, [2]int{}, "first_label and last_label together"},
		"a reserved label":    {3, 17999, [2]int{}, "first_label is a label between 16 and 1048575"},
		"past the last label": {17000, 2000000, [2]int{}, "last_label is a label between 16 and 1048575"},
		"upside down":         {18000, 17000, [2]int{}, "first_label must be under last_label"},
	} {
		first, last, err := srBlock(types.ActionEntry{Type: "isis_set_segment_routing", FirstLabel: c.first, LastLabel: c.last})
		if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) || [2]int{first, last} != c.want {
			t.Errorf("%s: got %d %d %v, want %v %q", name, first, last, err, c.want, c.err)
		}
	}
}

func TestSRPrefix(t *testing.T) {
	for name, c := range map[string]struct{ cidr, want string }{
		"a loopback's address": {"10.0.0.1/32", "10.0.0.1/32"},
		"with no length":       {"10.0.0.1", "10.0.0.1/32"},
		"a network":            {"10.0.0.0/24", ""},
		"an IPv6 address":      {"fd00::1/128", ""},
		"none":                 {"", ""},
	} {
		a := types.ActionEntry{Type: "isis_set_node_index", CIDR: c.cidr}
		got, err := SRPrefix(a)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", name, got, err, c.want)
		}
		if c.want != "" && keySRPrefix(a) != c.want {
			t.Errorf("%s: the key is %q", name, keySRPrefix(a))
		}
	}
}

// isisd's database as FRR 10.7 and VyOS's own FRR print it, cut to what the
// read takes. f1 is of both levels, v1 runs segment routing with no index,
// f2's LSP comes in two fragments and h9 runs none.
func TestFRRSRNodes(t *testing.T) {
	const f1 = `{"lsp":{"id":"f1-0.00-00","own":"*","ownLSP":true},"hostname":"f1-0",
      "segmentRoutingGb":{"ipv4":true,"ipv6":true,"globalBlockBase":16000,"globalBlockRange":8000},
      "segmentRoutingLb":{"globalBlockBase":15000,"globalBlockRange":1000},
      "extIpReach":[
        {"mtId":"Extended","ipReach":"10.88.0.1/32","ipReachMetric":10,"down":false,"subtlvs":{"sr":[{"index":1,"alg":0,"flags":{"node":false,"noPHP":false}}]}},
        {"mtId":"Extended","ipReach":"10.88.1.0/30","ipReachMetric":10,"down":false}]}`
	const database = `{"areas":[{"area":{"name":"kubendt"},"levels":[
    {"id":1,"lsps":[` + f1 + `]},
    {"id":2,"lsps":[` + f1 + `,
      {"lsp":{"id":"v1-0.00-00","own":" "},"hostname":"v1-0",
       "segmentRoutingGb":{"ipv4":true,"ipv6":true,"globalBlockBase":17000,"globalBlockRange":1000},
       "extIpReach":[{"mtId":"Extended","ipReach":"10.88.0.2/32","ipReachMetric":10,"down":false}]},
      {"lsp":{"id":"v1-0.02-00","own":" "},"extReach":[{"mtId":"Extended","id":"0000.0000.0002.00","metric":0}]},
      {"lsp":{"id":"f2-0.00-00","own":" "},"hostname":"f2-0",
       "segmentRoutingGb":{"ipv4":true,"ipv6":true,"globalBlockBase":16000,"globalBlockRange":8000}},
      {"lsp":{"id":"f2-0.00-01","own":" "},
       "extIpReach":[
         {"mtId":"Extended","ipReach":"10.88.0.33/32","ipReachMetric":10,"down":false,"subtlvs":{"sr":[{"index":33,"alg":0}]}},
         {"mtId":"Extended","ipReach":"10.88.0.3/32","ipReachMetric":10,"down":false,"subtlvs":{"sr":[{"index":3,"alg":0}]}}]},
      {"lsp":{"id":"h9-0.00-00","own":" "},"hostname":"h9-0",
       "extIpReach":[{"mtId":"Extended","ipReach":"10.88.0.9/32","ipReachMetric":10,"down":false}]}
    ]}]}]}`
	rows, err := parseFRRSRNodes([]byte(database))
	if err != nil {
		t.Fatal(err)
	}
	want := Rows{
		{"node": "f1-0", "prefix": "10.88.0.1/32", "index": "1", "label": "16001", "block": "16000-23999"},
		{"node": "f2-0", "prefix": "10.88.0.3/32", "index": "3", "label": "16003", "block": "16000-23999"},
		{"node": "f2-0", "prefix": "10.88.0.33/32", "index": "33", "label": "16033", "block": "16000-23999"},
		{"node": "v1-0", "prefix": "", "index": "", "label": "", "block": "17000-17999"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got  %v\nwant %v", rows, want)
	}
	// A router with no IS-IS answers with nothing, or with no area.
	for _, empty := range []string{"", "{}\n", `{"areas":[]}`} {
		if rows, err := parseFRRSRNodes([]byte(empty)); err != nil || len(rows) != 0 {
			t.Errorf("%q: %v %v", empty, rows, err)
		}
	}
}
