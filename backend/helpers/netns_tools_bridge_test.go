package helpers

import "testing"

func TestToolClassOfBridge(t *testing.T) {
	script := "b=$(ip link show eth1 | sed -n 's/.* master \\([^ ]*\\).*/\\1/p'); bridge vlan add dev eth1 vid 10 pvid untagged"
	if got := toolClassOf([]string{"sh", "-c", script}); got != toolBridge {
		t.Errorf("a script with bridge is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"bridge", "vlan", "show"}); got != toolBridge {
		t.Errorf("bridge vlan show is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "link", "set", "br0", "type", "bridge", "vlan_filtering", "1"}); got != toolBridge {
		t.Errorf("ip ... type bridge is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "link", "set", "eth1", "type", "bridge_slave", "cost", "50"}); got != toolBridge {
		t.Errorf("ip ... type bridge_slave is class %q, want bridge", got)
	}
	// A multicast receiver's commands go where its files are, whatever else they call.
	if got := toolClassOf([]string{"sh", "-c", "i=eth1; g=239.1.1.1; f=/tmp/kubendt-mcast-$i-$g\nip link show \"$i\" >/dev/null"}); got != toolMulticast {
		t.Errorf("a join is class %q, want multicast", got)
	}
	if got := toolProbe(toolMulticast); got != "iperf" {
		t.Errorf("the receiver's tool is %q", got)
	}
	if !keepsFiles(toolMulticast) || !keepsFiles(toolDHCP) || keepsFiles(toolBridge) || keepsFiles(toolTayga) {
		t.Error("a receiver and a DHCP client keep files where they run, a bridge tool and the translator none that is read")
	}
	// Nor a GRE tunnel with its ends, and its relatives are another kind.
	if got := toolClassOf([]string{"sh", "-c", "if ip link show tun0 >/dev/null 2>&1; then ip link set tun0 type gre local 10.0.0.1 remote 10.0.0.2 ttl 64; else ip link add tun0 type gre local 10.0.0.1 remote 10.0.0.2 ttl 64; fi"}); got != toolBridge {
		t.Errorf("gre_add_tunnel's script is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "-d", "link", "show", "type", "gre"}); got != toolBridge {
		t.Errorf("the GRE read is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "link", "show", "type", "gretap"}); got != toolNetns {
		t.Errorf("a gretap listing is class %q, want netns", got)
	}
	// BusyBox's ip makes no VXLAN device and does not read one.
	if got := toolClassOf([]string{"sh", "-c", "if ip link show vxlan10 >/dev/null 2>&1; then ip link set vxlan10 type vxlan id 10; else ip link add vxlan10 type vxlan id 10; fi"}); got != toolBridge {
		t.Errorf("vxlan_add_tunnel's script is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "-d", "link", "show", "type", "vxlan"}); got != toolBridge {
		t.Errorf("the VXLAN read is class %q, want bridge", got)
	}
	if got := toolClassOf([]string{"ip", "link", "add", "br0", "type", "bridge"}); got != toolNetns {
		t.Errorf("a bare ip link add type bridge is class %q, want netns", got)
	}
	if got := toolClassOf([]string{"sh", "-c", "ip link show br0 || ip link add br0 type bridge"}); got != toolNetns {
		t.Errorf("setup_bridge's script is class %q, want netns", got)
	}
	rows := [][]string{{"ip", "link", "set", "eth1", "up"}, {"bridge", "vlan", "add", "dev", "eth1", "vid", "10"}}
	if got := toolClassOfRows(rows); got != toolBridge {
		t.Errorf("rows with bridge are class %q, want bridge", got)
	}
}
