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

// VXLANCapable is a node that ends VXLAN tunnels: an interface that carries
// whole Ethernet frames inside UDP packets to one other router. In a bridge
// with a LAN port at each end, the two LANs are one.
type VXLANCapable interface {
	VXLANAddTunnel(t VXLANTunnel) [][]string
	VXLANRemoveTunnel(iface string) [][]string
}

// VXLANTunnel is what vxlan_add_tunnel describes. The MTU is always set, to
// the links' own unless one is given: lower than its bridge's other ports,
// the bridge drops what does not fit without telling the sender, where the
// tunnel itself tells it or sends the frame in two pieces.
type VXLANTunnel struct {
	Iface  string
	VNI    int
	Local  string
	Remote string
	MTU    int
}

// VXLANPort is the UDP port every tunnel uses, the standard one. Linux's own
// default is an older one.
const VXLANPort = 4789

// vxlan<N> is the name VyOS takes for one, and a name no link end may carry.
var vxlanNameRe = regexp.MustCompile(`^vxlan\d{1,4}$`)

// IsVXLANName says whether name is one a VXLAN tunnel carries.
func IsVXLANName(name string) bool { return vxlanNameRe.MatchString(name) }

func vxlanName(a types.ActionEntry) error {
	if !IsVXLANName(a.Iface) {
		return fmt.Errorf("%s: a VXLAN tunnel is named vxlan<N> (vxlan0, vxlan10), got %q", a.Type, a.Iface)
	}
	return nil
}

func vxlanTunnel(a types.ActionEntry) (VXLANTunnel, error) {
	fail := func(format string, args ...any) (VXLANTunnel, error) {
		return VXLANTunnel{}, fmt.Errorf(a.Type+": "+format, args...)
	}
	if err := vxlanName(a); err != nil {
		return VXLANTunnel{}, err
	}
	if a.VNI < 1 || a.VNI > 16777214 {
		return fail("vni is the tunnel's network number, the same at both ends, between 1 and 16777214, got %d", a.VNI)
	}
	for field, value := range map[string]string{"local": a.Local, "remote": a.Remote} {
		if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
			return fail("%s is an IPv4 address, this router's for local and the other end's for remote, got %q", field, value)
		}
	}
	if a.Local == a.Remote {
		return fail("local and remote are the two ends, got %s for both", a.Local)
	}
	mtu := a.MTU
	if mtu == 0 {
		mtu = UnderlayMTU()
	}
	if mtu < 68 || mtu > 65535 {
		return fail("mtu must be between 68 and 65535, got %d", mtu)
	}
	return VXLANTunnel{Iface: a.Iface, VNI: a.VNI, Local: a.Local, Remote: a.Remote, MTU: mtu}, nil
}

func init() {
	actions.Register[VXLANCapable](
		actions.Capability{ID: "VXLANCapable", Family: actions.FamilyTunnels, Label: "VXLAN tunnels", Description: "A node that ends VXLAN tunnels over IPv4: an interface that carries Ethernet frames to one other router across the networks between them, a port for a bridge that makes one LAN of two. Both ends take the same number (VNI) and the links' MTU unless one is given."},
		actions.Action[VXLANCapable]{Type: "vxlan_add_tunnel", Label: "Add tunnel", Params: actions.P(actions.Iface, actions.VNI.Between(1, 16777214).Hinted("the tunnel's network number, the same at both ends"), actions.Local, actions.Remote, tunnelMTU), State: "vxlan_tunnel", Key: keyIface, KeepsPlace: true,
			Run: func(c VXLANCapable, a types.ActionEntry) ([][]string, error) {
				t, err := vxlanTunnel(a)
				if err != nil {
					return nil, err
				}
				return c.VXLANAddTunnel(t), nil
			}},
		actions.Action[VXLANCapable]{Type: "vxlan_remove_tunnel", Label: "Remove tunnel", Params: actions.P(actions.Iface), State: "vxlan_tunnel", Key: keyIface, Clears: true, RemovesIface: true,
			Run: func(c VXLANCapable, a types.ActionEntry) ([][]string, error) {
				if err := vxlanName(a); err != nil {
					return nil, err
				}
				return c.VXLANRemoveTunnel(a.Iface), nil
			}},
	)
}

// VXLANBase is the Linux implementation. Sent again it changes the tunnel's
// ends where it stands, in its bridge. The kernel does not change a VNI, and
// takes no port at all on a change, the same one included.
type VXLANBase struct{}

func (VXLANBase) VXLANAddTunnel(t VXLANTunnel) [][]string {
	spec := t.Iface + " type vxlan id " + strconv.Itoa(t.VNI) + " local " + t.Local + " remote " + t.Remote
	return [][]string{
		{"sh", "-c", "if ip link show " + t.Iface + " >/dev/null 2>&1; then ip link set " + spec + "; else ip link add " + spec + " dstport " + strconv.Itoa(VXLANPort) + "; fi"},
		{"ip", "link", "set", t.Iface, "mtu", strconv.Itoa(t.MTU), "up"},
	}
}

func (VXLANBase) VXLANRemoveTunnel(iface string) [][]string {
	return [][]string{{"ip", "link", "del", iface}}
}

func (VXLANBase) VXLANTunnels(namespace, pod string) (Rows, error) {
	return linuxVXLANTunnels(netnsReader(namespace, pod))
}

// LinuxVXLANTunnelsThrough reads the tunnels with the same command run some
// other way, in a VM guest.
func LinuxVXLANTunnelsThrough(read func(argv []string) ([]byte, error)) (Rows, error) {
	return linuxVXLANTunnels(read)
}

func linuxVXLANTunnels(read linuxReader) (Rows, error) {
	out, err := read([]string{"ip", "-d", "link", "show", "type", "vxlan"})
	if err != nil {
		return nil, err
	}
	return vxlanRows(string(out)), nil
}

// vxlanRows reads `ip -d link show type vxlan`: a header per interface, as
// `ip addr show` gives it, and under it a line "vxlan id 10 remote R local L
// ... dstport 4789".
func vxlanRows(text string) Rows {
	details := map[string]map[string]string{}
	name := ""
	for _, line := range strings.Split(text, "\n") {
		tokens := strings.Fields(line)
		if len(tokens) == 0 {
			continue
		}
		if !strings.HasPrefix(line, " ") && len(tokens) >= 2 && strings.HasSuffix(tokens[1], ":") {
			name, _, _ = strings.Cut(strings.TrimSuffix(tokens[1], ":"), "@")
			continue
		}
		if tokens[0] == "vxlan" && name != "" {
			details[name] = keyed(tokens[1:], "id", "remote", "local", "dstport", "ttl", "ageing", "dev", "group")
		}
	}
	rows := Rows{}
	for _, iface := range parseIPAddr(text) {
		kv, ok := details[iface["interface"]]
		if !ok {
			continue
		}
		rows = append(rows, map[string]string{"interface": iface["interface"], "vni": kv["id"], "local": kv["local"], "remote": kv["remote"], "bridge": iface["master"], "mtu": iface["mtu"], "state": iface["state"]})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["interface"] < rows[j]["interface"] })
	return rows
}
