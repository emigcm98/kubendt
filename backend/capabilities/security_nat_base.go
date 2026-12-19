package capabilities

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"kubendt/actions"
	"kubendt/executor"
)

type NATBase struct{}

// GetSNATInterfaces reads the masqueraded interfaces from iptables inside the
// pod (native Linux). VyOS reads its own config instead.
func (NATBase) GetSNATInterfaces(namespace, podName string) ([]string, error) {
	out, err := executor.ExecAndGetNetns(namespace, podName, []string{"iptables", "-t", "nat", "-S", "POSTROUTING"})
	if err != nil {
		return nil, err
	}
	return masqueradedInterfaces(string(out)), nil
}

var masqueradeOutRe = regexp.MustCompile(`-o\s+(\S+)`)

// masqueradedInterfaces lists the interfaces of the MASQUERADE rules of
// `iptables -t nat -S POSTROUTING`, each once, in the order of the rules.
func masqueradedInterfaces(rules string) []string {
	var out []string
	for _, line := range strings.Split(rules, "\n") {
		if !strings.Contains(line, "MASQUERADE") {
			continue
		}
		if m := masqueradeOutRe.FindStringSubmatch(line); len(m) > 1 && !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// The same rules through iptables or ip6tables; both come in the toolbox
// for images that ship neither.
func natTool(v6 bool) string {
	if v6 {
		return "ip6tables"
	}
	return "iptables"
}

// An IPv6 destination needs brackets before the port.
func natDestination(internalIP string, internalPort int, v6 bool) string {
	if v6 {
		return fmt.Sprintf("[%s]:%d", internalIP, internalPort)
	}
	return fmt.Sprintf("%s:%d", internalIP, internalPort)
}

// natForget empties the table of tracked connections after a change of NAT.
// The kernel decides a connection's translation at its first packet: one
// that began before a rule keeps going without it, and one that had it
// keeps it after the rule is gone, for as long as its packets keep it alive.
// conntrack comes in the toolbox for the images that ship none.
const natForget = "{ conntrack -F >/dev/null 2>&1; true; }"

// SNAT (MASQUERADE) idempotent
func (NATBase) EnableSNAT(iface string, v6 bool) [][]string {
	t := natTool(v6)
	cmd := fmt.Sprintf(
		"%s -t nat -C POSTROUTING -o %s -j MASQUERADE || { %s -t nat -A POSTROUTING -o %s -j MASQUERADE && %s; }",
		t, iface, t, iface, natForget,
	)
	return [][]string{{"sh", "-c", cmd}}
}

func (NATBase) DisableSNAT(iface string, v6 bool) [][]string {
	return [][]string{{"sh", "-c", fmt.Sprintf("%s -t nat -D POSTROUTING -o %s -j MASQUERADE && %s", natTool(v6), iface, natForget)}}
}

// natIn is the rule that masquerades, on their way in, the connections a port
// forward on the pod's own interface took. They come from the cluster's
// network, which the server behind answers through its own pod interface,
// past the node: coming from the node, the answer returns through it. The
// rule matches what was sent to the pod's address, read when it runs.
func natIn(t string, v6 bool) (address, rule string) {
	family := "-4"
	if v6 {
		family = "-6"
	}
	address = fmt.Sprintf(`a=$(ip %s -o addr show dev %s scope global | awk '{print $4; exit}' | cut -d/ -f1)`, family, actions.ProtectedInterface)
	return address, t + " -t nat %s POSTROUTING -m conntrack --ctstate DNAT --ctorigdst $a -j MASQUERADE"
}

// DNAT (port-forward) idempotent
func (NATBase) EnableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	t := natTool(v6)
	to := natDestination(internalIP, internalPort, v6)
	cmd := fmt.Sprintf(
		"%s -t nat -C PREROUTING -i %s -p %s --dport %d -j DNAT --to-destination %s || "+
			"{ %s -t nat -A PREROUTING -i %s -p %s --dport %d -j DNAT --to-destination %s && %s; }",
		t, iface, protocol, externalPort, to,
		t, iface, protocol, externalPort, to, natForget,
	)
	if iface == actions.ProtectedInterface {
		address, rule := natIn(t, v6)
		cmd = fmt.Sprintf(`%s; [ -n "$a" ] || { echo "%s has no address of this family"; exit 1; }; %s 2>/dev/null || %s || exit 1; `,
			address, iface, fmt.Sprintf(rule, "-C"), fmt.Sprintf(rule, "-A")) + cmd
	}
	return [][]string{{"sh", "-c", cmd}}
}

// DisableDNAT takes the masquerade of natIn with the last forward on the
// pod's own interface.
func (NATBase) DisableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	t := natTool(v6)
	cmd := fmt.Sprintf("%s -t nat -D PREROUTING -i %s -p %s --dport %d -j DNAT --to-destination %s && %s",
		t, iface, protocol, externalPort, natDestination(internalIP, internalPort, v6), natForget)
	if iface == actions.ProtectedInterface {
		address, rule := natIn(t, v6)
		cmd += fmt.Sprintf(` && { %s -t nat -S PREROUTING | grep -q -- "-i %s .*-j DNAT" || { %s; %s 2>/dev/null; true; }; }`,
			t, iface, address, fmt.Sprintf(rule, "-D"))
	}
	return [][]string{{"sh", "-c", cmd}}
}
