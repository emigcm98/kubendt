package capabilities

import (
	"fmt"
	"strconv"

	"kubendt/actions"
	"kubendt/types"
)

// SRPolicyCapable is an edge that asks a PCE for its paths. A policy is a
// colour and the edge the path ends at: the PCE answers with the labels to
// put on what goes into it, keeping least what the policy says.
type SRPolicyCapable interface {
	SRTESetPCE(pce, local string) [][]string
	SRTERemovePCE() [][]string
	SRTEAddPolicy(p SRPolicy) [][]string
	SRTERemovePolicy(color int, endpoint string) [][]string
}

// SRPolicyInspector reads the edge's session with its PCE and its policies,
// each with the labels of the path it was given.
type SRPolicyInspector interface {
	SRTEPCE(namespace, pod string) (Rows, error)
	SRTEPolicies(namespace, pod string) (Rows, error)
}

// SRPolicy is what srte_add_policy describes. Minimize is "igp", the metric
// IS-IS routes by, or "te", the links' second one.
type SRPolicy struct {
	Color    int
	Endpoint string
	Minimize string
}

// Name is what a policy is called on the node.
func (p SRPolicy) Name() string { return SRPolicyName(p.Color, p.Endpoint) }

func SRPolicyName(color int, endpoint string) string {
	return "kubendt-" + strconv.Itoa(color) + "-" + endpoint
}

const (
	MinimizeIGP = "igp"
	MinimizeTE  = "te"
	// A colour is a number of 32 bits, 0 left out.
	MaxColor = 4294967295
)

var srColor = actions.Color.Between(1, MaxColor)

func srPolicy(a types.ActionEntry) (SRPolicy, error) {
	if a.Color < 1 || a.Color > MaxColor {
		return SRPolicy{}, fmt.Errorf("%s: color is between 1 and %d, got %d", a.Type, MaxColor, a.Color)
	}
	endpoint, err := ownIPv4(a, "endpoint", a.Endpoint)
	if err != nil {
		return SRPolicy{}, fmt.Errorf("%s: endpoint is the IPv4 address of the far edge's loopback, got %q", a.Type, a.Endpoint)
	}
	minimize := a.Minimize
	if minimize == "" {
		minimize = MinimizeIGP
	}
	if minimize != MinimizeIGP && minimize != MinimizeTE {
		return SRPolicy{}, fmt.Errorf("%s: minimize is igp, the metric IS-IS routes by, or te, the links' second one, got %q", a.Type, a.Minimize)
	}
	return SRPolicy{Color: a.Color, Endpoint: endpoint, Minimize: minimize}, nil
}

func keySRPolicy(a types.ActionEntry) string {
	endpoint, err := ownIPv4(a, "endpoint", a.Endpoint)
	if err != nil {
		endpoint = a.Endpoint
	}
	return strconv.Itoa(a.Color) + "/" + endpoint
}

func init() {
	actions.Register[SRPolicyCapable](
		actions.Capability{ID: "SRPolicyCapable", Family: actions.FamilyMPLS, Label: "Paths from a PCE", Description: "An edge that asks a router that computes paths, its PCE, for the way to another edge. A policy is a colour and the address of the far edge's loopback: the PCE answers with the labels to put on what goes into the policy, the path that keeps least the metric IS-IS routes by or the links' second one. The routers in between need nothing but segment routing."},
		actions.Action[SRPolicyCapable]{Type: "srte_set_pce", Label: "Set the PCE", Params: actions.P(actions.PCE, actions.Local), State: "srte_pce", KeepsPlace: true,
			Run: func(c SRPolicyCapable, a types.ActionEntry) ([][]string, error) {
				pce, err := ownIPv4(a, "pce", a.PCE)
				if err != nil {
					return nil, fmt.Errorf("%s: pce is the IPv4 address of the PCE's loopback, got %q", a.Type, a.PCE)
				}
				local, err := ownIPv4(a, "local", a.Local)
				if err != nil {
					return nil, err
				}
				return c.SRTESetPCE(pce, local), nil
			}},
		actions.Action[SRPolicyCapable]{Type: "srte_remove_pce", Label: "Remove the PCE", State: "srte_pce", Clears: true,
			Run: func(c SRPolicyCapable, a types.ActionEntry) ([][]string, error) { return c.SRTERemovePCE(), nil }},
		actions.Action[SRPolicyCapable]{Type: "srte_add_policy", Label: "Add policy", Params: actions.P(srColor, actions.FarEdge, actions.Minimize.OneOf(MinimizeIGP, MinimizeTE).Hinted("igp is the metric IS-IS routes by, te the links' second one")), State: "srte_policy", Key: keySRPolicy,
			Run: func(c SRPolicyCapable, a types.ActionEntry) ([][]string, error) {
				p, err := srPolicy(a)
				if err != nil {
					return nil, err
				}
				return c.SRTEAddPolicy(p), nil
			}},
		actions.Action[SRPolicyCapable]{Type: "srte_remove_policy", Label: "Remove policy", Params: actions.P(srColor, actions.FarEdge), State: "srte_policy", Key: keySRPolicy, Clears: true,
			Run: func(c SRPolicyCapable, a types.ActionEntry) ([][]string, error) {
				p, err := srPolicy(types.ActionEntry{Type: a.Type, Color: a.Color, Endpoint: a.Endpoint})
				if err != nil {
					return nil, err
				}
				return c.SRTERemovePolicy(p.Color, p.Endpoint), nil
			}},
	)
}
