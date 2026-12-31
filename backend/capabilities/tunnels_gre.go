package capabilities

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// GRECapable is a node that ends GRE tunnels: an interface that carries its
// packets inside IPv4 ones to one other router, across whatever lies
// between. Once it is there the interface is one like any other, so its
// routes and what a protocol runs on it go through the actions of those.
type GRECapable interface {
	GREAddTunnel(t GRETunnel) [][]string
	GRERemoveTunnel(iface string) [][]string
}

// GRETunnel is what gre_add_tunnel describes. The MTU is always set: the two
// ends have to agree on it and a router does not always work it out.
type GRETunnel struct {
	Iface  string
	Local  string
	Remote string
	CIDR   string
	MTU    int
}

// greOverhead is what GRE over IPv4 adds to a packet, an IP header and its own.
const greOverhead = 24

// UnderlayMTU is the MTU of the links a tunnel's packets travel on, the
// platform's own, which the helpers put here.
var UnderlayMTU = func() int { return 1450 }

// tun<N> is the name VyOS takes for one, and a name no link end may carry.
var greNameRe = regexp.MustCompile(`^tun\d{1,4}$`)

// IsGREName says whether name is one a GRE tunnel carries.
func IsGREName(name string) bool { return greNameRe.MatchString(name) }

func greName(a types.ActionEntry) error {
	if !IsGREName(a.Iface) {
		return fmt.Errorf("%s: a GRE tunnel is named tun<N> (tun0, tun1), got %q", a.Type, a.Iface)
	}
	return nil
}

func greTunnel(a types.ActionEntry) (GRETunnel, error) {
	fail := func(format string, args ...any) (GRETunnel, error) {
		return GRETunnel{}, fmt.Errorf(a.Type+": "+format, args...)
	}
	if err := greName(a); err != nil {
		return GRETunnel{}, err
	}
	for field, value := range map[string]string{"local": a.Local, "remote": a.Remote} {
		if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
			return fail("%s is an IPv4 address, this router's for local and the other end's for remote, got %q", field, value)
		}
	}
	if a.Local == a.Remote {
		return fail("local and remote are the two ends, got %s for both", a.Local)
	}
	if a.CIDR != "" {
		if _, _, err := net.ParseCIDR(a.CIDR); err != nil {
			return fail("cidr is the interface's address with its prefix length, like 10.255.0.1/30, got %q", a.CIDR)
		}
	}
	mtu := a.MTU
	if mtu == 0 {
		mtu = UnderlayMTU() - greOverhead
	}
	if mtu < 68 || mtu > 65535 {
		return fail("mtu must be between 68 and 65535, got %d", mtu)
	}
	return GRETunnel{Iface: a.Iface, Local: a.Local, Remote: a.Remote, CIDR: a.CIDR, MTU: mtu}, nil
}

// tunnelMTU is a tunnel's MTU, what the underlay leaves when left out.
var tunnelMTU = actions.MTU.Between(68, 65535)

func init() {
	actions.Register[GRECapable](
		actions.Capability{ID: "GRECapable", Family: actions.FamilyTunnels, Label: "GRE tunnels", Description: "A node that ends GRE tunnels over IPv4: an interface to one other router across the networks between them, which routes and routing protocols use like any other. Both ends take the same MTU, the links' less 24 unless one is given."},
		actions.Action[GRECapable]{Type: "gre_add_tunnel", Label: "Add tunnel", Params: actions.P(actions.Iface, actions.Local, actions.Remote, actions.CIDR.Optional(), tunnelMTU), State: "gre_tunnel", Key: keyIface, KeepsPlace: true,
			Run: func(c GRECapable, a types.ActionEntry) ([][]string, error) {
				t, err := greTunnel(a)
				if err != nil {
					return nil, err
				}
				return c.GREAddTunnel(t), nil
			}},
		actions.Action[GRECapable]{Type: "gre_remove_tunnel", Label: "Remove tunnel", Params: actions.P(actions.Iface), State: "gre_tunnel", Key: keyIface, Clears: true, RemovesIface: true,
			Run: func(c GRECapable, a types.ActionEntry) ([][]string, error) {
				if err := greName(a); err != nil {
					return nil, err
				}
				return c.GRERemoveTunnel(a.Iface), nil
			}},
	)
}

// GREBase is the Linux implementation, over netlink with iproute2's ip:
// `ip tunnel` works through the kernel's own gre0, which a pod has only by
// the accident of a module loaded on its worker, and BusyBox's ip makes a
// tunnel with no ends. Sent again it changes the tunnel where it stands,
// which keeps its addresses and what runs on it.
type GREBase struct{}

func (GREBase) GREAddTunnel(t GRETunnel) [][]string {
	spec := t.Iface + " type gre local " + t.Local + " remote " + t.Remote + " ttl 64"
	cmds := [][]string{
		{"sh", "-c", "if ip link show " + t.Iface + " >/dev/null 2>&1; then ip link set " + spec + "; else ip link add " + spec + "; fi"},
		{"ip", "link", "set", t.Iface, "mtu", strconv.Itoa(t.MTU), "up"},
	}
	if t.CIDR != "" {
		cmds = append(cmds, []string{"ip", "addr", "replace", t.CIDR, "dev", t.Iface})
	}
	return cmds
}

func (GREBase) GRERemoveTunnel(iface string) [][]string {
	return [][]string{{"ip", "link", "del", iface}}
}

func (GREBase) GRETunnels(namespace, pod string) (Rows, error) {
	return linuxGRETunnels(netnsReader(namespace, pod))
}

// LinuxGRETunnelsThrough reads the tunnels with the same commands run some
// other way, in a VM guest.
func LinuxGRETunnelsThrough(read func(argv []string) ([]byte, error)) (Rows, error) {
	return linuxGRETunnels(read)
}

func linuxGRETunnels(read linuxReader) (Rows, error) {
	links, err := read([]string{"ip", "-d", "link", "show", "type", "gre"})
	if err != nil {
		return nil, err
	}
	addrs, err := read([]string{"ip", "addr", "show"})
	if err != nil {
		return nil, err
	}
	return greRows(string(links), parseIPAddr(string(addrs))), nil
}

// greRows reads `ip -d link show type gre`: a header per tunnel and under it
// a line "gre remote R local L ttl 64". The kernel's own gre0 is of the kind
// and is left out. State, MTU and addresses come from the interfaces
// already read.
func greRows(links string, interfaces Rows) Rows {
	known := map[string]map[string]string{}
	for _, row := range interfaces {
		known[row["interface"]] = row
	}
	rows := Rows{}
	name := ""
	for _, line := range strings.Split(links, "\n") {
		tokens := strings.Fields(line)
		if len(tokens) == 0 {
			continue
		}
		if !strings.HasPrefix(line, " ") && len(tokens) >= 2 && strings.HasSuffix(tokens[1], ":") {
			name, _, _ = strings.Cut(strings.TrimSuffix(tokens[1], ":"), "@")
			continue
		}
		if tokens[0] != "gre" || name == "" || types.IsPseudoInterface(name) {
			continue
		}
		kv := keyed(tokens[1:], "remote", "local", "ttl", "dev", "key", "ikey", "okey", "tos")
		iface := known[name]
		rows = append(rows, map[string]string{"interface": name, "local": kv["local"], "remote": kv["remote"], "addresses": iface["addresses"], "mtu": iface["mtu"], "state": iface["state"]})
		name = ""
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["interface"] < rows[j]["interface"] })
	return rows
}
