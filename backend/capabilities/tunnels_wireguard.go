package capabilities

import (
	"encoding/base64"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// WireGuardCapable is a node that ends WireGuard tunnels: an interface with
// a key of its own and the peers it talks to, each known by its public key.
// The interface is one like any other once it is there, so its addresses,
// routes, NAT and firewall rules go through the actions of those.
type WireGuardCapable interface {
	WGAddInterface(i WGInterface) [][]string
	WGRemoveInterface(iface string) [][]string
	WGAddPeer(p WGPeer) [][]string
	WGRemovePeer(iface, publicKey string) [][]string
}

// WGInterface is what wg_add_interface describes. With no private key the
// node makes one, which lasts until it restarts; with no port it listens on
// one the kernel picks, enough for the side that calls.
type WGInterface struct {
	Iface      string
	PrivateKey string
	ListenPort int
	CIDR       string
}

// WGPeer is what wg_add_peer describes, written whole. AllowedIPs are the
// addresses the peer may send from and the ones sent to it, and they are
// routed through the interface unless NoRoute says the routes come apart.
type WGPeer struct {
	Iface        string
	Name         string
	PublicKey    string
	PresharedKey string
	EndpointHost string
	EndpointPort int
	AllowedIPs   []string
	Keepalive    int
	NoRoute      bool
}

// wg<N> is the name VyOS takes for one, and a name no link end may carry.
var wgNameRe = regexp.MustCompile(`^wg\d{1,4}$`)

// IsWireGuardName says whether name is one a WireGuard interface carries.
func IsWireGuardName(name string) bool { return wgNameRe.MatchString(name) }

func wgName(a types.ActionEntry) error {
	if !IsWireGuardName(a.Iface) {
		return fmt.Errorf("%s: a WireGuard interface is named wg<N> (wg0, wg1), got %q", a.Type, a.Iface)
	}
	return nil
}

// wgKey checks a key as WireGuard writes one, 32 bytes in base64.
func wgKey(a types.ActionEntry, field, key string) error {
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 32 {
		return fmt.Errorf("%s: %s must be a WireGuard key, 32 bytes in base64 as `wg genkey` and `wg pubkey` print them", a.Type, field)
	}
	return nil
}

func wgInterface(a types.ActionEntry) (WGInterface, error) {
	if err := wgName(a); err != nil {
		return WGInterface{}, err
	}
	if a.PrivateKey != "" {
		if err := wgKey(a, "private_key", a.PrivateKey); err != nil {
			return WGInterface{}, err
		}
	}
	if a.ListenPort < 0 || a.ListenPort > 65535 {
		return WGInterface{}, fmt.Errorf("%s: listen_port must be between 1 and 65535, got %d", a.Type, a.ListenPort)
	}
	if a.CIDR != "" {
		if _, _, err := net.ParseCIDR(a.CIDR); err != nil {
			return WGInterface{}, fmt.Errorf("%s: cidr is the interface's address with its prefix length, like 10.8.0.1/24, got %q", a.Type, a.CIDR)
		}
	}
	return WGInterface{Iface: a.Iface, PrivateKey: a.PrivateKey, ListenPort: a.ListenPort, CIDR: a.CIDR}, nil
}

var wgPeerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

func wgPeer(a types.ActionEntry) (WGPeer, error) {
	fail := func(format string, args ...any) (WGPeer, error) {
		return WGPeer{}, fmt.Errorf(a.Type+": "+format, args...)
	}
	if err := wgName(a); err != nil {
		return WGPeer{}, err
	}
	if err := wgKey(a, "public_key", a.PublicKey); err != nil {
		return WGPeer{}, err
	}
	p := WGPeer{Iface: a.Iface, Name: a.Name, PublicKey: a.PublicKey, PresharedKey: a.PresharedKey, Keepalive: a.Keepalive, NoRoute: a.NoRoute}
	if a.Name != "" && !wgPeerNameRe.MatchString(a.Name) {
		return fail("name is a word of letters, digits, dots and hyphens, got %q", a.Name)
	}
	if a.PresharedKey != "" {
		if err := wgKey(a, "preshared_key", a.PresharedKey); err != nil {
			return WGPeer{}, err
		}
	}
	if a.Endpoint != "" {
		host, port, err := net.SplitHostPort(a.Endpoint)
		n, _ := strconv.Atoi(port)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || n < 1 || n > 65535 {
			return fail("endpoint is the peer's address and port, like 198.51.100.2:51820 or [2001:db8::2]:51820, got %q", a.Endpoint)
		}
		p.EndpointHost, p.EndpointPort = ip.String(), n
	}
	if len(a.AllowedIPs) == 0 {
		return fail("allowed_ips names the addresses behind the peer, its own in the tunnel for one")
	}
	seen := map[string]bool{}
	for _, s := range a.AllowedIPs {
		_, n, err := net.ParseCIDR(s)
		if err != nil || n.String() != s {
			return fail("allowed_ips are networks, like 10.8.0.2/32 or 192.168.1.0/24, got %q", s)
		}
		if seen[s] {
			return fail("allowed_ips holds %s twice", s)
		}
		seen[s] = true
	}
	p.AllowedIPs = a.AllowedIPs
	if a.Keepalive < 0 || a.Keepalive > 65535 {
		return fail("keepalive must be between 0 and 65535 seconds, got %d", a.Keepalive)
	}
	return p, nil
}

func keyWGPeer(a types.ActionEntry) string { return a.Iface + " " + a.PublicKey }

func init() {
	actions.Register[WireGuardCapable](
		actions.Capability{ID: "WireGuardCapable", Family: actions.FamilyTunnels, Label: "WireGuard", Description: "A node that ends WireGuard tunnels: an interface with its own key and the peers it talks to. A key the node made itself is lost when it restarts, give one to keep it."},
		actions.Action[WireGuardCapable]{Type: "wg_add_interface", Label: "Add interface", Params: actions.P(actions.Iface, actions.PrivateKey, actions.ListenPort, actions.CIDR.Optional()), State: "wg_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c WireGuardCapable, a types.ActionEntry) ([][]string, error) {
				i, err := wgInterface(a)
				if err != nil {
					return nil, err
				}
				return c.WGAddInterface(i), nil
			}},
		actions.Action[WireGuardCapable]{Type: "wg_remove_interface", Label: "Remove interface", Params: actions.P(actions.Iface), State: "wg_interface", Key: keyIface, Clears: true, RemovesIface: true,
			Run: func(c WireGuardCapable, a types.ActionEntry) ([][]string, error) {
				if err := wgName(a); err != nil {
					return nil, err
				}
				return c.WGRemoveInterface(a.Iface), nil
			}},
		actions.Action[WireGuardCapable]{Type: "wg_add_peer", Label: "Add peer", Params: actions.P(actions.Iface, actions.PublicKey, actions.AllowedIPs, actions.Endpoint, actions.Keepalive.Optional(), actions.PresharedKey, actions.PeerName, actions.NoRoute), State: "wg_peer", Key: keyWGPeer,
			Run: func(c WireGuardCapable, a types.ActionEntry) ([][]string, error) {
				p, err := wgPeer(a)
				if err != nil {
					return nil, err
				}
				return c.WGAddPeer(p), nil
			}},
		actions.Action[WireGuardCapable]{Type: "wg_remove_peer", Label: "Remove peer", Params: actions.P(actions.Iface, actions.PublicKey), State: "wg_peer", Key: keyWGPeer, Clears: true,
			Run: func(c WireGuardCapable, a types.ActionEntry) ([][]string, error) {
				if err := wgName(a); err != nil {
					return nil, err
				}
				if err := wgKey(a, "public_key", a.PublicKey); err != nil {
					return nil, err
				}
				return c.WGRemovePeer(a.Iface, a.PublicKey), nil
			}},
	)
}

