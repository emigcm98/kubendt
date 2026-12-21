package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestMulticastGroupChecks(t *testing.T) {
	for group, want := range map[string]string{
		"239.1.1.1":     "",
		"224.0.1.1":     "",
		"232.5.5.5":     "",
		"":              "a router forwards",
		"10.0.0.1":      "a router forwards",
		"224.0.0.5":     "a router forwards", // OSPF's, which stays on its link
		"ff0e::1":       "a router forwards",
		"239.1.1.1/32":  "a router forwards",
		"239.1.1.1 x":   "a router forwards",
		"240.0.0.1":     "a router forwards",
		"239.1.1.1%lo":  "a router forwards",
		"239.1.1.1; ls": "a router forwards",
	} {
		_, err := multicastGroup(types.ActionEntry{Type: "multicast_join", Iface: "eth1", MulticastGroup: group})
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: got %v, want %q", group, err, want)
		}
	}
}

// A join starts a receiver bound to the group on the interface, in the place
// of one that was there, and every command names the receivers' files.
func TestMulticastReceiverBaseRows(t *testing.T) {
	var b MulticastReceiverBase
	join := b.MulticastJoin("eth1", "239.1.1.1")
	if len(join) != 1 || len(join[0]) != 3 {
		t.Fatalf("a join is one script: %v", join)
	}
	script := join[0][2]
	for _, want := range []string{"i=eth1; g=239.1.1.1; f=/tmp/kubendt-mcast-$i-$g", `iperf -s -u -B "$g%$i" -y C`, `kill "$p"`, "is not an interface of the node"} {
		if !strings.Contains(script, want) {
			t.Errorf("the join lacks %q:\n%s", want, script)
		}
	}
	if strings.Index(script, `kill "$p"`) > strings.Index(script, "iperf -s") {
		t.Error("the old receiver is stopped after the new one starts")
	}
	for name, rows := range map[string][][]string{"leave": b.MulticastLeave("eth1", "239.1.1.1"), "release": b.ReleaseReceivers("eth1"), "read": {multicastRead}} {
		if len(rows) != 1 || !strings.Contains(rows[0][2], "/tmp/kubendt-mcast-") {
			t.Errorf("%s does not name the receivers' files: %v", name, rows)
		}
	}
	if got := b.MulticastLeave("eth1", "239.1.1.1")[0][2]; !strings.HasPrefix(got, "f=/tmp/kubendt-mcast-eth1-239.1.1.1; ") {
		t.Errorf("a leave ends that receiver alone: %s", got)
	}
}

// What the receivers of a host wrote: one with two streams that ended, a
// datagram of the second lost, one that has heard nothing yet, and one on an
// interface with a hyphen in its name.
func TestMulticastGroupsRead(t *testing.T) {
	out := `== eth1 239.1.1.1
20261220223751,10.89.0.3,36908,239.1.1.1,5001,1,0.0-2.1,54390,210473,0.003,0,37,0.000,0
20261220223754,10.89.0.4,49138,239.1.1.1,5001,2,0.0-2.1,52920,210473,0.001,1,37,2.703,0
== eth1 239.2.2.2
== br-lan 239.1.1.1
WARNING: a line that is no stream
20261220223900,192.168.3.10,40000,239.1.1.1,5001,1,0.0-5.0,131320,210112,0.010,0,90,0.000,0
`
	want := Rows{
		{"interface": "br-lan", "group": "239.1.1.1", "source": "192.168.3.10", "streams": "1", "received": "90", "lost": "0"},
		{"interface": "eth1", "group": "239.1.1.1", "source": "10.89.0.4", "streams": "2", "received": "73", "lost": "1"},
		{"interface": "eth1", "group": "239.2.2.2", "source": "", "streams": "0", "received": "0", "lost": "0"},
	}
	if got := parseMulticastGroups(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if got := parseMulticastGroups(""); len(got) != 0 {
		t.Errorf("no receivers: %v", got)
	}
}
