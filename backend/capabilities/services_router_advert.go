package capabilities

import (
	"fmt"
	"net"
	"slices"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// RouterAdvertCapable makes a router say so on a LAN with IPv6 router
// advertisements: the hosts take it as their gateway and make an address of
// their own in each prefix it advertises. An interface's advertisement is
// written whole, so what a second call leaves out is gone.
type RouterAdvertCapable interface {
	RAAddInterface(ra RouterAdvert) [][]string
	RARemoveInterface(iface string) [][]string
}

// RouterAdvert is what ra_add_interface describes, times in seconds and 0
// for the router's own. A host keeps the router for three intervals after
// its last advertisement, and an address for the lifetime.
type RouterAdvert struct {
	Iface    string
	Prefixes []string
	Interval int
	Lifetime int
}

// What FRR and VyOS do when nothing is said, and the values both take.
const (
	raDefaultInterval            = 600
	raDefaultLifetime            = 2592000
	minRAInterval, maxRAInterval = 4, 1800
	maxRALifetime                = 4294967295
)

func routerAdvert(a types.ActionEntry) (RouterAdvert, error) {
	// NAT64's field, one letter away: taken in silence it would advertise none.
	if a.Prefix != "" {
		return RouterAdvert{}, fmt.Errorf("%s: the prefixes go in prefixes, a list, and not in prefix", a.Type)
	}
	seen := map[string]bool{}
	for _, p := range a.Prefixes {
		// A host makes an address from a /64 and from no other length.
		_, n, err := net.ParseCIDR(p)
		if err != nil || n.IP.To4() != nil || !slices.Equal(n.Mask, net.CIDRMask(64, 128)) {
			return RouterAdvert{}, fmt.Errorf("%s: prefixes are IPv6 networks of 64 bits, the length a host makes an address from, got %q", a.Type, p)
		}
		if seen[p] {
			return RouterAdvert{}, fmt.Errorf("%s: prefix %s is there twice", a.Type, p)
		}
		seen[p] = true
	}
	if a.Interval != 0 && (a.Interval < minRAInterval || a.Interval > maxRAInterval) {
		return RouterAdvert{}, fmt.Errorf("%s: interval must be between %d and %d seconds, got %d", a.Type, minRAInterval, maxRAInterval, a.Interval)
	}
	if a.Lifetime != 0 {
		if len(a.Prefixes) == 0 {
			return RouterAdvert{}, fmt.Errorf("%s: lifetime is that of the addresses made from prefixes, and there are none", a.Type)
		}
		interval := a.Interval
		if interval == 0 {
			interval = raDefaultInterval
		}
		// Shorter than that and the addresses go between two advertisements.
		if a.Lifetime < interval || a.Lifetime > maxRALifetime {
			return RouterAdvert{}, fmt.Errorf("%s: lifetime must be between the interval (%d seconds) and %d, got %d", a.Type, interval, maxRALifetime, a.Lifetime)
		}
	}
	return RouterAdvert{Iface: a.Iface, Prefixes: a.Prefixes, Interval: a.Interval, Lifetime: a.Lifetime}, nil
}

func keyRAInterface(a types.ActionEntry) string { return a.Iface }

func init() {
	actions.Register[RouterAdvertCapable](
		actions.Capability{ID: "RouterAdvertCapable", Family: actions.FamilyServices, Label: "IPv6 router advertisements", Description: "A router that says so on a LAN: its hosts take it as their IPv6 gateway and make an address in each prefix it advertises, with nothing set on them."},
		actions.Action[RouterAdvertCapable]{Type: "ra_add_interface", Label: "Advertise on an interface", Params: actions.P(actions.Iface, actions.Prefixes, actions.Interval, actions.Lifetime), State: "ra_interface", Key: keyRAInterface,
			Run: func(c RouterAdvertCapable, a types.ActionEntry) ([][]string, error) {
				ra, err := routerAdvert(a)
				if err != nil {
					return nil, err
				}
				return c.RAAddInterface(ra), nil
			}},
		actions.Action[RouterAdvertCapable]{Type: "ra_remove_interface", Label: "Stop advertising on an interface", Params: actions.P(actions.Iface), State: "ra_interface", Key: keyRAInterface, Clears: true,
			Run: func(c RouterAdvertCapable, a types.ActionEntry) ([][]string, error) {
				return c.RARemoveInterface(a.Iface), nil
			}},
	)
}

// RouterAdvertRow is a row of the router_adverts read: an interface with its
// prefixes and the lifetime of each, the router's own values where its
// configuration gives none.
func RouterAdvertRow(iface string, prefixes, lifetimes []string, interval string) map[string]string {
	if interval == "" {
		interval = fmt.Sprint(raDefaultInterval)
	}
	shown := make([]string, 0, len(lifetimes))
	for _, l := range lifetimes {
		if l == "" {
			l = fmt.Sprint(raDefaultLifetime)
		}
		shown = append(shown, l)
	}
	return map[string]string{"interface": iface, "prefixes": strings.Join(prefixes, ", "), "interval": interval, "lifetime": strings.Join(slices.Compact(shown), ", ")}
}