// WGRows reads `wg show all dump` into the rows of the two reads: a line of
// five fields is an interface, one of nine a peer of the interface it
// names. Keys the node keeps to itself, its private one and a preshared
// one, are in the dump and in no row. Names are the peers' by public key.
func WGRows(dump string, now int64, names map[string]string) (interfaces, peers Rows) {
	interfaces, peers = Rows{}, Rows{}
	count := map[string]int{}
	for _, line := range strings.Split(dump, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		switch len(f) {
		case 5:
			port := f[3]
			if port == "0" {
				port = ""
			}
			interfaces = append(interfaces, map[string]string{"interface": f[0], "public_key": f[2], "listen_port": port})
		case 9:
			count[f[0]]++
			endpoint, allowed, handshake, keepalive := f[3], strings.ReplaceAll(f[4], ",", ", "), "never", f[8]
			if endpoint == "(none)" {
				endpoint = ""
			}
			if allowed == "(none)" {
				allowed = ""
			}
			if at, err := strconv.ParseInt(f[5], 10, 64); err == nil && at > 0 {
				handshake = strconv.FormatInt(max(now-at, 0), 10)
			}
			if keepalive == "off" {
				keepalive = ""
			}
			peers = append(peers, map[string]string{"interface": f[0], "name": names[f[1]], "public_key": f[1], "endpoint": endpoint, "allowed_ips": allowed,
				"handshake": handshake, "received": f[6], "sent": f[7], "keepalive": keepalive})
		}
	}
	for _, row := range interfaces {
		row["peers"] = strconv.Itoa(count[row["interface"]])
	}
	sort.SliceStable(interfaces, func(i, j int) bool { return interfaces[i]["interface"] < interfaces[j]["interface"] })
	sort.SliceStable(peers, func(i, j int) bool {
		if peers[i]["interface"] != peers[j]["interface"] {
			return peers[i]["interface"] < peers[j]["interface"]
		}
		return peers[i]["name"]+" "+peers[i]["public_key"] < peers[j]["name"]+" "+peers[j]["public_key"]
	})
	return interfaces, peers
}
