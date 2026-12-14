package capabilities

import (
	"fmt"
	"regexp"
	"strings"

	"kubendt/executor"
)

type NATBase struct{}

// GetSNATInterface reads the masqueraded interface from iptables inside the
// pod (native Linux). VyOS reads its own config instead.
func (NATBase) GetSNATInterface(namespace, podName string) (string, error) {
	out, err := executor.ExecAndGetNetns(namespace, podName, []string{"iptables", "-t", "nat", "-S", "POSTROUTING"})
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "MASQUERADE") {
			if m := regexp.MustCompile(`-o\s+(\S+)`).FindStringSubmatch(line); len(m) > 1 {
				return m[1], nil
			}
		}
	}
	return "", nil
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
	return [][]string{{"sh", "-c", cmd}}
}

func (NATBase) DisableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	return [][]string{{"sh", "-c", fmt.Sprintf("%s -t nat -D PREROUTING -i %s -p %s --dport %d -j DNAT --to-destination %s && %s",
		natTool(v6), iface, protocol, externalPort, natDestination(internalIP, internalPort, v6), natForget)}}
}
