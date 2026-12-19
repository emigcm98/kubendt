package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

type fakeWG struct {
	iface WGInterface
	peer  WGPeer
}

func (f *fakeWG) WGAddInterface(i WGInterface) [][]string {
	f.iface = i
	return [][]string{{"add"}}
}
func (*fakeWG) WGRemoveInterface(iface string) [][]string { return [][]string{{"remove", iface}} }
func (f *fakeWG) WGAddPeer(p WGPeer) [][]string {
	f.peer = p
	return [][]string{{"peer"}}
}
func (*fakeWG) WGRemovePeer(iface, key string) [][]string { return [][]string{{"unpeer", iface, key}} }

const (
	wgPrivate = "OGGW7r4sQ0ZsYq0dHQmvV9kF1oB4yq1y2b6cQH0mXkE="
	wgPublic  = "Mz25PzvqLX5q+XEWpgveN3Hw9HL3blD9Vfcz8CdqA2I="
)

func TestWireGuardActions(t *testing.T) {
	run := func(a types.ActionEntry) (*fakeWG, [][]string, error) {
		d, ok := actions.Lookup(a.Type)
		if !ok {
			t.Fatalf("%s is not registered", a.Type)
		}
		if err := d.Validate(a); err != nil {
			return nil, nil, err
		}
		f := &fakeWG{}
		cmds, err := d.Run(f, a)
		return f, cmds, err
	}
	f, _, err := run(types.ActionEntry{Type: "wg_add_interface", Iface: "wg0", PrivateKey: wgPrivate, ListenPort: 51820, CIDR: "10.8.0.1/24"})
	if want := (WGInterface{Iface: "wg0", PrivateKey: wgPrivate, ListenPort: 51820, CIDR: "10.8.0.1/24"}); err != nil || f.iface != want {
		t.Errorf("an interface: got %+v, %v", f, err)
	}
	if f, _, err := run(types.ActionEntry{Type: "wg_add_interface", Iface: "wg1"}); err != nil || f.iface != (WGInterface{Iface: "wg1"}) {
		t.Errorf("an interface with a key and a port of the node's own: got %+v, %v", f, err)
	}
	f, _, err = run(types.ActionEntry{Type: "wg_add_peer", Iface: "wg0", Name: "laptop", PublicKey: wgPublic, Endpoint: "[2001:DB8::2]:51820",
		AllowedIPs: []string{"10.8.0.2/32", "192.168.1.0/24"}, Keepalive: 25, PresharedKey: wgPrivate, NoRoute: true})
	want := WGPeer{Iface: "wg0", Name: "laptop", PublicKey: wgPublic, PresharedKey: wgPrivate, EndpointHost: "2001:db8::2", EndpointPort: 51820,
		AllowedIPs: []string{"10.8.0.2/32", "192.168.1.0/24"}, Keepalive: 25, NoRoute: true}
	if err != nil || !reflect.DeepEqual(f.peer, want) {
		t.Errorf("a peer: got %+v, %v", f, err)
	}
	if _, cmds, err := run(types.ActionEntry{Type: "wg_remove_peer", Iface: "wg0", PublicKey: wgPublic}); err != nil || !reflect.DeepEqual(cmds, [][]string{{"unpeer", "wg0", wgPublic}}) {
		t.Errorf("a peer removed: %v, %v", cmds, err)
	}
	if _, cmds, err := run(types.ActionEntry{Type: "wg_remove_interface", Iface: "wg0"}); err != nil || !reflect.DeepEqual(cmds, [][]string{{"remove", "wg0"}}) {
		t.Errorf("an interface removed: %v, %v", cmds, err)
	}

	peer := func(change func(*types.ActionEntry)) types.ActionEntry {
		a := types.ActionEntry{Type: "wg_add_peer", Iface: "wg0", PublicKey: wgPublic, AllowedIPs: []string{"10.8.0.2/32"}}
		change(&a)
		return a
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		word string
	}{
		"an interface named as a link":          {types.ActionEntry{Type: "wg_add_interface", Iface: "eth1"}, "named wg<N>"},
		"a private key that is no key":          {types.ActionEntry{Type: "wg_add_interface", Iface: "wg0", PrivateKey: "secret"}, "private_key must be a WireGuard key"},
		"a key of the wrong length":             {types.ActionEntry{Type: "wg_add_interface", Iface: "wg0", PrivateKey: "c2VjcmV0"}, "32 bytes"},
		"an address with no prefix that parses": {types.ActionEntry{Type: "wg_add_interface", Iface: "wg0", CIDR: "10.8.0.300/24"}, "cidr"},
		"a peer with no public key":             {peer(func(a *types.ActionEntry) { a.PublicKey = "" }), "public_key"},
		"a peer on a link":                      {peer(func(a *types.ActionEntry) { a.Iface = "eth1" }), "named wg<N>"},
		"a peer with nothing behind it":         {peer(func(a *types.ActionEntry) { a.AllowedIPs = nil }), "allowed_ips"},
		"an address where a network goes":       {peer(func(a *types.ActionEntry) { a.AllowedIPs = []string{"192.168.1.10/24"} }), "192.168.1.10/24"},
		"a network twice":                       {peer(func(a *types.ActionEntry) { a.AllowedIPs = []string{"10.8.0.2/32", "10.8.0.2/32"} }), "twice"},
		"an endpoint with no port":              {peer(func(a *types.ActionEntry) { a.Endpoint = "198.51.100.2" }), "endpoint"},
		"an endpoint by name":                   {peer(func(a *types.ActionEntry) { a.Endpoint = "vpn.example:51820" }), "endpoint"},
		"a keepalive of a day":                  {peer(func(a *types.ActionEntry) { a.Keepalive = 86400 }), "keepalive"},
		"a preshared key that is no key":        {peer(func(a *types.ActionEntry) { a.PresharedKey = "x" }), "preshared_key"},
		"a name with a space":                   {peer(func(a *types.ActionEntry) { a.Name = "my laptop" }), "name"},
		"a peer removed by no key":              {types.ActionEntry{Type: "wg_remove_peer", Iface: "wg0", PublicKey: "x"}, "public_key"},
	} {
		if _, _, err := run(c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c.word)
		}
	}

	// A peer is told from the others of its interface by its key, and an
	// interface that goes takes what the history holds of it.
	a, b := actions.Lookup("wg_add_peer")
	if !b || a.StateKey(types.ActionEntry{Iface: "wg0", PublicKey: wgPublic}) == a.StateKey(types.ActionEntry{Iface: "wg1", PublicKey: wgPublic}) {
		t.Error("the same peer on two interfaces shares a row")
	}
}

