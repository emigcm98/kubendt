package helpers

import (
	"net"
	"reflect"
	"testing"

	"kubendt/types"
)

func TestParseTraceHop(t *testing.T) {
	cases := []struct {
		line    string
		wantTTL int
		wantIP  string
		wantRTT float64
		wantTO  bool
		wantOK  bool
	}{
		{" 1  10.5.0.1  0.123 ms", 1, "10.5.0.1", 0.123, false, true},
		{" 3  10.5.254.2  1.234 ms", 3, "10.5.254.2", 1.234, false, true},
		{" 3  8.8.8.8 [open]  2.005 ms", 3, "8.8.8.8", 2.005, false, true}, // tcptraceroute
		{" 2  fd00:12::2  0.544 ms", 2, "fd00:12::2", 0.544, false, true},
		{" 1  ::1  0.021 ms", 1, "::1", 0.021, false, true},
		{" 5  * * *", 5, "", 0, true, true},
		{" 7  *", 7, "", 0, true, true},
		{"traceroute to 8.8.8.8 (8.8.8.8), 30 hops max, 60 byte packets", 0, "", 0, false, false},
		{"", 0, "", 0, false, false},
	}
	for _, c := range cases {
		ttl, ip, rtt, to, ok := ParseTraceHop(c.line)
		if ok != c.wantOK || ttl != c.wantTTL || ip != c.wantIP || to != c.wantTO || rtt != c.wantRTT {
			t.Errorf("ParseTraceHop(%q) = (%d,%q,%v,%v,%v), want (%d,%q,%v,%v,%v)",
				c.line, ttl, ip, rtt, to, ok, c.wantTTL, c.wantIP, c.wantRTT, c.wantTO, c.wantOK)
		}
	}
}

func TestValidTraceDest(t *testing.T) {
	good := []string{"8.8.8.8", "google.com", "10.5.0.1", "web-server", "a.b.c.d.example.com", "fd00:12::2", "2001:db8::1", "::1"}
	bad := []string{"", "8.8.8.8; rm -rf /", "$(whoami)", "a b", "-flag", "he re.com", "fd00::1; id", "fd00:::1"}
	for _, d := range good {
		if !ValidTraceDest(d) {
			t.Errorf("ValidTraceDest(%q) = false, want true", d)
		}
	}
	for _, d := range bad {
		if ValidTraceDest(d) {
			t.Errorf("ValidTraceDest(%q) = true, want false", d)
		}
	}
}

func TestBFSPath(t *testing.T) {
	// host-0 - switch-0 - router-0 - router-1
	adj := map[string][]string{
		"host-0":   {"switch-0"},
		"switch-0": {"host-0", "router-0"},
		"router-0": {"switch-0", "router-1"},
		"router-1": {"router-0"},
	}

	got := BFSPath(adj, "host-0", "router-0")
	want := []string{"host-0", "switch-0", "router-0"}
	if !equalSlice(got, want) {
		t.Errorf("BFSPath host-0→router-0 = %v, want %v", got, want)
	}

	if p := BFSPath(adj, "router-0", "router-0"); !equalSlice(p, []string{"router-0"}) {
		t.Errorf("BFSPath self = %v, want [router-0]", p)
	}

	// Disconnected (tunnel case): no path.
	adj["ue-0"] = []string{}
	if p := BFSPath(adj, "ue-0", "router-1"); p != nil {
		t.Errorf("BFSPath disconnected = %v, want nil", p)
	}
}

