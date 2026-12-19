package capabilities

import (
	"fmt"
	"regexp"

	"kubendt/actions"
	"kubendt/types"
)

// BFDCapable is the BFD of a router: sessions with its neighbours that
// notice in a second one that stopped answering, where a protocol's own
// timers take tens. A session is asked for where it is used, on an OSPF,
// OSPFv3 or IS-IS interface, a BGP neighbour or a static route, and both
// ends have to ask. What lives here is the profiles their timers come from;
// a session that names none, or one that is not there, runs on the router's
// own (300 ms, three lost).
type BFDCapable interface {
	BFDSetProfile(p BFDProfile) [][]string
	BFDRemoveProfile(name string) [][]string
}

// BFDProfile is a profile as bfd_set_profile describes it, intervals in
// milliseconds. A driver renders it whole, so a value left out of a second
// call goes back to the router's own.
type BFDProfile struct {
	Name       string
	Transmit   int
	Receive    int
	Multiplier int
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
	return a.BFDProfile, nil
}

// bfdOption checks the bfd option of a neighbour or a route: a profile says
// nothing without it.
func bfdOption(a types.ActionEntry) (string, error) {
	if a.BFDProfile != "" && !a.BFD {
		return "", fmt.Errorf("%s: bfd_profile needs bfd", a.Type)
	}
	return bfdProfileName(a)
}

func bfdProfile(a types.ActionEntry) (BFDProfile, error) {
	if _, err := bfdProfileName(a); err != nil {
		return BFDProfile{}, err
	}
	if a.TransmitInterval == 0 && a.ReceiveInterval == 0 && a.DetectMultiplier == 0 {
		return BFDProfile{}, fmt.Errorf("%s: needs one of transmit_interval, receive_interval, detect_multiplier", a.Type)
	}
	for field, v := range map[string]int{"transmit_interval": a.TransmitInterval, "receive_interval": a.ReceiveInterval} {
		if v != 0 && (v < minBFDInterval || v > maxBFDInterval) {
			return BFDProfile{}, fmt.Errorf("%s: %s must be between %d and %d milliseconds, got %d", a.Type, field, minBFDInterval, maxBFDInterval, v)
		}
	}
	if m := a.DetectMultiplier; m != 0 && (m < minBFDMultiplier || m > maxBFDMultiplier) {
		return BFDProfile{}, fmt.Errorf("%s: detect_multiplier must be between %d and %d, got %d", a.Type, minBFDMultiplier, maxBFDMultiplier, m)
	}
	return BFDProfile{Name: a.BFDProfile, Transmit: a.TransmitInterval, Receive: a.ReceiveInterval, Multiplier: a.DetectMultiplier}, nil
}

func keyBFDProfile(a types.ActionEntry) string { return a.BFDProfile }

func init() {
	actions.Register[BFDCapable](
		actions.Capability{ID: "BFDCapable", Family: actions.FamilyRouting, Label: "BFD", Description: "Sessions that notice in a second a neighbour that stopped answering: asked for on an OSPF, OSPFv3 or IS-IS interface, a BGP neighbour or a static route, with the profiles their timers come from."},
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
