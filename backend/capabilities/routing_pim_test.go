package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestPIMRendezvousPointChecks(t *testing.T) {
	for name, c := range map[string]struct {
		a          types.ActionEntry
		rp, groups string
		want       string // substring of the error, empty when it is taken
	}{
		"every group":          {types.ActionEntry{RP: "10.0.0.2"}, "10.0.0.2", "224.0.0.0/4", ""},
		"a range of its own":   {types.ActionEntry{RP: "10.0.0.2", GroupRange: "239.1.0.0/16"}, "10.0.0.2", "239.1.0.0/16", ""},
		"a range, host bits":   {types.ActionEntry{RP: "10.0.0.2", GroupRange: "239.1.1.1/16"}, "10.0.0.2", "239.1.0.0/16", ""},
		"no address":           {types.ActionEntry{}, "", "", "rp is the rendezvous point"},
		"a group as the point": {types.ActionEntry{RP: "239.1.1.1"}, "", "", "rp is the rendezvous point"},
		"an IPv6 point":        {types.ActionEntry{RP: "fd00::1"}, "", "", "rp is the rendezvous point"},
		"a unicast range":      {types.ActionEntry{RP: "10.0.0.2", GroupRange: "10.0.0.0/8"}, "", "", "group_range is a prefix of multicast groups"},
		"a range, no length":   {types.ActionEntry{RP: "10.0.0.2", GroupRange: "239.1.1.1"}, "", "", "group_range is a prefix of multicast groups"},
	} {
		c.a.Type = "pim_set_rp"
		rp, groups, err := PIMRendezvousPoint(c.a)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
		if rp != c.rp || groups != c.groups {
			t.Errorf("%s: got %q %q, want %q %q", name, rp, groups, c.rp, c.groups)
		}
	}
	// No range and the whole range are one rendezvous point in the history.
	if a, b := keyPIMRP(types.ActionEntry{RP: "10.0.0.2"}), keyPIMRP(types.ActionEntry{RP: "10.0.0.2", GroupRange: AllGroups}); a != b {
		t.Errorf("keys differ: %q %q", a, b)
	}
}

// What pimd answers on a router between two others, with a host's group on
// one LAN and a VyOS neighbour that listens for an announced rendezvous point.
func TestFRRPIMReads(t *testing.T) {
	neighbors := `{ "eth1":{ "10.12.0.1":{ "interface":"eth1", "neighbor":"10.12.0.1", "upTime":"00:01:38", "holdTime":"00:01:36", "holdTimeMax":105, "drPriority":1 } },
		"eth2":{ "10.23.0.2":{ "interface":"eth2", "neighbor":"10.23.0.2", "upTime":"00:01:36", "holdTime":"00:01:38", "holdTimeMax":105, "drPriority":1 } }, "eth3":{}, "lo":{} }`
	got, err := parseFRRPIMNeighbors([]byte(neighbors))
	want := Rows{
		{"interface": "eth1", "neighbor": "10.12.0.1", "uptime": "00:01:38", "hold_time": "00:01:36"},
		{"interface": "eth2", "neighbor": "10.23.0.2", "uptime": "00:01:36", "hold_time": "00:01:38"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("neighbors: %v %v", got, err)
	}

	rp := `{ "10.255.0.2":[ { "rpAddress":"10.255.0.2", "outboundInterface":"lo", "iAmRP":true, "group":"224.0.0.0/4", "source":"Static", "groupType":"ASM" } ],
		"10.255.0.9":[ { "rpAddress":"10.255.0.9", "outboundInterface":"Unknown", "iAmRP":false, "group":"239.9.0.0/16", "source":"Static", "groupType":"ASM" } ] }`
	got, err = parseFRRPIMRendezvousPoints([]byte(rp))
	want = Rows{
		{"rp": "10.255.0.2", "groups": "224.0.0.0/4", "interface": "lo", "this_router": "yes"},
		{"rp": "10.255.0.9", "groups": "239.9.0.0/16", "interface": "", "this_router": "no"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("rendezvous points: %v %v", got, err)
	}

	groups := `{ "totalGroups":2, "watermarkLimit":0,
		"eth2":{ "name":"eth2", "state":"up", "address":"10.23.0.1", "index":31942, "groups":[ { "group":"224.0.1.40", "mode":"EXCLUDE", "timer":"00:03:17", "sourcesCount":1, "version":3, "uptime":"00:01:36" } ] },
		"eth3":{ "name":"eth3", "state":"up", "address":"10.2.0.1", "index":31945, "groups":[ { "group":"239.1.1.1", "mode":"EXCLUDE", "timer":"00:03:50", "sourcesCount":1, "version":3, "uptime":"00:00:30" } ] } }`
	got, err = parseFRRIGMPGroups([]byte(groups))
	want = Rows{
		{"interface": "eth2", "group": "224.0.1.40", "uptime": "00:01:36"},
		{"interface": "eth3", "group": "239.1.1.1", "uptime": "00:00:30"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("groups: %v %v", got, err)
	}

	routes := `{ "239.1.1.1":{
		"*":{ "source":"*", "group":"239.1.1.1", "installed":1, "iif":"lo", "upTime":"00:00:29", "flags":"SC", "oil":{
			"pimreg":{ "outboundInterface":"pimreg", "protocolIgmp":true }, "eth3":{ "outboundInterface":"eth3", "protocolIgmp":true }, "eth2":{ "outboundInterface":"eth2", "protocolPim":true } } },
		"10.1.0.10":{ "source":"10.1.0.10", "group":"239.1.1.1", "installed":1, "iif":"eth1", "upTime":"00:00:19", "flags":"ST", "oil":{
			"eth2":{ "outboundInterface":"eth2" }, "eth3":{ "outboundInterface":"eth3" } } } } }`
	counts := `{ "239.1.1.1":{ "*":{ "lastUsed":19, "packets":1, "bytes":84, "wrongIf":1 }, "10.1.0.10":{ "lastUsed":14, "packets":6, "bytes":504, "wrongIf":1 } } }`
	got, err = parseFRRMulticastRoutes([]byte(routes), []byte(counts))
	want = Rows{
		{"source": "*", "group": "239.1.1.1", "input": "lo", "outputs": "eth2, eth3", "packets": "1", "uptime": "00:00:29"},
		{"source": "10.1.0.10", "group": "239.1.1.1", "input": "eth1", "outputs": "eth2, eth3", "packets": "6", "uptime": "00:00:19"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("routes: %v %v", got, err)
	}

	// A router with PIM on and nothing to say.
	for name, f := range map[string]func() (Rows, error){
		"neighbors": func() (Rows, error) { return parseFRRPIMNeighbors([]byte("{}")) },
		"points":    func() (Rows, error) { return parseFRRPIMRendezvousPoints([]byte("{}")) },
		"groups":    func() (Rows, error) { return parseFRRIGMPGroups([]byte(`{ "totalGroups":0, "watermarkLimit":0 }`)) },
		"routes":    func() (Rows, error) { return parseFRRMulticastRoutes([]byte("{}"), []byte("{}")) },
	} {
		if got, err := f(); err != nil || len(got) != 0 {
			t.Errorf("empty %s: %v %v", name, got, err)
		}
	}
}
