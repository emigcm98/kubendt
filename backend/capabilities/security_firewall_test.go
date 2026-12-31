package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

func TestFirewallRuleOf(t *testing.T) {
	base := types.ActionEntry{Type: "firewall_add_rule", Chain: "forward", Rule: 10, Action: "accept"}
	with := func(f func(a *types.ActionEntry)) types.ActionEntry {
		a := base
		f(&a)
		return a
	}
	bad := map[string]types.ActionEntry{
		"chain":              with(func(a *types.ActionEntry) { a.Chain = "prerouting" }),
		"verdict":            with(func(a *types.ActionEntry) { a.Action = "log" }),
		"number zero":        with(func(a *types.ActionEntry) { a.Rule = 0 }),
		"number too high":    with(func(a *types.ActionEntry) { a.Rule = 10000 }),
		"protocol":           with(func(a *types.ActionEntry) { a.Protocol = "sctp" }),
		"port without proto": with(func(a *types.ActionEntry) { a.DstPort = 22 }),
		"port on icmp":       with(func(a *types.ActionEntry) { a.Protocol, a.DstPort = "icmp", 22 }),
		"in on output":       with(func(a *types.ActionEntry) { a.Chain, a.InIface = "output", "eth1" }),
		"out on input":       with(func(a *types.ActionEntry) { a.Chain, a.OutIface = "input", "eth1" }),
		"state":              with(func(a *types.ActionEntry) { a.ConnState = []string{"untracked"} }),
		"mixed families":     with(func(a *types.ActionEntry) { a.SrcCIDR, a.DstCIDR = "10.0.0.0/8", "fd00::/64" }),
		"family against":     with(func(a *types.ActionEntry) { a.Family, a.SrcCIDR = "4", "fd00::1" }),
	}
	add, _ := actions.Lookup("firewall_add_rule")
	for name, a := range bad {
		err := add.Validate(a)
		if err == nil {
			_, err = firewallRuleOf(a)
		}
		if err == nil {
			t.Errorf("%s: accepted %+v", name, a)
		}
	}

	r, err := firewallRuleOf(with(func(a *types.ActionEntry) {
		a.DstCIDR, a.Protocol, a.ConnState = "fd00::10", "icmp", []string{"new", "established", "new"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !r.V6 || !reflect.DeepEqual(r.States, []string{"new", "established"}) {
		t.Errorf("family from the address and states once each, got %+v", r)
	}
}

func TestFirewallKeysMeet(t *testing.T) {
	add := types.ActionEntry{Chain: "forward", Rule: 10, SrcCIDR: "fd00::/64"}
	remove := types.ActionEntry{Chain: "forward", Rule: 10, Family: "6"}
	if keyFirewallRule(add) != keyFirewallRule(remove) {
		t.Errorf("an add and its remove key apart: %q %q", keyFirewallRule(add), keyFirewallRule(remove))
	}
	if keyFirewallRule(types.ActionEntry{Chain: "forward", Rule: 10}) == keyFirewallRule(remove) {
		t.Error("the two families share a key")
	}
}

func TestFirewallBaseCommands(t *testing.T) {
	var fw FirewallBase
	add := fw.AddFirewallRule(FirewallRule{V6: true, Chain: "input", Number: 20, Action: "reject", InIface: "eth1",
		Source: "fd00::/64", Protocol: "icmp", States: []string{"new"}})
	if len(add) != 1 || add[0][0] != "sh" || add[0][1] != "-c" {
		t.Fatalf("one sh -c row, got %v", add)
	}
	script := add[0][2]
	for _, want := range []string{
		"set -- -i 'eth1' -s fd00::/64 -p ipv6-icmp -m conntrack --ctstate NEW -m comment --comment kubendt-20 -j REJECT;",
		`ip6tables -R INPUT "$i" "$@"`, `ip6tables -I INPUT "$p" "$@"`, `ip6tables -A INPUT "$@"`,
		`$(f+1)=="kubendt-20"`, "substr($(f+1),9)+0>20",
		"bridge-nf-call-$f",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("add script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, " iptables ") && strings.Contains(script, "iptables -R") {
		t.Errorf("an IPv6 rule went to iptables:\n%s", script)
	}

	remove := fw.RemoveFirewallRule(false, "forward", 7)[0][2]
	if !strings.HasPrefix(remove, "while i=$(iptables -S FORWARD") || !strings.Contains(remove, `iptables -D FORWARD "$i"`) {
		t.Errorf("remove script: %s", remove)
	}
	if got := fw.SetFirewallPolicy(false, "output", "drop")[0][2]; !strings.HasSuffix(got, "; iptables -P OUTPUT DROP") {
		t.Errorf("policy script: %s", got)
	}
}

// From an FRR pod on dev, through the toolbox.
const iptablesVS = `-P INPUT DROP -c 7 516
-P FORWARD DROP -c 4 336
-P OUTPUT ACCEPT -c 0 0
-N EDGE
-A INPUT -p tcp -m tcp --dport 2000 -m comment --comment kubendt-1 -c 1 60 -j REJECT --reject-with tcp-reset
-A INPUT -p icmp -c 2 168 -j LOG --log-prefix KNDTPROBE
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment "kept by hand" -c 2 168 -j ACCEPT
-A FORWARD -j EDGE
`

func TestParseFirewallRules(t *testing.T) {
	rows := parseFirewallRules(iptablesVS, "4")
	want := Rows{
		{"family": "4", "chain": "input", "rule": "policy", "match": "", "action": "drop", "packets": "7", "bytes": "516"},
		{"family": "4", "chain": "forward", "rule": "policy", "match": "", "action": "drop", "packets": "4", "bytes": "336"},
		{"family": "4", "chain": "output", "rule": "policy", "match": "", "action": "accept", "packets": "0", "bytes": "0"},
		{"family": "4", "chain": "input", "rule": "1", "match": "-p tcp -m tcp --dport 2000", "action": "reject --reject-with tcp-reset", "packets": "1", "bytes": "60"},
		{"family": "4", "chain": "input", "rule": "", "match": "-p icmp", "action": "LOG --log-prefix KNDTPROBE", "packets": "2", "bytes": "168"},
		{"family": "4", "chain": "input", "rule": "", "match": `-m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment "kept by hand"`, "action": "accept", "packets": "2", "bytes": "168"},
		{"family": "4", "chain": "forward", "rule": "", "match": "", "action": "EDGE", "packets": "", "bytes": ""},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got\n%v\nwant\n%v", rows, want)
	}
}
