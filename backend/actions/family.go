package actions

// CapabilityFamily is what a capability is about. A capability stays one
// protocol or function with its own interface, a driver says yes or no to
// each, and a listing groups them by family.
type CapabilityFamily struct {
	ID    string
	Label string
}

var (
	FamilyInterfaces = CapabilityFamily{ID: "interfaces", Label: "Interfaces and addressing"}
	FamilySwitching  = CapabilityFamily{ID: "switching", Label: "Switching"}
	FamilyRouting    = CapabilityFamily{ID: "routing", Label: "Routing protocols"}
	FamilyMPLS       = CapabilityFamily{ID: "mpls", Label: "MPLS and segment routing"}
	FamilyServices   = CapabilityFamily{ID: "services", Label: "LAN services"}
	FamilySecurity   = CapabilityFamily{ID: "security", Label: "NAT and firewall"}
	FamilyTunnels    = CapabilityFamily{ID: "tunnels", Label: "VPN and tunnels"}
	FamilySDN        = CapabilityFamily{ID: "sdn", Label: "SDN and programmable"}
	FamilyPlatform   = CapabilityFamily{ID: "platform", Label: "On every node"}
)

// Families in the order a listing shows them.
var Families = []CapabilityFamily{
	FamilyInterfaces, FamilySwitching, FamilyRouting, FamilyMPLS, FamilyServices,
	FamilySecurity, FamilyTunnels, FamilySDN, FamilyPlatform,
}

// familyRank is a family's place in a listing, after every known one for a
// capability that names none.
func familyRank(f CapabilityFamily) int {
	for i, known := range Families {
		if known.ID == f.ID {
			return i
		}
	}
	return len(Families)
}
