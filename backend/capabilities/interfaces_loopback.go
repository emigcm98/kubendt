package capabilities

import (
	"fmt"
	"regexp"

	"kubendt/actions"
	"kubendt/types"
)

// LoopbackCapable gives a router loopbacks besides lo: interfaces no cable
// hangs from, for a network or an address that must outlive any link. They
// are dummy interfaces named dum<N>, the only name VyOS takes for one and a
// name no link end may carry, so the action never lands on a cable.
type LoopbackCapable interface {
	AddLoopback(iface, cidr string) [][]string
	RemoveLoopback(iface string) [][]string
}

var loopbackNameRe = regexp.MustCompile(`^dum\d+$`)

// IsLoopbackName says whether name is one an added loopback carries.
func IsLoopbackName(name string) bool { return loopbackNameRe.MatchString(name) }

func checkLoopbackName(name string) error {
	if !IsLoopbackName(name) {
		return fmt.Errorf("a loopback is named dum<N> (dum0, dum1), got %q; lo takes addresses with set_ip", name)
	}
	return nil
}

func keyLoopback(a types.ActionEntry) string { return a.Iface }

func init() {
	actions.Register[LoopbackCapable](
		actions.Capability{ID: "LoopbackCapable", Family: actions.FamilyInterfaces, Label: "Loopbacks", Description: "Loopback interfaces besides lo, for networks and addresses that hang from no link."},
		actions.Action[LoopbackCapable]{Type: "add_loopback", Label: "Add loopback", Params: actions.P(actions.Iface, actions.CIDR.Optional()), State: "loopback", Key: keyLoopback, Accumulates: true,
			Run: func(c LoopbackCapable, a types.ActionEntry) ([][]string, error) {
				if err := checkLoopbackName(a.Iface); err != nil {
					return nil, err
				}
				return c.AddLoopback(a.Iface, a.CIDR), nil
			}},
		actions.Action[LoopbackCapable]{Type: "remove_loopback", Label: "Remove loopback", Params: actions.P(actions.Iface), State: "loopback", Key: keyLoopback, Clears: true, RemovesIface: true,
			Run: func(c LoopbackCapable, a types.ActionEntry) ([][]string, error) {
				if err := checkLoopbackName(a.Iface); err != nil {
					return nil, err
				}
				return c.RemoveLoopback(a.Iface), nil
			}},
	)
}

// LoopbackBase is the Linux implementation, a dummy link.
type LoopbackBase struct{}

func (LoopbackBase) AddLoopback(iface, cidr string) [][]string {
	cmds := [][]string{
		{"sh", "-c", "ip link show " + iface + " >/dev/null 2>&1 || ip link add " + iface + " type dummy"},
		{"ip", "link", "set", iface, "up"},
	}
	if cidr != "" {
		cmds = append(cmds, []string{"ip", "addr", "replace", cidr, "dev", iface})
	}
	return cmds
}

func (LoopbackBase) RemoveLoopback(iface string) [][]string {
	return [][]string{{"ip", "link", "del", iface}}
}
