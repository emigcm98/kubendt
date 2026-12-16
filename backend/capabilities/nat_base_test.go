package capabilities

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestNATBaseStructuredCommands(t *testing.T) {
	var nat NATBase

	if got, want := nat.DisableSNAT("eth0", false),
		[][]string{{"sh", "-c", "iptables -t nat -D POSTROUTING -o eth0 -j MASQUERADE && " + natForget}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DisableSNAT:\n got  %v\n want %v", got, want)
	}

	if got, want := nat.DisableDNAT("eth1", 8080, "10.0.0.5", 80, "tcp", false),
		[][]string{{"sh", "-c", "iptables -t nat -D PREROUTING -i eth1 -p tcp --dport 8080 -j DNAT --to-destination 10.0.0.5:80 && " + natForget}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DisableDNAT:\n got  %v\n want %v", got, want)
	}
}

func TestNATBaseIdempotentCommands(t *testing.T) {
	var nat NATBase

	// The enable variants wrap an idempotent shell one-liner ("check || add").
	snat := nat.EnableSNAT("eth0", false)
	if len(snat) != 1 || len(snat[0]) != 3 || snat[0][0] != "sh" || snat[0][1] != "-c" {
		t.Fatalf("EnableSNAT shape unexpected: %v", snat)
	}
	// A rule that is added forgets the tracked connections, one that was
	// there does not.
	if !strings.Contains(snat[0][2], "MASQUERADE") ||
		!strings.Contains(snat[0][2], "-C POSTROUTING") ||
		!strings.HasSuffix(snat[0][2], "-A POSTROUTING -o eth0 -j MASQUERADE && "+natForget+"; }") {
		t.Errorf("EnableSNAT missing idempotent check/add: %q", snat[0][2])
	}

	dnat := nat.EnableDNAT("eth1", 8080, "10.0.0.5", 80, "tcp", false)
	if len(dnat) != 1 || dnat[0][0] != "sh" {
		t.Fatalf("EnableDNAT shape unexpected: %v", dnat)
	}
	if !strings.Contains(dnat[0][2], "--to-destination 10.0.0.5:80") ||
		!strings.Contains(dnat[0][2], "--dport 8080") {
		t.Errorf("EnableDNAT missing expected rule: %q", dnat[0][2])
	}
}

// A forward on the pod's own interface masquerades what it sends in, by the
// address the pod has when the rule is made, and the last one takes it.
func TestNATBaseForwardOnTheClusterInterface(t *testing.T) {
	var nat NATBase
	masq := "POSTROUTING -m conntrack --ctstate DNAT --ctorigdst $a -j MASQUERADE"
	on := nat.EnableDNAT("eth0", 8080, "10.0.0.5", 80, "tcp", false)[0][2]
	off := nat.DisableDNAT("eth0", 8080, "10.0.0.5", 80, "tcp", false)[0][2]
	for name, c := range map[string]struct{ in, want string }{
		"the pod's address is read when it runs":      {on, "a=$(ip -4 -o addr show dev eth0 scope global"},
		"without one nothing is made":                 {on, `[ -n "$a" ] || { echo "eth0 has no address of this family"; exit 1; }`},
		"the masquerade is added once":                {on, "iptables -t nat -C " + masq + " 2>/dev/null || iptables -t nat -A " + masq + " || exit 1; "},
		"before the forward":                          {on, "|| exit 1; iptables -t nat -C PREROUTING -i eth0"},
		"removed, the forward goes first":             {off, "iptables -t nat -D PREROUTING -i eth0 -p tcp --dport 8080 -j DNAT --to-destination 10.0.0.5:80 && " + natForget + " && {"},
		"and the masquerade if no forward is left":    {off, `iptables -t nat -S PREROUTING | grep -q -- "-i eth0 .*-j DNAT" || {`},
		"by the same rule":                            {off, "iptables -t nat -D " + masq + " 2>/dev/null; true; }"},
		"an IPv6 one reads the address of its family": {nat.EnableDNAT("eth0", 8080, "fd00::5", 80, "tcp", true)[0][2], "a=$(ip -6 -o addr show dev eth0 scope global"},
	} {
		if !strings.Contains(c.in, c.want) {
			t.Errorf("%s: no %q in\n%s", name, c.want, c.in)
		}
	}
	for name, script := range map[string]string{"enable": on, "disable": off} {
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	if other := nat.EnableDNAT("eth1", 8080, "10.0.0.5", 80, "tcp", false)[0][2]; strings.Contains(other, "MASQUERADE") {
		t.Errorf("a forward on a link masquerades nothing: %s", other)
	}
}

func TestNATBaseIPv6(t *testing.T) {
	var nat NATBase
	if got, want := nat.DisableSNAT("eth2", true),
		[][]string{{"sh", "-c", "ip6tables -t nat -D POSTROUTING -o eth2 -j MASQUERADE && " + natForget}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DisableSNAT v6:\n got  %v\n want %v", got, want)
	}
	if got, want := nat.DisableDNAT("eth2", 8080, "fd00:20::10", 80, "tcp", true),
		[][]string{{"sh", "-c", "ip6tables -t nat -D PREROUTING -i eth2 -p tcp --dport 8080 -j DNAT --to-destination [fd00:20::10]:80 && " + natForget}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DisableDNAT v6:\n got  %v\n want %v", got, want)
	}
	snat := nat.EnableSNAT("eth2", true)[0][2]
	if !strings.HasPrefix(snat, "ip6tables -t nat -C POSTROUTING -o eth2") || !strings.Contains(snat, "|| { ip6tables -t nat -A POSTROUTING -o eth2 -j MASQUERADE && "+natForget+"; }") {
		t.Errorf("EnableSNAT v6: %q", snat)
	}
	dnat := nat.EnableDNAT("eth2", 8080, "fd00:20::10", 80, "tcp", true)[0][2]
	if !strings.HasPrefix(dnat, "ip6tables ") || !strings.Contains(dnat, "--to-destination [fd00:20::10]:80 ||") {
		t.Errorf("EnableDNAT v6: %q", dnat)
	}
}

func TestMasqueradedInterfaces(t *testing.T) {
	rules := `-P POSTROUTING ACCEPT
-A POSTROUTING -o eth1 -j MASQUERADE
-A POSTROUTING -s 10.0.0.0/8 -o eth2 -j SNAT --to-source 192.0.2.1
-A POSTROUTING -o eth0 -j MASQUERADE
-A POSTROUTING -o eth1 -p tcp -j MASQUERADE
`
	if got := masqueradedInterfaces(rules); !reflect.DeepEqual(got, []string{"eth1", "eth0"}) {
		t.Errorf("every masqueraded interface, each once: %v", got)
	}
	if got := masqueradedInterfaces("-P POSTROUTING ACCEPT\n"); len(got) != 0 {
		t.Errorf("no NAT: %v", got)
	}
}
