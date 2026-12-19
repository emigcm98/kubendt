package capabilities

import (
	"fmt"
	"regexp"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// BFDCapable is the BFD of a router: sessions with its neighbours that
// notice in a second one that stopped answering, where a protocol's own
// timers take tens. A session is asked for where it is used, on an OSPF,
// OSPFv3 or IS-IS interface, a BGP neighbour or a static route, and both
// ends have to ask. A protocol's session runs on its interface's timers,
// the router's own (300 ms, three lost) until bfd_set_interface gives it
// others. A neighbour's or a route's has no interface to take them from and
// names a profile, on the routers that have profiles.
type BFDCapable interface {
	BFDSetInterface(iface string, t BFDTimers) [][]string
	BFDRemoveInterface(iface string) [][]string
	BFDSetProfile(p BFDProfile) [][]string
	BFDRemoveProfile(name string) [][]string
}

// BFDTimers is the intervals in milliseconds and the packets lost in a row
// that make a peer down. A driver renders them whole, so a value left out
// of a second call goes back to the router's own.
type BFDTimers struct {
	Transmit   int
	Receive    int
	Multiplier int
}

// BFDProfile is a profile as bfd_set_profile describes it, with the same
// rule for a value left out.
type BFDProfile struct {
	Name       string
	Transmit   int
	Receive    int
	Multiplier int
}

// bfdInterfacePrefix starts the names under which a driver keeps an
// interface's timers where its router holds timers in profiles. No action
// makes a profile of that name.
const bfdInterfacePrefix = "kubendt-if-"

// BFDInterfaceProfile is the profile of an interface's timers on such a
// router. VyOS takes no dot in a profile's name.
func BFDInterfaceProfile(iface string) string {
	return bfdInterfacePrefix + strings.ReplaceAll(iface, ".", "_")
}

// StaticRouteMonitor is the BFD side of add_static_route: a route that stays
// in the table while a session with its gateway is up. The gateway needs a
// session towards this router too, a route back with bfd or a protocol's.
type StaticRouteMonitor interface {
	AddMonitoredStaticRoute(dstCIDR, via, dev string, distance int, profile string) [][]string
}

// DefaultRouteMonitor is the BFD side of set_default_route, the same for the
// default route: it is in the table while a session with its gateway is up,
// so a backup behind it takes over in a second when the gateway stops
// answering.
type DefaultRouteMonitor interface {
	SetMonitoredDefaultRoute(gateway, profile string) [][]string
}

// A profile's name ends up in a line of the router's CLI; VyOS takes
// letters, digits, hyphens and underscores.
var bfdProfileRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// The values FRR and VyOS both take.
const (
	minBFDInterval, maxBFDInterval     = 10, 60000
	minBFDMultiplier, maxBFDMultiplier = 2, 255
)

// bfdProfileName checks the profile an action names, "" for none.
func bfdProfileName(a types.ActionEntry) (string, error) {
	if a.BFDProfile != "" && !bfdProfileRe.MatchString(a.BFDProfile) {
		return "", fmt.Errorf("%s: bfd_profile takes up to 32 letters, digits, - and _, got %q", a.Type, a.BFDProfile)
	}
	if strings.HasPrefix(a.BFDProfile, bfdInterfacePrefix) {
		return "", fmt.Errorf("%s: a bfd_profile starting with %s holds an interface's timers, set with bfd_set_interface", a.Type, bfdInterfacePrefix)
	}
	return a.BFDProfile, nil
}

// bfdOnInterface checks the ask of a protocol: its session takes its timers
// from the interface, and a profile named there would be ignored in silence.
func bfdOnInterface(a types.ActionEntry) error {
	if a.BFDProfile != "" {
		return fmt.Errorf("%s: the session runs on its interface's timers, set with bfd_set_interface, and takes no bfd_profile", a.Type)
	}
	return nil
}

// bfdOption checks the bfd option of a neighbour or a route: a profile says
// nothing without it.
func bfdOption(a types.ActionEntry) (string, error) {
	if a.BFDProfile != "" && !a.BFD {
		return "", fmt.Errorf("%s: bfd_profile needs bfd", a.Type)
	}
	return bfdProfileName(a)
}

func bfdTimers(a types.ActionEntry) (BFDTimers, error) {
	if a.TransmitInterval == 0 && a.ReceiveInterval == 0 && a.DetectMultiplier == 0 {
		return BFDTimers{}, fmt.Errorf("%s: needs one of transmit_interval, receive_interval, detect_multiplier", a.Type)
	}
	for field, v := range map[string]int{"transmit_interval": a.TransmitInterval, "receive_interval": a.ReceiveInterval} {
		if v != 0 && (v < minBFDInterval || v > maxBFDInterval) {
			return BFDTimers{}, fmt.Errorf("%s: %s must be between %d and %d milliseconds, got %d", a.Type, field, minBFDInterval, maxBFDInterval, v)
		}
	}
	if m := a.DetectMultiplier; m != 0 && (m < minBFDMultiplier || m > maxBFDMultiplier) {
		return BFDTimers{}, fmt.Errorf("%s: detect_multiplier must be between %d and %d, got %d", a.Type, minBFDMultiplier, maxBFDMultiplier, m)
	}
	return BFDTimers{Transmit: a.TransmitInterval, Receive: a.ReceiveInterval, Multiplier: a.DetectMultiplier}, nil
}

func bfdProfile(a types.ActionEntry) (BFDProfile, error) {
	if _, err := bfdProfileName(a); err != nil {
		return BFDProfile{}, err
	}
	t, err := bfdTimers(a)
	if err != nil {
		return BFDProfile{}, err
	}
	return BFDProfile{Name: a.BFDProfile, Transmit: t.Transmit, Receive: t.Receive, Multiplier: t.Multiplier}, nil
}

func keyBFDProfile(a types.ActionEntry) string { return a.BFDProfile }

func init() {
	actions.Register[BFDCapable](
		actions.Capability{ID: "BFDCapable", Family: actions.FamilyRouting, Label: "BFD", Description: "Sessions that notice in a second a neighbour that stopped answering: asked for on an OSPF, OSPFv3 or IS-IS interface, a BGP neighbour or a static route. A protocol's session runs on its interface's timers, a neighbour's or a route's on a profile."},
		actions.Action[BFDCapable]{Type: "bfd_set_interface", Label: "Set interface timers", Params: actions.P(actions.Iface, actions.TransmitIval, actions.ReceiveIval, actions.DetectMult), State: "bfd_interface", Key: keyIface,
			Run: func(c BFDCapable, a types.ActionEntry) ([][]string, error) {
				t, err := bfdTimers(a)
				if err != nil {
					return nil, err
				}
				return c.BFDSetInterface(a.Iface, t), nil
			}},
		actions.Action[BFDCapable]{Type: "bfd_remove_interface", Label: "Remove interface timers", Params: actions.P(actions.Iface), State: "bfd_interface", Key: keyIface, Clears: true,
			Run: func(c BFDCapable, a types.ActionEntry) ([][]string, error) { return c.BFDRemoveInterface(a.Iface), nil }},
		actions.Action[BFDCapable]{Type: "bfd_set_profile", Label: "Set profile", Params: actions.P(actions.BFDProfile, actions.TransmitIval, actions.ReceiveIval, actions.DetectMult), State: "bfd_profile", Key: keyBFDProfile,
			Run: func(c BFDCapable, a types.ActionEntry) ([][]string, error) {
				p, err := bfdProfile(a)
				if err != nil {
					return nil, err
				}
				return c.BFDSetProfile(p), nil
			}},
		actions.Action[BFDCapable]{Type: "bfd_remove_profile", Label: "Remove profile", Params: actions.P(actions.BFDProfile), State: "bfd_profile", Key: keyBFDProfile, Clears: true,
			Run: func(c BFDCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := bfdProfileName(a); err != nil {
					return nil, err
				}
				return c.BFDRemoveProfile(a.BFDProfile), nil
			}},
	)
}
