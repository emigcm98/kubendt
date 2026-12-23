package capabilities

import (
	"fmt"
	"net"

	"kubendt/actions"
	"kubendt/types"
)

// SegmentRoutingCapable is a node that takes part in segment routing over
// MPLS, carried by IS-IS. Every router keeps the same block of labels and
// tells the others the number its own address has in it, so the label for
// a router is the same on the whole path and no protocol hands labels out.
type SegmentRoutingCapable interface {
	ISISSetSegmentRouting(first, last int) [][]string
	ISISRemoveSegmentRouting() [][]string
	ISISSetNodeIndex(prefix string, index int) [][]string
	ISISRemoveNodeIndex(prefix string) [][]string
}

// SegmentRoutingInspector reads the routers IS-IS knows that run segment
// routing, each with its block and the indexes it announced.
type SegmentRoutingInspector interface {
	SRNodes(namespace, pod string) (Rows, error)
}

// The block a router keeps when none is given, the one most routers ship
// with, so a core is alike without anyone naming it.
const (
	SRFirstLabel = 16000
	SRLastLabel  = 23999
	MaxSRIndex   = 65535
)

func srBlock(a types.ActionEntry) (first, last int, err error) {
	if a.FirstLabel == 0 && a.LastLabel == 0 {
		return SRFirstLabel, SRLastLabel, nil
	}
	if a.FirstLabel == 0 || a.LastLabel == 0 {
		return 0, 0, fmt.Errorf("%s: a block is first_label and last_label together, or neither for %d to %d", a.Type, SRFirstLabel, SRLastLabel)
	}
	if err := labelInRange(a.Type, "first_label", a.FirstLabel); err != nil {
		return 0, 0, err
	}
	if err := labelInRange(a.Type, "last_label", a.LastLabel); err != nil {
		return 0, 0, err
	}
	if a.FirstLabel >= a.LastLabel {
		return 0, 0, fmt.Errorf("%s: first_label must be under last_label, got %d and %d", a.Type, a.FirstLabel, a.LastLabel)
	}
	return a.FirstLabel, a.LastLabel, nil
}

// SRPrefix is the node's own address as the /32 the index goes on.
func SRPrefix(a types.ActionEntry) (string, error) {
	ip := net.ParseIP(a.CIDR)
	if ip == nil {
		if addr, n, err := net.ParseCIDR(a.CIDR); err == nil {
			if ones, _ := n.Mask.Size(); ones == 32 {
				ip = addr
			}
		}
	}
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("%s: cidr is the IPv4 address of one of the node's loopbacks, as 10.0.0.1/32, got %q", a.Type, a.CIDR)
	}
	return ip.To4().String() + "/32", nil
}

func keySRPrefix(a types.ActionEntry) string {
	if p, err := SRPrefix(a); err == nil {
		return p
	}
	return a.CIDR
}

func init() {
	actions.Register[SegmentRoutingCapable](
		actions.Capability{ID: "SegmentRoutingCapable", Family: actions.FamilyMPLS, Label: "Segment routing", Description: "A node that takes part in segment routing over MPLS, carried by IS-IS. Every router keeps the same block of labels and tells the others the number, the index, that the address of its loopback has in it. What goes to that address crosses with the block's first label plus the index, the same on the whole path, and no protocol hands labels out link by link. Any other network crosses as plain IP."},
		actions.Action[SegmentRoutingCapable]{Type: "isis_set_segment_routing", Label: "Run segment routing", Params: actions.P(actions.FirstLabel, actions.LastLabel), State: "isis_segment_routing", KeepsPlace: true,
			Run: func(c SegmentRoutingCapable, a types.ActionEntry) ([][]string, error) {
				first, last, err := srBlock(a)
				if err != nil {
					return nil, err
				}
				return c.ISISSetSegmentRouting(first, last), nil
			}},
		actions.Action[SegmentRoutingCapable]{Type: "isis_remove_segment_routing", Label: "Stop segment routing", State: "isis_segment_routing", Clears: true, ClearsAlso: []string{"isis_node_index"},
			Run: func(c SegmentRoutingCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveSegmentRouting(), nil
			}},
		actions.Action[SegmentRoutingCapable]{Type: "isis_set_node_index", Label: "Set node index", Params: actions.P(actions.CIDR, actions.Index), State: "isis_node_index", Key: keySRPrefix,
			Run: func(c SegmentRoutingCapable, a types.ActionEntry) ([][]string, error) {
				prefix, err := SRPrefix(a)
				if err != nil {
					return nil, err
				}
				if a.Index > MaxSRIndex {
					return nil, fmt.Errorf("%s: index is between 1 and %d and under the size of the block, got %d", a.Type, MaxSRIndex, a.Index)
				}
				return c.ISISSetNodeIndex(prefix, a.Index), nil
			}},
		actions.Action[SegmentRoutingCapable]{Type: "isis_remove_node_index", Label: "Remove node index", Params: actions.P(actions.CIDR), State: "isis_node_index", Key: keySRPrefix, Clears: true,
			Run: func(c SegmentRoutingCapable, a types.ActionEntry) ([][]string, error) {
				prefix, err := SRPrefix(a)
				if err != nil {
					return nil, err
				}
				return c.ISISRemoveNodeIndex(prefix), nil
			}},
	)
}
