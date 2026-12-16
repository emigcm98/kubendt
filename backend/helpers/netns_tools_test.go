package helpers

import (
	"testing"
	"time"
)

func TestToolClassOf(t *testing.T) {
	cases := []struct {
		argv []string
		want toolClass
	}{
		{[]string{"ip", "addr", "replace", "10.0.0.1/24", "dev", "eth1"}, toolNetns},
		{[]string{"bridge", "link"}, toolBridge},
		{[]string{"ip", "neigh", "replace", "10.0.1.254", "lladdr", "08:00:00:00:00:fe", "dev", "eth1", "nud", "permanent"}, toolBridge},
		{[]string{"ip", "neigh", "del", "10.0.1.254", "dev", "eth1"}, toolBridge},
		{[]string{"ip", "neigh", "show"}, toolNetns},
		{[]string{"sh", "-c", "! ip -o addr show dev eth1 | grep -qF ' 10.0.0.1/24 ' || ip addr del 10.0.0.1/24 dev eth1"}, toolNetns},
		{[]string{"sh", "-c", "ip link set dev eth1 mtu 1450; ip addr replace fd00::1/64 dev eth1"}, toolNetns},
		{[]string{"sh", "-c", "iptables -t nat -C POSTROUTING -o eth0 -j MASQUERADE || iptables -t nat -A POSTROUTING -o eth0 -j MASQUERADE"}, toolIptables},
		{[]string{"iptables", "-t", "nat", "-S", "POSTROUTING"}, toolIptables},
		// A change of NAT forgets the tracked connections, with a tool few images ship.
		{[]string{"sh", "-c", "iptables -t nat -C POSTROUTING -o eth0 -j MASQUERADE || { iptables -t nat -A POSTROUTING -o eth0 -j MASQUERADE && { conntrack -F >/dev/null 2>&1; true; }; }"}, toolConntrack},
		{[]string{"conntrack", "-L"}, toolConntrack},
		{[]string{"sh", "-c", "echo 'no conntrack here'"}, toolNone},
		{[]string{"vtysh", "-c", "configure terminal", "-c", "no ip route 10.1.0.0/16 10.0.0.254"}, toolNone},
		{[]string{"sh", "-c", "vtysh -c 'show running-config' | grep '^ip route 0\\.0\\.0\\.0/0 ' | while read -r l; do vtysh -c 'configure terminal' -c \"no $l\"; done"}, toolNone},
		{[]string{"sh", "-c", "grep -q '^nameserver 8.8.8.8$' /etc/resolv.conf || echo 'nameserver 8.8.8.8' | tee -a /etc/resolv.conf > /dev/null"}, toolNone},
		{[]string{"cat", "/proc/net/dev"}, toolNone},
		// A custom that wraps its script in a shell of its own.
		{[]string{"sh", "-c", "sh -c 'iptables -S FORWARD'"}, toolIptables},
		{[]string{"sh", "-c", "sysctl -w net.ipv4.ip_forward=1 && bash -c \"tc qdisc show dev eth1\""}, toolNetns},
		{[]string{"sh", "-c", "vtysh -c 'ip route 10.1.0.0/16 10.0.0.254'"}, toolNone},
		{[]string{"sh", "-c", "echo 'ip is not a command here'"}, toolNone},
		// The DHCP client and whatever names a file of its own, ahead of the
		// ip calls of the same script.
		{[]string{"sh", "-c", "i=eth1; f=/tmp/kubendt-udhcpc-$i; ip -4 addr flush dev $i"}, toolDHCP},
		{[]string{"sh", "-c", `udhcpc -i "$i" -b`}, toolDHCP},
		{[]string{"sh", "-c", "for p in /tmp/kubendt-udhcpc-*.pid; do cat $p; done"}, toolDHCP},
		{nil, toolNone},
	}
	for _, c := range cases {
		if got := toolClassOf(c.argv); got != c.want {
			t.Errorf("%v: got %q want %q", c.argv, got, c.want)
		}
	}
	rows := [][]string{{"ip", "link", "set", "eth1", "up"}, {"sh", "-c", "iptables -t nat -A POSTROUTING -o eth0 -j MASQUERADE"}}
	if got := toolClassOfRows(rows); got != toolIptables {
		t.Errorf("rows with iptables: got %q", got)
	}
	if got := toolClassOfRows(append([][]string{{"sh", "-c", "iptables -t nat -D POSTROUTING -o eth0 -j MASQUERADE && { conntrack -F; }"}}, rows...)); got != toolConntrack {
		t.Errorf("rows with conntrack ahead of iptables: got %q", got)
	}
	if got := toolProbe(toolConntrack); got != "conntrack" {
		t.Errorf("the conntrack class asks the pod for %q", got)
	}
	rows = append(rows, []string{"sh", "-c", "kill $(cat /tmp/kubendt-udhcpc-eth1.pid)"})
	if got := toolClassOfRows(rows); got != toolDHCP {
		t.Errorf("rows with the DHCP client: got %q", got)
	}
	if toolProbe(toolDHCP) != "udhcpc" {
		t.Errorf("the client's probe: %q", toolProbe(toolDHCP))
	}
}

func TestDefaultToolboxImageFollowsTheVersion(t *testing.T) {
	t.Setenv("KUBENDT_TOOLBOX_IMAGE", "")
	t.Setenv("KUBENDT_CAPTURE_IMAGE", "")
	t.Setenv("KUBENDT_VERSION", "")
	if got := ToolboxImage(); got != "ghcr.io/emigcm98/kubendt-toolbox:latest" {
		t.Errorf("dev backend: %s", got)
	}
	t.Setenv("KUBENDT_VERSION", "1.7.0")
	if got := ToolboxImage(); got != "ghcr.io/emigcm98/kubendt-toolbox:1.7.0" {
		t.Errorf("released backend: %s", got)
	}
	t.Setenv("KUBENDT_TOOLBOX_IMAGE", "nicolaka/netshoot:v0.16")
	if got := ToolboxImage(); got != "nicolaka/netshoot:v0.16" {
		t.Errorf("override: %s", got)
	}
}

// Only what leaves a process in the toolbox is tied to it: the rest never
// asks the cluster.
func TestAppliedNoEarlierThanLeavesOtherActionsAlone(t *testing.T) {
	created := time.Now().Add(-time.Hour)
	for _, rows := range [][][]string{
		nil,
		{{"ip", "addr", "replace", "10.0.0.1/24", "dev", "eth1"}},
		{{"sh", "-c", "iptables -t nat -A POSTROUTING -o eth0 -j MASQUERADE && conntrack -D"}},
		{{"vtysh", "-c", "show running-config"}},
	} {
		if got := AppliedNoEarlierThan("lab", "r-0", rows, created); !got.Equal(created) {
			t.Errorf("%v: %s, want the pod's creation", rows, got)
		}
	}
}
