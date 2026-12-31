package capabilities

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

func TestSRPolicyChecks(t *testing.T) {
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want SRPolicy
		err  string
	}{
		"a colour and a far edge, the IGP metric by default": {types.ActionEntry{Color: 10, Endpoint: "10.0.0.4"}, SRPolicy{Color: 10, Endpoint: "10.0.0.4", Minimize: "igp"}, ""},
		"the links' second metric":                           {types.ActionEntry{Color: 10, Endpoint: "10.0.0.4", Minimize: "te"}, SRPolicy{Color: 10, Endpoint: "10.0.0.4", Minimize: "te"}, ""},
		"no colour":                                          {types.ActionEntry{Endpoint: "10.0.0.4"}, SRPolicy{}, "color is between 1 and"},
		"no far edge":                                        {types.ActionEntry{Color: 10}, SRPolicy{}, "endpoint is the IPv4 address of the far edge's loopback"},
		"an IPv6 far edge":                                   {types.ActionEntry{Color: 10, Endpoint: "fd00::4"}, SRPolicy{}, "endpoint is the IPv4 address"},
		"a metric there is none of":                          {types.ActionEntry{Color: 10, Endpoint: "10.0.0.4", Minimize: "hops"}, SRPolicy{}, "minimize is igp"},
	} {
		c.a.Type = "srte_add_policy"
		got, err := srPolicy(c.a)
		if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) || got != c.want {
			t.Errorf("%s: got %v %v, want %v %q", name, got, err, c.want, c.err)
		}
	}
	if got := (SRPolicy{Color: 10, Endpoint: "10.0.0.4"}).Name(); got != "kubendt-10-10.0.0.4" {
		t.Errorf("a policy's name: %q", got)
	}
	if a, b := keySRPolicy(types.ActionEntry{Color: 10, Endpoint: "10.0.0.4"}), keySRPolicy(types.ActionEntry{Color: 20, Endpoint: "10.0.0.4"}); a == b {
		t.Error("two colours to one edge are two policies")
	}
	if _, err := ownIPv4(types.ActionEntry{Type: "pce_set_server"}, "local", "pce1"); err == nil || !strings.Contains(err.Error(), "local is the IPv4 address of a loopback") {
		t.Errorf("a name where an address goes: %v", err)
	}
}

// What an FRR edge printed in the lab of the PCE: one policy with its
// binding label and one with none, which FRR installs no path for.
func TestFRRPoliciesAsItShowsThem(t *testing.T) {
	shown := "\nEndpoint: 10.95.0.1  Color: 20  Name: kubendt-20-10.95.0.1  BSID: -  Status: Active\n" +
		"  * Preference: 100  Name: dynamic  Type: dynamic  Segment-List: (created by PCE)  Protocol-Origin: Local\n\n" +
		"Endpoint: 10.95.0.2  Color: 10  Name: kubendt-10-10.95.0.2  BSID: 1000010  Status: Active\n" +
		"  * Preference: 100  Name: dynamic  Type: dynamic  Segment-List: (created by PCE)  Protocol-Origin: Local\n"
	table := `{"16002":{"inLabel":16002,"installed":true,"nexthops":[{"type":"SR (IS-IS)","outLabel":16002,"outLabelStack":[16002],"distance":150,"installed":true,"nexthop":"10.96.13.1","interface":"eth1"}]},
  "1000010":{"inLabel":1000010,"installed":true,"nexthops":[{"type":"SR-TE","outLabel":16001,"outLabelStack":[16001,16002],"distance":150,"installed":true,"nexthop":"10.96.13.1","interface":"eth1"}]}}`
	config := "segment-routing\n traffic-eng\n  mpls-te on\n  mpls-te import isis\n  policy color 10 endpoint 10.95.0.2\n   name kubendt-10-10.95.0.2\n   binding-sid 1000010\n" +
		"   candidate-path preference 100 name dynamic dynamic\n    metric te 1\n   exit\n  exit\n  policy color 20 endpoint 10.95.0.1\n   name kubendt-20-10.95.0.1\n" +
		"   candidate-path preference 100 name dynamic dynamic\n    metric igp 1\n   exit\n  exit\n  pcep\n   pce kubendt\n    address ip 10.95.0.12\n   exit\n  exit\n exit\nexit\n"
	rows, err := parseFRRSRTEPolicies(shown, []byte(table), config)
	if err != nil || len(rows) != 2 {
		t.Fatalf("policies: %v %v", rows, err)
	}
	for i, want := range []map[string]string{
		{"color": "10", "endpoint": "10.95.0.2", "state": "up", "minimize": "te", "labels": "16001/16002", "binding_label": "1000010"},
		{"color": "20", "endpoint": "10.95.0.1", "state": "up", "minimize": "igp", "labels": "", "binding_label": ""},
	} {
		for k, v := range want {
			if rows[i][k] != v {
				t.Errorf("row %d, %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
	sessions, err := parseFRRSRTEPCE([]byte(`{"pcepSessions":[{"pceName":"kubendt","pceAddress":"10.95.0.12","pcePort":4189,"pccAddress":"10.95.0.3","sessionStatus":"UP","precedence":10}],"pcepSessionsConfigured":1,"pcepSessionsConnected":1}`))
	if err != nil || len(sessions) != 1 || sessions[0]["pce"] != "10.95.0.12" || sessions[0]["state"] != "up" {
		t.Errorf("its PCE: %v %v", sessions, err)
	}
	if none, err := parseFRRSRTEPCE([]byte(`{"pcepSessions":[],"pcepSessionsConfigured":0,"pcepSessionsConnected":0}`)); err != nil || len(none) != 0 {
		t.Errorf("no PCE: %v %v", none, err)
	}
}

// The colour of an import policy: on what the router learns, over IPv4, and
// only on a node that has paths from a PCE.
func TestBGPPolicyColour(t *testing.T) {
	if p, err := bgpPolicy(types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.4", Color: 10}, false); err != nil || p.Color != 10 {
		t.Errorf("a colour alone is a policy: %v %v", p, err)
	}
	for name, c := range map[string]struct {
		a      types.ActionEntry
		export bool
		word   string
	}{
		"on what the router tells": {types.ActionEntry{Neighbor: "10.0.0.4", Color: 10}, true, "with bgp_set_import_policy"},
		"with an IPv6 neighbour":   {types.ActionEntry{Neighbor: "fd00::4", Color: 10}, false, "an IPv4 neighbor"},
	} {
		c.a.Type = "bgp_set_policy"
		if _, err := bgpPolicy(c.a, c.export); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The colour's range is its parameter's, checked before the policy is read.
	set, _ := actions.Lookup("bgp_set_import_policy")
	if err := set.Validate(types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.4", Color: MaxColor + 1}); err == nil || !strings.Contains(err.Error(), "color must be between 1 and") {
		t.Errorf("past the last colour: %v", err)
	}
}
