package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestLDPRouterID(t *testing.T) {
	for name, c := range map[string]struct {
		id   string
		want string // substring of the error, empty when it is taken
	}{
		"a loopback's address": {"10.0.255.1", ""},
		"none":                 {"", "router_id is the IPv4 address of one of the node's loopbacks"},
		"an IPv6 address":      {"fd00::1", "router_id is the IPv4 address"},
		"a network":            {"10.0.255.1/32", "router_id is the IPv4 address"},
	} {
		id, err := ldpRouterID(types.ActionEntry{Type: "ldp_set_router", RouterID: c.id})
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) || (err == nil && id != c.id) {
			t.Errorf("%s: got %q %v, want %q", name, id, err, c.want)
		}
	}
}

// ldpd's sessions and the links it hears a neighbour on, as FRR 10.7 and
// VyOS's own FRR print them. 10.84.0.9 says hello on eth3 and has no session.
func TestFRRLDPNeighbors(t *testing.T) {
	const sessions = `{
  "neighbors":[
    {"addressFamily":"ipv4","neighborId":"10.84.0.4","state":"OPENSENT","transportAddress":"10.84.0.4","upTime":"00:00:02"},
    {"addressFamily":"ipv4","neighborId":"10.84.0.2","state":"OPERATIONAL","transportAddress":"10.84.0.2","upTime":"00:00:44"}
  ]
}`
	const found = `{
  "adjacencies":[
    {"addressFamily":"ipv4","neighborId":"10.84.0.2","type":"link","interface":"eth2","helloHoldtime":15},
    {"addressFamily":"ipv4","neighborId":"10.84.0.2","type":"link","interface":"eth1","helloHoldtime":15},
    {"addressFamily":"ipv4","neighborId":"10.84.0.4","type":"link","interface":"eth4","helloHoldtime":15},
    {"addressFamily":"ipv4","neighborId":"10.84.0.9","type":"link","interface":"eth3","helloHoldtime":15}
  ]
}`
	rows, err := parseFRRLDPNeighbors([]byte(sessions), []byte(found))
	if err != nil {
		t.Fatal(err)
	}
	want := Rows{
		{"neighbor": "10.84.0.2", "address": "10.84.0.2", "interface": "eth1, eth2", "state": "operational", "uptime": "00:00:44"},
		{"neighbor": "10.84.0.4", "address": "10.84.0.4", "interface": "eth4", "state": "opensent", "uptime": ""},
		{"neighbor": "10.84.0.9", "address": "", "interface": "eth3", "state": "found", "uptime": ""},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got  %v\nwant %v", rows, want)
	}
	// A router with no LDP answers with nothing, or with empty lists.
	for _, empty := range []string{"", "{}\n", `{"neighbors":[]}`} {
		if rows, err := parseFRRLDPNeighbors([]byte(empty), []byte(empty)); err != nil || len(rows) != 0 {
			t.Errorf("%q: %v %v", empty, rows, err)
		}
	}
}

func TestFRRLDPBindings(t *testing.T) {
	const sample = `{
  "bindings":[
    {"addressFamily":"ipv4","prefix":"10.84.0.10/32","neighborId":"10.84.0.4","localLabel":"19","remoteLabel":"-","inUse":0},
    {"addressFamily":"ipv4","prefix":"10.84.0.3/32","neighborId":"10.84.0.2","localLabel":"imp-null","remoteLabel":"17","inUse":0},
    {"addressFamily":"ipv4","prefix":"10.84.0.1/32","neighborId":"10.84.0.4","localLabel":"16","remoteLabel":"16","inUse":0},
    {"addressFamily":"ipv4","prefix":"10.84.0.1/32","neighborId":"10.84.0.2","localLabel":"16","remoteLabel":"imp-null","inUse":1},
    {"addressFamily":"ipv4","prefix":"10.84.0.20/32","neighborId":"0.0.0.0","localLabel":"20","remoteLabel":"-","inUse":0},
    {"addressFamily":"ipv4","prefix":"10.84.3.0/30","neighborId":"0.0.0.0","localLabel":"imp-null","remoteLabel":"-","inUse":0}
  ]
}`
	rows, err := parseFRRLDPBindings([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := Rows{
		{"prefix": "10.84.0.1/32", "neighbor": "10.84.0.2", "local_label": "16", "remote_label": "none", "in_use": "yes"},
		{"prefix": "10.84.0.1/32", "neighbor": "10.84.0.4", "local_label": "16", "remote_label": "16", "in_use": ""},
		{"prefix": "10.84.0.3/32", "neighbor": "10.84.0.2", "local_label": "none", "remote_label": "17", "in_use": ""},
		{"prefix": "10.84.0.10/32", "neighbor": "10.84.0.4", "local_label": "19", "remote_label": "", "in_use": ""},
		// A label of this router's that no neighbour has one for.
		{"prefix": "10.84.0.20/32", "neighbor": "", "local_label": "20", "remote_label": "", "in_use": ""},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got  %v\nwant %v", rows, want)
	}
	if rows, err := parseFRRLDPBindings([]byte("{}\n")); err != nil || len(rows) != 0 {
		t.Errorf("no bindings: %v %v", rows, err)
	}
}