func TestWGRows(t *testing.T) {
	dump := "wg0\tPRIVATE\tPUBLIC0\t51820\toff\n" +
		"wg0\tPEERB\tPRESHARED\t203.0.113.2:60142\t10.8.0.3/32,192.168.2.0/24\t1797268982\t1204\t988\t25\n" +
		"wg0\tPEERA\t(none)\t(none)\t10.8.0.2/32\t0\t0\t0\toff\n" +
		"wg1\tPRIVATE\tPUBLIC1\t0\toff\n"
	interfaces, peers := WGRows(dump, 1797268990, map[string]string{"PEERA": "user", "PEERB": "admin"})
	wantI := Rows{
		{"interface": "wg0", "public_key": "PUBLIC0", "listen_port": "51820", "peers": "2"},
		{"interface": "wg1", "public_key": "PUBLIC1", "listen_port": "", "peers": "0"},
	}
	wantP := Rows{
		{"interface": "wg0", "name": "admin", "public_key": "PEERB", "endpoint": "203.0.113.2:60142", "allowed_ips": "10.8.0.3/32, 192.168.2.0/24", "handshake": "8", "received": "1204", "sent": "988", "keepalive": "25"},
		{"interface": "wg0", "name": "user", "public_key": "PEERA", "endpoint": "", "allowed_ips": "10.8.0.2/32", "handshake": "never", "received": "0", "sent": "0", "keepalive": ""},
	}
	if !reflect.DeepEqual(interfaces, wantI) {
		t.Errorf("interfaces:\n got  %v\n want %v", interfaces, wantI)
	}
	if !reflect.DeepEqual(peers, wantP) {
		t.Errorf("peers:\n got  %v\n want %v", peers, wantP)
	}
	for _, rows := range [][]map[string]string{interfaces, peers} {
		for _, row := range rows {
			for _, v := range row {
				if v == "PRIVATE" || v == "PRESHARED" {
					t.Errorf("a key the node keeps to itself is in a row: %v", row)
				}
			}
		}
	}
	if i, p := WGRows("", 0, nil); len(i) != 0 || len(p) != 0 {
		t.Errorf("no interface: %v %v", i, p)
	}
}
