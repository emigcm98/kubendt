package capabilities

import (
	"kubendt/actions"
	"kubendt/types"
)

// PCECapable is a router that computes paths for the others, a PCE. It
// draws its map from the IS-IS it takes part in, where the routers that run
// traffic engineering told their links, and answers the edges that ask it
// from the address it is given, one of its loopbacks.
type PCECapable interface {
	PCESetServer(address string) [][]string
	PCERemoveServer() [][]string
}

// PCEInspector reads the edges that hold a session with the PCE and the
// paths it gave each.
type PCEInspector interface {
	PCEClients(namespace, pod string) (Rows, error)
	PCEPaths(namespace, pod string) (Rows, error)
}

func init() {
	actions.Register[PCECapable](
		actions.Capability{ID: "PCECapable", Family: actions.FamilyMPLS, Label: "Path computation", Description: "A router that computes paths for the others, a PCE. It runs IS-IS in the core like any other router and draws its map from what the routers with traffic engineering told there. The edges ask it for a path to another edge and it answers with the labels to put on the packets, at the address of its loopback."},
		actions.Action[PCECapable]{Type: "pce_set_server", Label: "Compute paths", Params: actions.P(actions.Local), State: "pce_server",
			Run: func(c PCECapable, a types.ActionEntry) ([][]string, error) {
				address, err := ownIPv4(a, "local", a.Local)
				if err != nil {
					return nil, err
				}
				return c.PCESetServer(address), nil
			}},
		actions.Action[PCECapable]{Type: "pce_remove_server", Label: "Stop computing paths", State: "pce_server", Clears: true,
			Run: func(c PCECapable, a types.ActionEntry) ([][]string, error) { return c.PCERemoveServer(), nil }},
	)
}
