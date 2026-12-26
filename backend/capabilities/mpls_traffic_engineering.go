package capabilities

import (
	"fmt"
	"net"

	"kubendt/actions"
	"kubendt/types"
)

// TrafficEngineeringCapable is a router that tells the others, in IS-IS,
// what its links are like, which is what a router that computes paths reads:
// one that says nothing is in its map with no link. A link may carry a
// second metric beside the one IS-IS routes by, for a path to keep least.
type TrafficEngineeringCapable interface {
	ISISSetTrafficEngineering(routerID string) [][]string
	ISISRemoveTrafficEngineering() [][]string
	TESetLinkMetric(iface string, metric int) [][]string
	TERemoveLinkMetric(iface string) [][]string
}

// MaxTEMetric is the largest second metric a link carries, 24 bits.
const MaxTEMetric = 16777215

// ownIPv4 checks an address of the node's own that an action names.
func ownIPv4(a types.ActionEntry, field, value string) (string, error) {
	ip := net.ParseIP(value)
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("%s: %s is the IPv4 address of a loopback, got %q", a.Type, field, value)
	}
	return ip.To4().String(), nil
}

func init() {
	actions.Register[TrafficEngineeringCapable](
		actions.Capability{ID: "TrafficEngineeringCapable", Family: actions.FamilyMPLS, Label: "Traffic engineering", Description: "A router that tells the others, in IS-IS, what its links are like. A router that computes paths draws its map from that, so every router of a core that has one tells it, under the address of its loopback. A link may carry a second metric, beside the one IS-IS routes by, which a path can be asked to keep least: a link made expensive in it is avoided by those paths and by nothing else."},
		actions.Action[TrafficEngineeringCapable]{Type: "isis_set_traffic_engineering", Label: "Tell the links in IS-IS", Params: actions.P(actions.RouterID), State: "isis_traffic_engineering", KeepsPlace: true,
			Run: func(c TrafficEngineeringCapable, a types.ActionEntry) ([][]string, error) {
				id, err := ownIPv4(a, "router_id", a.RouterID)
				if err != nil {
					return nil, err
				}
				return c.ISISSetTrafficEngineering(id), nil
			}},
		actions.Action[TrafficEngineeringCapable]{Type: "isis_remove_traffic_engineering", Label: "Stop telling the links", State: "isis_traffic_engineering", Clears: true, ClearsAlso: []string{"te_link_metric"},
			Run: func(c TrafficEngineeringCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveTrafficEngineering(), nil
			}},
		actions.Action[TrafficEngineeringCapable]{Type: "te_set_link_metric", Label: "Set a link's second metric", Params: actions.P(actions.Iface, actions.Cost), State: "te_link_metric", Key: keyIface,
			Run: func(c TrafficEngineeringCapable, a types.ActionEntry) ([][]string, error) {
				if a.Cost < 1 || a.Cost > MaxTEMetric {
					return nil, fmt.Errorf("%s: cost is between 1 and %d, got %d", a.Type, MaxTEMetric, a.Cost)
				}
				return c.TESetLinkMetric(a.Iface, a.Cost), nil
			}},
		actions.Action[TrafficEngineeringCapable]{Type: "te_remove_link_metric", Label: "Remove a link's second metric", Params: actions.P(actions.Iface), State: "te_link_metric", Key: keyIface, Clears: true,
			Run: func(c TrafficEngineeringCapable, a types.ActionEntry) ([][]string, error) {
				return c.TERemoveLinkMetric(a.Iface), nil
			}},
	)
}
