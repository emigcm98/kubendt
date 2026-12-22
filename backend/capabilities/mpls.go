package capabilities

import "kubendt/actions"

// MPLSCapable is a node that forwards packets by their label. What fills
// its table is another capability's, labels by hand or a protocol that
// hands them out, and none of them turns MPLS on by an action of its own:
// the first one a node is given does. The table is what this one reads.
type MPLSCapable interface {
	MPLSLabels(namespace, pod string) (Rows, error)
}

func init() {
	actions.Register[MPLSCapable](
		actions.Capability{ID: "MPLSCapable", Family: actions.FamilyMPLS, Label: "MPLS forwarding", Description: "A node that forwards packets by their label. Its label table says what it does with each one: the label a packet leaves with, or none, and the next router. The labels come from another capability, written by hand or handed out by LDP, and the first of them a node is given turns MPLS on for it."})
}
