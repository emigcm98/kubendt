package capabilities

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeDHCPClient struct{ iface, hostname string }

func (f *fakeDHCPClient) DHCPClientEnable(iface, hostname string) [][]string {
	f.iface, f.hostname = iface, hostname
	return [][]string{{"enable"}}
}

func (*fakeDHCPClient) DHCPClientDisable(iface string) [][]string {
	return [][]string{{"disable", iface}}
}

func TestDHCPClientActions(t *testing.T) {
	enable, ok := actions.Lookup("dhcp_client_enable")
	if !ok {
		t.Fatal("dhcp_client_enable is not registered")
	}
	disable, _ := actions.Lookup("dhcp_client_disable")
	run := func(a types.ActionEntry) (*fakeDHCPClient, error) {
		a.Type = "dhcp_client_enable"
		if err := enable.Validate(a); err != nil {
			return nil, err
		}
		f := &fakeDHCPClient{}
		_, err := enable.Run(f, a)
		return f, err
	}
	if f, err := run(types.ActionEntry{Iface: "eth1"}); err != nil || f.iface != "eth1" || f.hostname != "" {
		t.Errorf("plain: got %+v, %v", f, err)
	}
	if f, err := run(types.ActionEntry{Iface: "eth1.10", Hostname: "Laptop-2"}); err != nil || f.iface != "eth1.10" || f.hostname != "laptop-2" {
		t.Errorf("with a name: got %+v, %v", f, err)
	}
	for _, c := range []struct {
		a    types.ActionEntry
		word string
	}{
		{types.ActionEntry{}, "iface"},
		// The pod's own interface is the cluster's to address.
		{types.ActionEntry{Iface: "eth0"}, "protected interface"},
		{types.ActionEntry{Iface: "eth1", Hostname: "a.b"}, "hostname"},
		{types.ActionEntry{Iface: "eth1", Hostname: "-a"}, "hostname"},
	} {
		if _, err := run(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%+v: got %v, want an error with %q", c.a, err, c.word)
		}
	}
	if cmds, err := disable.Run(&fakeDHCPClient{}, types.ActionEntry{Type: "dhcp_client_disable", Iface: "eth1"}); err != nil || !reflect.DeepEqual(cmds, [][]string{{"disable", "eth1"}}) {
		t.Errorf("disable: got %q, %v", cmds, err)
	}
	key := types.ActionEntry{Iface: "eth1"}
	if enable.State != "dhcp_client" || disable.State != "dhcp_client" || !disable.Clears || enable.StateKey(key) != "eth1" || disable.StateKey(key) != "eth1" {
		t.Errorf("state: enable %q key %q, disable %q clears %v", enable.State, enable.StateKey(key), disable.State, disable.Clears)
	}
}

func TestDHCPClientBase(t *testing.T) {
	var b DHCPClientBase
	on := b.DHCPClientEnable("eth1", "laptop")
	off := b.DHCPClientDisable("eth1")
	if len(on) != 1 || len(off) != 1 || on[0][0] != "sh" || off[0][0] != "sh" {
		t.Fatalf("one script each: %q, %q", on, off)
	}
	gone := b.ReleaseInterface("eth1.10")
	if len(gone) != 1 || gone[0][0] != "sh" {
		t.Fatalf("one script to release: %q", gone)
	}
	// Nothing to do where no client ran, and the same undo as a disable.
	if !strings.HasPrefix(gone[0][2], "i=eth1.10; f=/tmp/kubendt-udhcpc-$i; [ -f $f.pid ] || exit 0; ") || !strings.HasSuffix(gone[0][2], dhcpClientUndo) || !strings.HasSuffix(off[0][2], dhcpClientUndo) {
		t.Errorf("release: %s", gone[0][2])
	}
	for name, script := range map[string]string{"enable": on[0][2], "disable": off[0][2], "release": gone[0][2], "read": dhcpClientRead[2], "events": dhcpClientScript} {
		// Every command of the client goes where udhcpc runs, by its name or
		// by a file of its own.
		if !strings.Contains(script, "udhcpc") {
			t.Errorf("%s does not name the client", name)
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	for _, part := range []string{
		"i=eth1; h=laptop; f=/tmp/kubendt-udhcpc-$i; s=/tmp/kubendt-udhcpc.sh",
		// The events script is written before the client that runs it, and
		// a client that was there goes before the new one.
		"cat > $s <<'KUBENDT'\n#!/bin/sh\n",
		"\nKUBENDT\nchmod +x $s; if [ -f $f.pid ]; then",
		`udhcpc -i "$i" -s $s -p $f.pid -x "hostname:${h:-$(hostname)}" -t 4 -T 2 -A 10 -b -R >/dev/null 2>&1`,
		"no answer yet, still asking",
	} {
		if !strings.Contains(on[0][2], part) {
			t.Errorf("enable lacks %q in\n%s", part, on[0][2])
		}
	}
	if b.DHCPClientEnable("eth1", "")[0][2][:13] != "i=eth1; h=; f" {
		t.Errorf("with no name: %q", b.DHCPClientEnable("eth1", "")[0][2][:20])
	}
	for _, part := range []string{
		"i=eth1; f=/tmp/kubendt-udhcpc-$i; if [ -f $f.pid ]",
		`ip -4 addr flush dev "$i"`,
		"ip -4 route replace $line; done < $f.route",
		// The resolver goes back only while it is still the lease's.
		"cmp -s $f.dns /etc/resolv.conf && [ -f /etc/resolv.conf.kubendt ]",
	} {
		if !strings.Contains(off[0][2], part) {
			t.Errorf("disable lacks %q in\n%s", part, off[0][2])
		}
	}
	for _, part := range []string{
		`ip -4 addr replace "$ip/$mask" dev "$interface"`,
		// The pod's own default route is kept once, then the lease's replaces it.
		`[ -f $f.route ] || ip -4 route show default | grep -v " dev $interface" > $f.route`,
		`ip -4 route replace default via "$gw" dev "$interface"`,
		"[ -f /etc/resolv.conf.kubendt ] || cp /etc/resolv.conf /etc/resolv.conf.kubendt",
		// A renewal writes the resolver only while the file is still the lease's.
		`if [ "$1" = bound ] || [ ! -f $f.dns ] || cmp -s $f.dns /etc/resolv.conf; then cat $f.dns.new > /etc/resolv.conf; fi`,
		"mv $f.dns.new $f.dns",
	} {
		if !strings.Contains(dhcpClientScript, part) {
			t.Errorf("the events script lacks %q", part)
		}
	}
}

func TestParseDHCPClient(t *testing.T) {
	out := "eth1|192.168.10.100/24|192.168.10.1|192.168.10.1,9.9.9.9|lan|192.168.10.1|120\neth2||||||\nnoise\n"
	want := Rows{
		{"interface": "eth1", "state": "bound", "address": "192.168.10.100/24", "gateway": "192.168.10.1", "dns": "192.168.10.1, 9.9.9.9", "domain": "lan", "server": "192.168.10.1", "lease": "120"},
		{"interface": "eth2", "state": "asking", "address": "", "gateway": "", "dns": "", "domain": "", "server": "", "lease": ""},
	}
	if got := parseDHCPClient(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if got := parseDHCPClient(""); len(got) != 0 {
		t.Errorf("no client: got %v", got)
	}
}
