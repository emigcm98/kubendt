package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeDNS struct {
	server DNSServer
	name   string
	addrs  []string
}

func (f *fakeDNS) DNSSetServer(s DNSServer) [][]string {
	f.server = s
	return [][]string{{"set"}}
}
func (*fakeDNS) DNSRemoveServer() [][]string { return [][]string{{"remove"}} }
func (f *fakeDNS) DNSAddHost(name string, addresses []string) [][]string {
	f.name, f.addrs = name, addresses
	return [][]string{{"add"}}
}
func (*fakeDNS) DNSRemoveHost(name string) [][]string { return [][]string{{"remove", name}} }

func TestDNSServerActions(t *testing.T) {
	run := func(a types.ActionEntry) (*fakeDNS, [][]string, error) {
		d, ok := actions.Lookup(a.Type)
		if !ok {
			t.Fatalf("%s is not registered", a.Type)
		}
		if err := d.Validate(a); err != nil {
			return nil, nil, err
		}
		f := &fakeDNS{}
		cmds, err := d.Run(f, a)
		return f, cmds, err
	}
	f, _, err := run(types.ActionEntry{Type: "dns_set_server", Addresses: []string{"192.168.1.1", "FD00::1"}, Prefixes: []string{"192.168.1.0/24"}, DNSServers: []string{"9.9.9.9"}})
	if want := (DNSServer{Addresses: []string{"192.168.1.1", "fd00::1"}, AllowFrom: []string{"192.168.1.0/24"}, Upstream: []string{"9.9.9.9"}}); err != nil || !reflect.DeepEqual(f.server, want) {
		t.Errorf("set: got %+v, %v", f, err)
	}
	f, _, err = run(types.ActionEntry{Type: "dns_add_host", Hostname: "NAS.lan", Addresses: []string{"192.168.1.50", "fd00::50"}})
	if err != nil || f.name != "nas.lan" || !reflect.DeepEqual(f.addrs, []string{"192.168.1.50", "fd00::50"}) {
		t.Errorf("add host: got %+v, %v", f, err)
	}
	if _, cmds, err := run(types.ActionEntry{Type: "dns_remove_host", Hostname: "NAS.lan"}); err != nil || !reflect.DeepEqual(cmds, [][]string{{"remove", "nas.lan"}}) {
		t.Errorf("remove host: got %q, %v", cmds, err)
	}
	for _, c := range []struct {
		a    types.ActionEntry
		word string
	}{
		{types.ActionEntry{Type: "dns_set_server"}, "addresses"},
		{types.ActionEntry{Type: "dns_set_server", Addresses: []string{"192.168.1.1", "192.168.1.1"}}, "twice"},
		{types.ActionEntry{Type: "dns_set_server", Addresses: []string{"192.168.1.1"}, DNSServers: []string{"192.168.1.1"}}, "cannot ask itself"},
		{types.ActionEntry{Type: "dns_set_server", Addresses: []string{"192.168.1.1"}, Prefixes: []string{"192.168.1.5/24"}}, "network prefixes"},
		{types.ActionEntry{Type: "dns_add_host", Hostname: "bad_name", Addresses: []string{"10.0.0.1"}}, "DNS name"},
		{types.ActionEntry{Type: "dns_add_host", Hostname: "nas.lan"}, "addresses"},
		{types.ActionEntry{Type: "dns_add_host", Hostname: "nas.lan", Addresses: []string{"10.0.0.1", "10.0.0.1"}}, "twice"},
		{types.ActionEntry{Type: "dns_remove_host"}, "hostname"},
	} {
		if _, _, err := run(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%+v: got %v, want an error with %q", c.a, err, c.word)
		}
	}
	add, _ := actions.Lookup("dns_add_host")
	rm, _ := actions.Lookup("dns_remove_host")
	if add.StateKey(types.ActionEntry{Hostname: "NAS.lan"}) != rm.StateKey(types.ActionEntry{Hostname: "nas.LAN"}) {
		t.Error("a name's key depends on its case")
	}
}