func TestBuildTraceCommand(t *testing.T) {
	icmp := BuildTraceCommand("8.8.8.8", "icmp")
	if !contains(icmp, "-z") {
		t.Errorf("probes must be spaced: %v", icmp)
	}
	if !contains(icmp, "-I") || icmp[len(icmp)-1] != "8.8.8.8" {
		t.Errorf("icmp command = %v", icmp)
	}
	if contains(BuildTraceCommand("x", "udp"), "-I") {
		t.Errorf("udp command should not contain -I")
	}
	tcp := BuildTraceCommand("x", "tcp")
	if tcp[0] != "tcptraceroute" {
		t.Errorf("tcp command should use tcptraceroute, got %v", tcp)
	}
	v6 := BuildTraceCommand("fd00:12::2", "icmp")
	if v6[0] != "traceroute" || v6[1] != "-6" || contains(v6, "-I") || v6[len(v6)-1] != "fd00:12::2" {
		t.Errorf("v6 icmp command should send UDP probes with -6: %v", v6)
	}
	if contains(BuildTraceCommand("10.0.0.1", "udp"), "-6") {
		t.Errorf("a v4 trace should carry no -6")
	}
	if TraceMethodError("fd00:12::2", "tcp", false) == nil {
		t.Errorf("a TCP trace toward v6 has no tool")
	}
	for _, ok := range []struct {
		dest, method string
		metrics      bool
	}{{"fd00:12::2", "icmp", false}, {"fd00:12::2", "tcp", true}, {"10.0.0.1", "tcp", false}} {
		if err := TraceMethodError(ok.dest, ok.method, ok.metrics); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
}

func TestParsePodAddresses(t *testing.T) {
	out := `1: lo    inet 127.0.0.1/8 scope host lo\       valid_lft forever preferred_lft forever
1: lo    inet6 ::1/128 scope host proto kernel_lo \       valid_lft forever preferred_lft forever
1: lo    inet 10.255.0.1/32 scope global lo\       valid_lft forever preferred_lft forever
2: eth0    inet 10.244.1.201/24 brd 10.244.1.255 scope global eth0\       valid_lft forever preferred_lft forever
2: eth0    inet6 fe80::80f9:14ff:fe55:e9b6/64 scope link proto kernel_ll \       valid_lft forever preferred_lft forever
17: eth1@if18    inet 10.0.12.1/30 scope global eth1\       valid_lft forever preferred_lft forever
17: eth1@if18    inet6 fd00:12::1/64 scope global \       valid_lft forever preferred_lft forever
19: uesimtun0    inet 10.45.0.2/32 scope global uesimtun0\       valid_lft forever preferred_lft forever
`
	got := parsePodAddresses(out)
	want := map[string]string{"10.255.0.1": "lo", "10.244.1.201": "eth0", "10.0.12.1": "eth1", "fd00:12::1": "eth1", "10.45.0.2": "uesimtun0"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for ip, iface := range want {
		if got[ip] != iface {
			t.Errorf("%s: got %q, want %q", ip, got[ip], iface)
		}
	}
}

func TestParseTraceUnreachable(t *testing.T) {
	cases := map[string]string{
		" 3  10.5.0.1  0.5 ms !N":  "!N",
		" 2  10.5.1.1  1.0 ms !H":  "!H",
		" 4  10.0.0.1  0.4 ms !X":  "!X",
		" 6  10.0.0.1  0.4 ms !13": "!13",
		" 1  10.5.0.1  0.3 ms":     "",
		" 5  * * *":                "",
	}
	for line, want := range cases {
		if got := ParseTraceUnreachable(line); got != want {
			t.Errorf("ParseTraceUnreachable(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestParseTraceTarget(t *testing.T) {
	cases := map[string]string{
		"traceroute to 8.8.8.8 (8.8.8.8), 30 hops max, 60 byte packets":       "8.8.8.8",
		"traceroute to google.com (142.250.1.2), 30 hops max":                 "142.250.1.2",
		"Tracing the path to 8.8.8.8 on TCP port 80 (http), 30 hops max":      "8.8.8.8",
		"Tracing the path to google.com (142.250.1.2) on TCP port 80":         "142.250.1.2",
		"traceroute to fd00:12::2 (fd00:12::2), 30 hops max, 72 byte packets": "fd00:12::2",
		" 1  10.5.0.1  0.5 ms": "", // not a banner
		"Selected device eth0, address 10.6.0.2, port 33 for out": "", // not a banner
	}
	for line, want := range cases {
		if got := ParseTraceTarget(line); got != want {
			t.Errorf("ParseTraceTarget(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestParseMtrReport(t *testing.T) {
	raw := []byte(`{"report":{"mtr":{"src":"ue-0","dst":"8.8.8.8"},"hubs":[
		{"count":1,"host":"10.5.0.1","Loss%":0.0,"Snt":5,"Last":0.5,"Avg":0.6,"Best":0.4,"Wrst":1.2,"StDev":0.3,"Gmean":0.55},
		{"count":2,"host":"???","Loss%":100.0,"Snt":5,"Last":0.0,"Avg":0.0,"Best":0.0,"Wrst":0.0,"StDev":0.0,"Gmean":0.0},
		{"count":3,"host":"8.8.8.8","Loss%":0.0,"Snt":5,"Last":2.0,"Avg":2.1,"Best":1.9,"Wrst":2.5,"StDev":0.2,"Gmean":2.05}
	]}}`)
	hubs, err := ParseMtrReport(raw)
	if err != nil {
		t.Fatalf("ParseMtrReport error: %v", err)
	}
	if len(hubs) != 3 {
		t.Fatalf("got %d hubs, want 3", len(hubs))
	}
	h0 := hubs[0]
	if h0.Host != "10.5.0.1" || h0.Loss != 0 || h0.Sent != 5 || h0.Avg != 0.6 ||
		h0.Best != 0.4 || h0.Worst != 1.2 || h0.Last != 0.5 || h0.StDev != 0.3 || h0.Gmean != 0.55 {
		t.Errorf("hub[0] mismatch: %+v", h0)
	}
	if hubs[1].Host != "???" || hubs[1].Loss != 100 {
		t.Errorf("hub[1] (timeout) mismatch: %+v", hubs[1])
	}
	if hubs[2].Host != "8.8.8.8" {
		t.Errorf("hub[2] host = %q, want 8.8.8.8", hubs[2].Host)
	}
	if _, err := ParseMtrReport([]byte("not json")); err == nil {
		t.Errorf("ParseMtrReport(garbage) should error")
	}
}

func TestAnnotateTraceHop(t *testing.T) {
	idx := map[string]TraceIPNode{"10.5.0.1": {Pod: "router-0", Iface: "eth2"}}
	topo := NewTraceTopology([]types.LinkSpec{
		{Node: "host-0", LocalIntf: "eth1", PeerNode: "switch-0", PeerIntf: "eth1"},
		{Node: "switch-0", LocalIntf: "eth2", PeerNode: "router-0", PeerIntf: "eth2"},
	}, map[string]bool{"host-0": true, "router-0": true})

	// Resolved + topology path through the switch → "link", a cable per step.
	kind, node, iface, seg, path, legs := AnnotateTraceHop("10.5.0.1", "host-0", idx, topo, nil)
	if kind != "l3" || node != "router-0" || iface != "eth2" || seg != "link" ||
		!equalSlice(path, []string{"host-0", "switch-0", "router-0"}) {
		t.Errorf("l3/link mismatch: kind=%s node=%s iface=%s seg=%s path=%v", kind, node, iface, seg, path)
	}
	want := []TraceLeg{{From: "host-0", To: "switch-0", FromIface: "eth1", ToIface: "eth1"}, {From: "switch-0", To: "router-0", FromIface: "eth2", ToIface: "eth2"}}
	if !reflect.DeepEqual(legs, want) {
		t.Errorf("legs through the switch: got %+v, want %+v", legs, want)
	}

	// Resolved but no topology path from the previous pod → "tunnel", no cable.
	kind, node, _, seg, path, legs = AnnotateTraceHop("10.5.0.1", "gnb", idx, topo, nil)
	if kind != "l3" || node != "router-0" || seg != "tunnel" || !equalSlice(path, []string{"gnb", "router-0"}) || legs != nil {
		t.Errorf("tunnel mismatch: kind=%s node=%s seg=%s path=%v legs=%v", kind, node, seg, path, legs)
	}

	// Unresolved IP → "external".
	kind, node, _, _, _, _ = AnnotateTraceHop("9.9.9.9", "host-0", idx, topo, nil)
	if kind != "external" || node != "" {
		t.Errorf("external mismatch: kind=%s node=%s", kind, node)
	}

	// Unresolved IP inside the cluster infrastructure → "cluster".
	_, podNet, _ := net.ParseCIDR("10.244.2.0/24")
	cluster := &TraceClusterInfo{nets: []*net.IPNet{podNet}, ips: map[string]bool{"10.208.103.21": true}}
	if kind, _, _, _, _, _ = AnnotateTraceHop("10.244.2.1", "host-0", idx, topo, cluster); kind != "cluster" {
		t.Errorf("pod-cidr hop should be cluster, got %s", kind)
	}
	if kind, _, _, _, _, _ = AnnotateTraceHop("10.208.103.21", "host-0", idx, topo, cluster); kind != "cluster" {
		t.Errorf("node-ip hop should be cluster, got %s", kind)
	}
	if kind, _, _, _, _, _ = AnnotateTraceHop("10.208.0.1", "host-0", idx, topo, cluster); kind != "external" {
		t.Errorf("lan gateway should stay external, got %s", kind)
	}
}

// r1 and r2 are joined by two cables (A, B) and round r3; gw hangs from r1 by
// two more (in, out) and ends a tunnel from h1; h3 sits behind a switch.
func traceLab() *TraceTopology {
	link := func(a, ai, b, bi string) types.LinkSpec {
		return types.LinkSpec{Node: a, LocalIntf: ai, PeerNode: b, PeerIntf: bi}
	}
	return NewTraceTopology([]types.LinkSpec{
		link("h1", "eth1", "r1", "eth1"),
		link("r1", "eth2", "r2", "eth1"), link("r1", "eth3", "r2", "eth2"),
		link("r2", "eth3", "h2", "eth1"),
		link("r1", "eth4", "r3", "eth1"), link("r3", "eth2", "r2", "eth4"),
		link("r1", "eth5", "gw", "eth1"), link("r1", "eth6", "gw", "eth2"),
		link("h3", "eth1", "sw", "eth1"), link("sw", "eth2", "r2", "eth5"),
		link("r2", "eth6", "external", "ens18"),
	}, map[string]bool{"h1": true, "h2": true, "h3": true, "r1": true, "r2": true, "r3": true, "gw": true})
}

func TestTraceWay(t *testing.T) {
	topo := traceLab()
	leg := func(from, fi, to, ti string, estimated bool) TraceLeg {
		return TraceLeg{From: from, FromIface: fi, To: to, ToIface: ti, Estimated: estimated}
	}
	for name, tc := range map[string]struct {
		prev, node, iface string
		path              []string
		legs              []TraceLeg
	}{
		"the only cable":                           {"h1", "r1", "eth1", []string{"h1", "r1"}, []TraceLeg{leg("h1", "eth1", "r1", "eth1", false)}},
		"one of two cables, named by the answer":   {"r1", "r2", "eth2", []string{"r1", "r2"}, []TraceLeg{leg("r1", "eth3", "r2", "eth2", false)}},
		"the same from the other end":              {"r2", "r1", "eth2", []string{"r2", "r1"}, []TraceLeg{leg("r2", "eth1", "r1", "eth2", false)}},
		"two cables and a loopback that answers":   {"r1", "r2", "dum0", []string{"r1", "r2"}, []TraceLeg{leg("r1", "", "r2", "", true)}},
		"one cable and a loopback that answers":    {"h2", "r2", "dum0", []string{"h2", "r2"}, []TraceLeg{leg("h2", "eth1", "r2", "eth3", false)}},
		"the far side of the node, round the ring": {"r1", "r2", "eth4", []string{"r1", "r2"}, []TraceLeg{leg("r1", "", "r2", "", true)}},
		"through a switch":                         {"h3", "r2", "eth5", []string{"h3", "sw", "r2"}, []TraceLeg{leg("h3", "eth1", "sw", "eth1", false), leg("sw", "eth2", "r2", "eth5", false)}},
		"a tunnel device across a silent router":   {"h1", "gw", "vx0", []string{"h1", "r1", "gw"}, []TraceLeg{leg("h1", "eth1", "r1", "eth1", true), leg("r1", "", "gw", "", true)}},
		"a router that timed out before the hop":   {"h1", "r3", "eth1", []string{"h1", "r1", "r3"}, []TraceLeg{leg("h1", "eth1", "r1", "eth1", true), leg("r1", "eth4", "r3", "eth1", false)}},
		"a switch and a silent router on the way":  {"h3", "h2", "tun0", []string{"h3", "sw", "r2", "h2"}, []TraceLeg{leg("h3", "eth1", "sw", "eth1", true), leg("sw", "eth2", "r2", "eth5", true), leg("r2", "eth3", "h2", "eth1", true)}},
		"the node itself":                          {"r1", "r1", "eth1", []string{"r1"}, nil},
		"no way there":                             {"h1", "elsewhere", "eth1", nil, nil},
	} {
		path, legs := topo.way(tc.prev, tc.node, tc.iface)
		if !equalSlice(path, tc.path) || !reflect.DeepEqual(legs, tc.legs) {
			t.Errorf("%s: got %v %+v, want %v %+v", name, path, legs, tc.path, tc.legs)
		}
	}
}

// h1 reaches r2's loopback through its tunnel to gw: in by one of gw's
// cables, unseen, and out by the other, which r1 answers for.
func TestTraceWalkSettlesByElimination(t *testing.T) {
	index := map[string]TraceIPNode{"10.99.0.1": {Pod: "gw", Iface: "vx0"}, "10.0.12.1": {Pod: "r1", Iface: "eth6"}, "10.0.200.2": {Pod: "r2", Iface: "dum0"}}
	walk := &traceWalk{topo: traceLab(), index: index, prev: "h1"}

	first := &TraceHop{TTL: 1}
	if amended := walk.add(first, "10.99.0.1"); amended != nil {
		t.Fatalf("nothing to amend yet, got %+v", amended)
	}
	if got := first.Legs[1]; !got.Estimated || got.FromIface != "eth5" || got.ToIface != "eth1" {
		t.Errorf("with nothing known the first cable stands in: %+v", got)
	}

	// r1 answers from eth6, the cable out of gw: the way in was the other one,
	// which it already was, so the first hop stands.
	second := &TraceHop{TTL: 2}
	if amended := walk.add(second, "10.0.12.1"); amended != nil {
		t.Errorf("the first hop was right already, got %+v", amended)
	}
	if got := second.Legs[0]; got.Estimated || got.FromIface != "eth2" || got.ToIface != "eth6" {
		t.Errorf("gw to r1 by the cable r1 answered from: %+v", got)
	}

	// The loopback names no cable, and neither of r1's two to r2 is known.
	third := &TraceHop{TTL: 3}
	walk.add(third, "10.0.200.2")
	if got := third.Legs[0]; !got.Estimated || got.FromIface != "eth2" || got.ToIface != "eth1" {
		t.Errorf("r1 to r2, a guess on the first cable: %+v", got)
	}

	// The other order: out by the first cable makes the way in the second,
	// and the hop already sent comes back amended.
	index["10.0.11.1"] = TraceIPNode{Pod: "r1", Iface: "eth5"}
	walk = &traceWalk{topo: traceLab(), index: index, prev: "h1"}
	first = &TraceHop{TTL: 1}
	walk.add(first, "10.99.0.1")
	amended := walk.add(&TraceHop{TTL: 2}, "10.0.11.1")
	if amended == nil || amended.TTL != 1 || amended.Legs[1].FromIface != "eth6" || amended.Legs[1].ToIface != "eth2" || !amended.Legs[1].Estimated {
		t.Fatalf("want the first hop again with gw's other cable, still a guess, got %+v", amended)
	}

	hops := PutTraceHop(PutTraceHop(PutTraceHop(nil, TraceHop{TTL: 1}), TraceHop{TTL: 2}), *amended)
	if len(hops) != 2 || hops[0].Legs == nil || hops[1].TTL != 2 {
		t.Errorf("a hop sent again takes its place in the list: %+v", hops)
	}
}

func TestBuildMtrCommand(t *testing.T) {
	icmp := BuildMtrCommand("8.8.8.8", "icmp", 5)
	if icmp[0] != "mtr" || !contains(icmp, "--json") || !contains(icmp, "5") || icmp[len(icmp)-1] != "8.8.8.8" {
		t.Errorf("icmp mtr command = %v", icmp)
	}
	if contains(icmp, "-u") || contains(icmp, "-T") {
		t.Errorf("icmp mtr should carry no proto flag: %v", icmp)
	}
	if !contains(BuildMtrCommand("x", "udp", 5), "-u") {
		t.Errorf("udp mtr should contain -u")
	}
	tcp := BuildMtrCommand("x", "tcp", 5)
	if !contains(tcp, "-T") || !contains(tcp, "-P") || !contains(tcp, "80") {
		t.Errorf("tcp mtr should contain -T -P 80: %v", tcp)
	}
	if v6 := BuildMtrCommand("fd00:12::2", "icmp", 5); !contains(v6, "-6") || v6[len(v6)-1] != "fd00:12::2" {
		t.Errorf("v6 mtr should contain -6: %v", v6)
	}
	if contains(icmp, "-6") {
		t.Errorf("a v4 mtr should carry no -6: %v", icmp)
	}
	// Cycles clamped to [1, 60].
	if cyclesArg(BuildMtrCommand("x", "icmp", 0)) != "5" {
		t.Errorf("cycles 0 should default to 5")
	}
	if cyclesArg(BuildMtrCommand("x", "icmp", 999)) != "60" {
		t.Errorf("cycles 999 should clamp to 60")
	}
}

// cyclesArg returns the value passed to mtr's -c flag.
func cyclesArg(cmd []string) string {
	for i, a := range cmd {
		if a == "-c" && i+1 < len(cmd) {
			return cmd[i+1]
		}
	}
	return ""
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Routers that share a gateway address all carry it: a trace to it ends on
// the one that has it up, whichever the pods were read in.
func TestAddressHolder(t *testing.T) {
	r1, r2, r3 := TraceIPNode{Pod: "r1-0", Iface: "eth1v10v4"}, TraceIPNode{Pod: "r2-0", Iface: "eth1v10v4"}, TraceIPNode{Pod: "r3-0", Iface: "eth1v10v4"}
	asked := 0
	up := func(holder string) func(TraceIPNode) bool {
		return func(n TraceIPNode) bool { asked++; return n.Pod == holder }
	}
	if got := addressHolder([]TraceIPNode{r2}, up("")); got != r2 || asked != 0 {
		t.Errorf("an address of one pod: got %+v after %d questions, want r2 and none asked", got, asked)
	}
	for _, holder := range []string{"r1-0", "r2-0", "r3-0"} {
		if got := addressHolder([]TraceIPNode{r3, r1, r2}, up(holder)); got.Pod != holder {
			t.Errorf("held by %s: got %+v", holder, got)
		}
	}
	// None up, the moment of a takeover: the first by name, the same every time.
	if got := addressHolder([]TraceIPNode{r3, r2, r1}, up("")); got != r1 {
		t.Errorf("held by none: got %+v, want r1", got)
	}
}

// A router whose driver reads its interfaces gives the trace its addresses
// by that read: every one of an interface, masks off.
func TestEntryAddresses(t *testing.T) {
	got := entryAddresses([]map[string]string{
		{"interface": "lo", "addresses": "10.255.0.1/32"},
		{"interface": "eth1", "addresses": "10.60.0.2/24,FD00:60::2/64,10.60.0.254/32,fe80::1/64"},
		{"interface": "eth2"},
	})
	want := map[string]string{"10.255.0.1": "lo", "10.60.0.2": "eth1", "fd00:60::2": "eth1", "10.60.0.254": "eth1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
