package capabilities

import (
	"fmt"
	"net"
	"strconv"

	"kubendt/actions"
	"kubendt/types"
)

// StaticLabelCapable is a node whose MPLS labels can be written by hand,
// with no protocol handing them out. A static route puts labels on what it
// carries, which add_static_route does when it is given any, and an entry
// here takes a label in and hands the packet on with another, or with none.
// A path is those written one router after the other. A route with more
// than one label names the routers on its way, the outermost the first to
// be read: not every router writes more than one.
type StaticLabelCapable interface {
	AddLabelledStaticRoute(dstCIDR, via, dev string, distance int, labels []int) [][]string
	MPLSAddLabelSwap(s LabelSwap) [][]string
	MPLSRemoveLabelSwap(label int) [][]string
}

// LabelSwap is what mpls_add_label_swap describes. OutLabel 0 takes the
// label off, as the router before the last one of a path does.
type LabelSwap struct {
	Label    int
	Gateway  string
	OutLabel int
}

// The labels a user may write: twenty bits, less the sixteen at the bottom
// that MPLS keeps for itself.
const (
	MinLabel = 16
	MaxLabel = 1048575
)

// MaxRouteLabels is how many labels a route may put on a packet.
const MaxRouteLabels = 8

// LabelPop is the label that asks the next router for none, which is how a
// router shows an entry that takes the label off.
const LabelPop = 3

var swapLabel = actions.Label.Between(MinLabel, MaxLabel)

func labelInRange(actionType, field string, label int) error {
	if label < MinLabel || label > MaxLabel {
		return fmt.Errorf("%s: %s is a label between %d and %d, got %d", actionType, field, MinLabel, MaxLabel, label)
	}
	return nil
}

// labelledRoute checks what a static route needs to carry labels.
func labelledRoute(a types.ActionEntry) error {
	if len(a.Labels) > MaxRouteLabels {
		return fmt.Errorf("%s: a route carries up to %d labels, got %d", a.Type, MaxRouteLabels, len(a.Labels))
	}
	for _, label := range a.Labels {
		if err := labelInRange(a.Type, "labels", label); err != nil {
			return err
		}
	}
	if ip, _, err := net.ParseCIDR(a.DstCIDR); err != nil || ip.To4() == nil {
		return fmt.Errorf("%s: labels go on a route to an IPv4 prefix, got %q", a.Type, a.DstCIDR)
	}
	if ip := net.ParseIP(a.Gateway); ip == nil || ip.To4() == nil {
		return fmt.Errorf("%s: a route with labels goes through an IPv4 gateway, got %q", a.Type, a.Gateway)
	}
	if a.BFD {
		return fmt.Errorf("%s: a route with labels is not watched with bfd", a.Type)
	}
	return nil
}

func labelSwap(a types.ActionEntry) (LabelSwap, error) {
	if err := labelInRange(a.Type, "label", a.Label); err != nil {
		return LabelSwap{}, err
	}
	if ip := net.ParseIP(a.Gateway); ip == nil || ip.To4() == nil {
		return LabelSwap{}, fmt.Errorf("%s: gateway is the IPv4 address of the next router, on one of this one's links, got %q", a.Type, a.Gateway)
	}
	if a.OutLabel != 0 {
		if err := labelInRange(a.Type, "out_label", a.OutLabel); err != nil {
			return LabelSwap{}, err
		}
	}
	return LabelSwap{Label: a.Label, Gateway: a.Gateway, OutLabel: a.OutLabel}, nil
}

func keyLabel(a types.ActionEntry) string { return strconv.Itoa(a.Label) }

func init() {
	actions.Register[StaticLabelCapable](
		actions.Capability{ID: "StaticLabelCapable", Family: actions.FamilyMPLS, Label: "Labels by hand", Description: "A node whose MPLS labels are written by hand, with no protocol handing them out. The first router of a path puts a label on what goes to a destination, with add_static_route and its label. Each router after it has an entry that takes that label in and hands the packet on with another, and the one before the last takes it off. A change in the network moves none of it."},
		actions.Action[StaticLabelCapable]{Type: "mpls_add_label_swap", Label: "Add label entry", Params: actions.P(swapLabel, actions.Gateway, actions.OutLabel.Between(MinLabel, MaxLabel)), State: "mpls_label_swap", Key: keyLabel,
			Run: func(c StaticLabelCapable, a types.ActionEntry) ([][]string, error) {
				s, err := labelSwap(a)
				if err != nil {
					return nil, err
				}
				return c.MPLSAddLabelSwap(s), nil
			}},
		actions.Action[StaticLabelCapable]{Type: "mpls_remove_label_swap", Label: "Remove label entry", Params: actions.P(swapLabel), State: "mpls_label_swap", Key: keyLabel, Clears: true,
			Run: func(c StaticLabelCapable, a types.ActionEntry) ([][]string, error) {
				if err := labelInRange(a.Type, "label", a.Label); err != nil {
					return nil, err
				}
				return c.MPLSRemoveLabelSwap(a.Label), nil
			}},
	)
}

// LabelOut is how a label table shows what an entry hands a packet on with.
func LabelOut(label string) string {
	if label == strconv.Itoa(LabelPop) || label == "" {
		return "none"
	}
	return label
}
