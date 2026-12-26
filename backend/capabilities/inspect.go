package capabilities

import (
	"regexp"

	"kubendt/actions"
)

// Rows is what an inspection returns: one map per row, the keys the
// declared columns, every value a string so the panel renders any of them.
type Rows = []map[string]string

// The inspector interfaces. A driver offers an inspection by implementing
// the interface; the bases below give the Linux reads, FRR and VyOS read
// through vtysh.
type InterfaceInspector interface {
	Interfaces(namespace, pod string) (Rows, error)
}

type RouteInspector interface {
	Routes(namespace, pod string) (Rows, error)
}

type NeighborInspector interface {
	Neighbors(namespace, pod string) (Rows, error)
}

type NATRuleInspector interface {
	NATRules(namespace, pod string) (Rows, error)
}

type FirewallRuleInspector interface {
	FirewallRules(namespace, pod string) (Rows, error)
}

type FDBInspector interface {
	BridgeFDB(namespace, pod string) (Rows, error)
}

type VLANInspector interface {
	VLANPorts(namespace, pod string) (Rows, error)
}

type OSPFInspector interface {
	OSPFNeighbors(namespace, pod string) (Rows, error)
	OSPFInterfaces(namespace, pod string) (Rows, error)
}

type OSPF6Inspector interface {
	OSPF6Neighbors(namespace, pod string) (Rows, error)
	OSPF6Interfaces(namespace, pod string) (Rows, error)
}

type RIPInspector interface {
	RIPRoutes(namespace, pod string) (Rows, error)
}

type MulticastReceiverInspector interface {
	MulticastGroups(namespace, pod string) (Rows, error)
}

type PIMInspector interface {
	PIMNeighbors(namespace, pod string) (Rows, error)
	PIMRendezvousPoints(namespace, pod string) (Rows, error)
	IGMPGroups(namespace, pod string) (Rows, error)
	MulticastRoutes(namespace, pod string) (Rows, error)
}

type BGPInspector interface {
	BGPSummary(namespace, pod string) (Rows, error)
	BGPRoutes(namespace, pod string) (Rows, error)
}

type BFDInspector interface {
	BFDPeers(namespace, pod string) (Rows, error)
}

type ISISInspector interface {
	ISISNeighbors(namespace, pod string) (Rows, error)
}

type RouterAdvertInspector interface {
	RouterAdverts(namespace, pod string) (Rows, error)
}

type VRRPInspector interface {
	VRRPGroups(namespace, pod string) (Rows, error)
}

type DHCPInspector interface {
	DHCPLeases(namespace, pod string) (Rows, error)
}

type DHCPClientInspector interface {
	DHCPClient(namespace, pod string) (Rows, error)
}

type WireGuardInspector interface {
	WGInterfaces(namespace, pod string) (Rows, error)
	WGPeers(namespace, pod string) (Rows, error)
}

type GREInspector interface {
	GRETunnels(namespace, pod string) (Rows, error)
}

// LDPInspector reads who the node speaks LDP with and the labels it and
// they gave each prefix.
type LDPInspector interface {
	LDPNeighbors(namespace, pod string) (Rows, error)
	LDPBindings(namespace, pod string) (Rows, error)
}

type VXLANInspector interface {
	VXLANTunnels(namespace, pod string) (Rows, error)
}

// DaemonNotRunningError is what a read answers when the daemon behind it is
// not up on the node, a router deployed before its capability existed for
// instance; the endpoint turns it into an empty result with a note.
type DaemonNotRunningError struct{ Daemon string }

func (e *DaemonNotRunningError) Error() string { return e.Daemon + " is not running" }

var notRunningRe = regexp.MustCompile(`\b([a-z0-9]+d) is not running`)

// VtyshError maps vtysh's "<daemon> is not running" to its own error and
// leaves any other failure as it came.
func VtyshError(out []byte, err error) error {
	if err == nil {
		return nil
	}
	for _, text := range []string{string(out), err.Error()} {
		if m := notRunningRe.FindStringSubmatch(text); m != nil {
			return &DaemonNotRunningError{Daemon: m[1]}
		}
	}
	return err
}

func cols(pairs ...string) []actions.Column {
	out := make([]actions.Column, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, actions.Column{Name: pairs[i], Label: pairs[i+1]})
	}
	return out
}

func init() {
	actions.RegisterInspections[InterfaceInspector]("L2Capable",
		actions.Inspection[InterfaceInspector]{ID: "interfaces", Label: "Interfaces", Columns: append(cols("interface", "Interface", "state", "State", "mtu", "MTU", "mac", "MAC"), actions.Column{Name: "addresses", Label: "Addresses", Description: "Global addresses, link-locals left out"}, actions.Column{Name: "master", Label: "Master", Description: "The bridge the interface is a port of"}, actions.Column{Name: "parent", Label: "Parent", Description: "The interface a VLAN subinterface rides on"}),
			Run: func(c InterfaceInspector, ns, pod string) (Rows, error) { return c.Interfaces(ns, pod) }})
	actions.RegisterInspections[RouteInspector]("L3Capable",
		actions.Inspection[RouteInspector]{ID: "routes", Label: "Routing table", Columns: append(cols("destination", "Destination", "protocol", "Protocol", "gateway", "Gateway", "interface", "Interface"), actions.Column{Name: "distance", Label: "AD", Description: "Administrative distance"}, actions.Column{Name: "metric", Label: "Metric", Description: "The protocol's own metric"}, actions.Column{Name: "status", Label: "Status"}),
			Run: func(c RouteInspector, ns, pod string) (Rows, error) { return c.Routes(ns, pod) }})
	actions.RegisterInspections[NeighborInspector]("L3Capable",
		actions.Inspection[NeighborInspector]{ID: "neighbors", Label: "ARP and NDP", Columns: cols("address", "Address", "interface", "Interface", "mac", "MAC", "state", "State"),
			Run: func(c NeighborInspector, ns, pod string) (Rows, error) { return c.Neighbors(ns, pod) }})
	actions.RegisterInspections[NATRuleInspector]("NATCapable",
		actions.Inspection[NATRuleInspector]{ID: "nat_rules", Label: "NAT rules", Columns: cols("family", "Family", "chain", "Chain", "rule", "Rule"),
			Run: func(c NATRuleInspector, ns, pod string) (Rows, error) { return c.NATRules(ns, pod) }})
	actions.RegisterInspections[FirewallRuleInspector]("FirewallCapable",
		actions.Inspection[FirewallRuleInspector]{ID: "firewall_rules", Label: "Firewall rules",
			Columns: append(cols("family", "Family", "chain", "Chain"),
				actions.Column{Name: "rule", Label: "Rule", Description: "The rule's number, policy for the chain's own, empty for a rule KubeNDT did not write"},
				actions.Column{Name: "match", Label: "Match"}, actions.Column{Name: "action", Label: "Action"},
				actions.Column{Name: "packets", Label: "Packets", Description: "Matched since the rule was written"}, actions.Column{Name: "bytes", Label: "Bytes"}),
			Run: func(c FirewallRuleInspector, ns, pod string) (Rows, error) { return c.FirewallRules(ns, pod) }})
	actions.RegisterInspections[FDBInspector]("SwitchCapable",
		actions.Inspection[FDBInspector]{ID: "bridge_fdb", Label: "MAC table", Columns: cols("bridge", "Bridge", "mac", "MAC", "interface", "Interface", "vlan", "VLAN", "flags", "Flags"),
			Run: func(c FDBInspector, ns, pod string) (Rows, error) { return c.BridgeFDB(ns, pod) }})
	actions.RegisterInspections[VLANInspector]("VLANCapable",
		actions.Inspection[VLANInspector]{ID: "vlan_ports", Label: "VLAN ports", Columns: append(cols("port", "Port", "mode", "Mode", "vlans", "VLANs"), actions.Column{Name: "native", Label: "Native", Description: "The VLAN of untagged frames, the PVID"}),
			Run: func(c VLANInspector, ns, pod string) (Rows, error) { return c.VLANPorts(ns, pod) }})
	actions.RegisterInspections[OSPFInspector]("OSPFCapable",
		actions.Inspection[OSPFInspector]{ID: "ospf_neighbors", Label: "OSPF neighbors", Columns: cols("neighbor", "Neighbor", "address", "Address", "interface", "Interface", "state", "State", "role", "Role", "priority", "Priority", "dead_time", "Dead time"),
			Run: func(c OSPFInspector, ns, pod string) (Rows, error) { return c.OSPFNeighbors(ns, pod) }},
		actions.Inspection[OSPFInspector]{ID: "ospf_interfaces", Label: "OSPF interfaces", Columns: append(cols("interface", "Interface", "address", "Address", "area", "Area", "network_type", "Network type", "state", "State", "cost", "Cost"),
			append([]actions.Column{{Name: "bandwidth", Label: "Bandwidth", Description: "Mbit/s, what the cost is reckoned from unless one is set; a link's kind tells it to an FRR router"}},
				cols("priority", "Priority", "neighbors", "Neighbors", "passive", "Passive")...)...),
			Run: func(c OSPFInspector, ns, pod string) (Rows, error) { return c.OSPFInterfaces(ns, pod) }})
	actions.RegisterInspections[OSPF6Inspector]("OSPF6Capable",
		actions.Inspection[OSPF6Inspector]{ID: "ospf6_neighbors", Label: "OSPFv3 neighbors", Columns: cols("neighbor", "Neighbor", "interface", "Interface", "state", "State", "role", "Role", "priority", "Priority", "dead_time", "Dead time"),
			Run: func(c OSPF6Inspector, ns, pod string) (Rows, error) { return c.OSPF6Neighbors(ns, pod) }},
		actions.Inspection[OSPF6Inspector]{ID: "ospf6_interfaces", Label: "OSPFv3 interfaces", Columns: cols("interface", "Interface", "area", "Area", "state", "State", "cost", "Cost", "priority", "Priority", "hello", "Hello", "dead", "Dead", "passive", "Passive"),
			Run: func(c OSPF6Inspector, ns, pod string) (Rows, error) { return c.OSPF6Interfaces(ns, pod) }})
	actions.RegisterInspections[RIPInspector]("RIPCapable",
		actions.Inspection[RIPInspector]{ID: "rip_routes", Label: "RIP routes", Columns: cols("destination", "Destination", "gateway", "Gateway", "interface", "Interface", "metric", "Metric"),
			Run: func(c RIPInspector, ns, pod string) (Rows, error) { return c.RIPRoutes(ns, pod) }})
	actions.RegisterInspections[BGPInspector]("BGPCapable",
		actions.Inspection[BGPInspector]{ID: "bgp_summary", Label: "BGP neighbors", Columns: cols("family", "Family", "neighbor", "Neighbor", "remote_as", "Remote AS", "state", "State", "prefixes_received", "Received", "prefixes_sent", "Sent", "uptime", "Uptime"),
			Run: func(c BGPInspector, ns, pod string) (Rows, error) { return c.BGPSummary(ns, pod) }},
		actions.Inspection[BGPInspector]{ID: "bgp_routes", Label: "BGP routes", Columns: cols("family", "Family", "prefix", "Prefix", "next_hop", "Next hop", "local_pref", "LocPrf", "med", "MED", "as_path", "AS path", "best", "Best"),
			Run: func(c BGPInspector, ns, pod string) (Rows, error) { return c.BGPRoutes(ns, pod) }})
	actions.RegisterInspections[BFDInspector]("BFDCapable",
		actions.Inspection[BFDInspector]{ID: "bfd_peers", Label: "BFD peers", Columns: append(cols("peer", "Peer", "interface", "Interface", "state", "State", "uptime", "Uptime"),
			actions.Column{Name: "transmit", Label: "Tx", Description: "Transmit interval in use, in milliseconds"}, actions.Column{Name: "receive", Label: "Rx", Description: "Receive interval in use, in milliseconds"},
			actions.Column{Name: "multiplier", Label: "Mult", Description: "Packets lost in a row before the peer is down"}),
			Run: func(c BFDInspector, ns, pod string) (Rows, error) { return c.BFDPeers(ns, pod) }})
	actions.RegisterInspections[ISISInspector]("ISISCapable",
		actions.Inspection[ISISInspector]{ID: "isis_neighbors", Label: "IS-IS neighbors", Columns: cols("neighbor", "Neighbor", "interface", "Interface", "level", "Level", "state", "State", "hold_time", "Hold time"),
			Run: func(c ISISInspector, ns, pod string) (Rows, error) { return c.ISISNeighbors(ns, pod) }})
	actions.RegisterInspections[MulticastReceiverInspector]("MulticastReceiverCapable",
		actions.Inspection[MulticastReceiverInspector]{ID: "multicast_groups", Label: "Multicast groups", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "group", Label: "Group", Description: "A group the node is a member of, through a receiver that listens for it"},
			actions.Column{Name: "source", Label: "Source", Description: "Where the last stream came from"},
			actions.Column{Name: "streams", Label: "Streams", Description: "Streams that ended; one still running is counted when it does"},
			actions.Column{Name: "received", Label: "Received", Description: "Datagrams, over those streams"},
			actions.Column{Name: "lost", Label: "Lost", Description: "Datagrams the sender numbered and the receiver did not get"}),
			Run: func(c MulticastReceiverInspector, ns, pod string) (Rows, error) { return c.MulticastGroups(ns, pod) }})
	actions.RegisterInspections[PIMInspector]("PIMCapable",
		actions.Inspection[PIMInspector]{ID: "pim_neighbors", Label: "PIM neighbors", Columns: append(cols("interface", "Interface", "neighbor", "Neighbor", "uptime", "Uptime"),
			actions.Column{Name: "hold_time", Label: "Hold time", Description: "What is left before the neighbour is given up, renewed by each of its hellos"}),
			Run: func(c PIMInspector, ns, pod string) (Rows, error) { return c.PIMNeighbors(ns, pod) }},
		actions.Inspection[PIMInspector]{ID: "pim_rp", Label: "Rendezvous points", Columns: append(cols("rp", "Rendezvous point", "groups", "Groups"),
			actions.Column{Name: "interface", Label: "Interface", Description: "The way to it by the unicast routes, none while there is no route"},
			actions.Column{Name: "this_router", Label: "This router", Description: "yes on the router that holds the address on an interface that runs PIM"}),
			Run: func(c PIMInspector, ns, pod string) (Rows, error) { return c.PIMRendezvousPoints(ns, pod) }},
		actions.Inspection[PIMInspector]{ID: "igmp_groups", Label: "Group members", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "group", Label: "Group", Description: "A group some host on the interface's network has joined"},
			actions.Column{Name: "uptime", Label: "Uptime"}),
			Run: func(c PIMInspector, ns, pod string) (Rows, error) { return c.IGMPGroups(ns, pod) }},
		actions.Inspection[PIMInspector]{ID: "multicast_routes", Label: "Multicast routes", Columns: append(
			[]actions.Column{{Name: "source", Label: "Source", Description: "* is the shared tree, any source through the rendezvous point"}},
			actions.Column{Name: "group", Label: "Group"},
			actions.Column{Name: "input", Label: "Input", Description: "Where the group's packets are taken from"},
			actions.Column{Name: "outputs", Label: "Outputs", Description: "Where they are sent on, towards members and routers that asked"},
			actions.Column{Name: "packets", Label: "Packets", Description: "Forwarded on this route so far"},
			actions.Column{Name: "uptime", Label: "Uptime"}),
			Run: func(c PIMInspector, ns, pod string) (Rows, error) { return c.MulticastRoutes(ns, pod) }})
	actions.RegisterInspections[RouterAdvertInspector]("RouterAdvertCapable",
		actions.Inspection[RouterAdvertInspector]{ID: "router_adverts", Label: "Router advertisements", Columns: append(cols("interface", "Interface", "prefixes", "Prefixes"),
			actions.Column{Name: "interval", Label: "Interval", Description: "Seconds between two advertisements at most; a host keeps the router for three of them"},
			actions.Column{Name: "lifetime", Label: "Lifetime", Description: "Seconds a host keeps the address it made in a prefix"}),
			Run: func(c RouterAdvertInspector, ns, pod string) (Rows, error) { return c.RouterAdverts(ns, pod) }})
	actions.RegisterInspections[VRRPInspector]("VRRPCapable",
		actions.Inspection[VRRPInspector]{ID: "vrrp_groups", Label: "VRRP groups", Columns: append(cols("interface", "Interface", "vrid", "VRID"),
			actions.Column{Name: "state", Label: "State", Description: "Master holds the group's addresses, Backup waits for it to go quiet"},
			actions.Column{Name: "priority", Label: "Priority"}, actions.Column{Name: "addresses", Label: "Addresses"},
			actions.Column{Name: "interval", Label: "Interval", Description: "Seconds between two advertisements, the same on every router of the group; a backup takes over after three with none"},
			actions.Column{Name: "preempt", Label: "Preempt", Description: "Whether it takes the addresses back from a router of a lower priority"}),
			Run: func(c VRRPInspector, ns, pod string) (Rows, error) { return c.VRRPGroups(ns, pod) }})
	actions.RegisterInspections[DHCPInspector]("DHCPServerCapable",
		actions.Inspection[DHCPInspector]{ID: "dhcp_leases", Label: "DHCP leases", Columns: append(cols("address", "Address", "mac", "MAC", "hostname", "Host name"),
			actions.Column{Name: "pool", Label: "Pool", Description: "The subnet of the pool the address came from"},
			actions.Column{Name: "state", Label: "State"},
			actions.Column{Name: "remaining", Label: "Remaining", Description: "Seconds until the lease ends unless the host renews it"}),
			Run: func(c DHCPInspector, ns, pod string) (Rows, error) { return c.DHCPLeases(ns, pod) }})
	actions.RegisterInspections[WireGuardInspector]("WireGuardCapable",
		actions.Inspection[WireGuardInspector]{ID: "wg_interfaces", Label: "WireGuard interfaces", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "public_key", Label: "Public key", Description: "What a peer of this node is given as its public_key"},
			actions.Column{Name: "listen_port", Label: "Port"}, actions.Column{Name: "peers", Label: "Peers"}),
			Run: func(c WireGuardInspector, ns, pod string) (Rows, error) { return c.WGInterfaces(ns, pod) }},
		actions.Inspection[WireGuardInspector]{ID: "wg_peers", Label: "WireGuard peers", Columns: append(cols("interface", "Interface", "name", "Name", "public_key", "Public key"),
			actions.Column{Name: "endpoint", Label: "Endpoint", Description: "Where its last packet came from, or where it is to be found"},
			actions.Column{Name: "allowed_ips", Label: "Allowed IPs"},
			actions.Column{Name: "handshake", Label: "Handshake", Description: "Seconds since the last one, renewed every two minutes while there is traffic"},
			actions.Column{Name: "received", Label: "Received", Description: "Bytes"}, actions.Column{Name: "sent", Label: "Sent", Description: "Bytes"},
			actions.Column{Name: "keepalive", Label: "Keepalive", Description: "Seconds between the packets that keep a NAT on the way open"}),
			Run: func(c WireGuardInspector, ns, pod string) (Rows, error) { return c.WGPeers(ns, pod) }})
	actions.RegisterInspections[MPLSCapable]("MPLSCapable",
		actions.Inspection[MPLSCapable]{ID: "mpls_labels", Label: "Label table", Columns: cols("label", "Label", "out_label", "Out", "gateway", "Next hop", "interface", "Interface", "origin", "From", "status", "Status"),
			Run: func(c MPLSCapable, ns, pod string) (Rows, error) { return c.MPLSLabels(ns, pod) }})
	actions.RegisterInspections[LDPInspector]("LDPCapable",
		actions.Inspection[LDPInspector]{ID: "ldp_neighbors", Label: "LDP neighbors", Columns: cols("neighbor", "Neighbor", "address", "Address", "interface", "Interface", "state", "State", "uptime", "Uptime"),
			Run: func(c LDPInspector, ns, pod string) (Rows, error) { return c.LDPNeighbors(ns, pod) }},
		actions.Inspection[LDPInspector]{ID: "ldp_bindings", Label: "LDP labels", Columns: append(cols("prefix", "Prefix", "neighbor", "Neighbor"),
			actions.Column{Name: "local_label", Label: "Local", Description: "The label this router gave the prefix"}, actions.Column{Name: "remote_label", Label: "Remote", Description: "The label the neighbor gave it"},
			actions.Column{Name: "in_use", Label: "In use", Description: "The neighbor is this router's way to the prefix"}),
			Run: func(c LDPInspector, ns, pod string) (Rows, error) { return c.LDPBindings(ns, pod) }})
	actions.RegisterInspections[SegmentRoutingInspector]("SegmentRoutingCapable",
		actions.Inspection[SegmentRoutingInspector]{ID: "sr_nodes", Label: "Segment routing nodes", Columns: append(cols("node", "Node", "prefix", "Prefix"),
			actions.Column{Name: "index", Label: "Index", Description: "The number the node gave the prefix in its block"},
			actions.Column{Name: "label", Label: "Label", Description: "The block's first label plus the index, what a packet for the prefix carries"},
			actions.Column{Name: "block", Label: "Block", Description: "The labels the node keeps for segment routing, the same on every router of a core"}),
			Run: func(c SegmentRoutingInspector, ns, pod string) (Rows, error) { return c.SRNodes(ns, pod) }})
	actions.RegisterInspections[PCEInspector]("PCECapable",
		actions.Inspection[PCEInspector]{ID: "pce_clients", Label: "PCE clients", Columns: append(cols("client", "Client"),
			actions.Column{Name: "state", Label: "State", Description: "up once the edge holds its session with this router"}),
			Run: func(c PCEInspector, ns, pod string) (Rows, error) { return c.PCEClients(ns, pod) }},
		actions.Inspection[PCEInspector]{ID: "pce_paths", Label: "PCE paths", Columns: append(cols("client", "Client", "name", "Name", "endpoint", "To", "state", "State"),
			actions.Column{Name: "minimize", Label: "Keeps least", Description: "igp, the metric IS-IS routes by, or te, the links' second one"},
			actions.Column{Name: "metric", Label: "Metric", Description: "What the path adds up to in it"},
			actions.Column{Name: "labels", Label: "Labels", Description: "The labels this router answered with, the first one outermost"}),
			Run: func(c PCEInspector, ns, pod string) (Rows, error) { return c.PCEPaths(ns, pod) }})
	actions.RegisterInspections[SRPolicyInspector]("SRPolicyCapable",
		actions.Inspection[SRPolicyInspector]{ID: "srte_pce", Label: "PCE session", Columns: cols("pce", "PCE", "state", "State"),
			Run: func(c SRPolicyInspector, ns, pod string) (Rows, error) { return c.SRTEPCE(ns, pod) }},
		actions.Inspection[SRPolicyInspector]{ID: "srte_policies", Label: "Policies", Columns: append(cols("color", "Color", "endpoint", "To", "state", "State"),
			actions.Column{Name: "minimize", Label: "Keeps least", Description: "igp, the metric IS-IS routes by, or te, the links' second one"},
			actions.Column{Name: "labels", Label: "Labels", Description: "The labels of the path the PCE gave, the first one outermost"},
			actions.Column{Name: "binding_label", Label: "Binding", Description: "The label that stands for the whole path on this router"}),
			Run: func(c SRPolicyInspector, ns, pod string) (Rows, error) { return c.SRTEPolicies(ns, pod) }})
	actions.RegisterInspections[GREInspector]("GRECapable",
		actions.Inspection[GREInspector]{ID: "gre_tunnels", Label: "GRE tunnels", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "local", Label: "Local", Description: "This router's end, the address its packets leave from"},
			actions.Column{Name: "remote", Label: "Remote", Description: "The other router's end"},
			actions.Column{Name: "addresses", Label: "Addresses"},
			actions.Column{Name: "mtu", Label: "MTU", Description: "The same at both ends, or a routing protocol across it does not come up"},
			actions.Column{Name: "state", Label: "State"}),
			Run: func(c GREInspector, ns, pod string) (Rows, error) { return c.GRETunnels(ns, pod) }})
	actions.RegisterInspections[VXLANInspector]("VXLANCapable",
		actions.Inspection[VXLANInspector]{ID: "vxlan_tunnels", Label: "VXLAN tunnels", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "vni", Label: "VNI", Description: "The tunnel's network number, the same at both ends"},
			actions.Column{Name: "local", Label: "Local", Description: "This router's end, the address its packets leave from"},
			actions.Column{Name: "remote", Label: "Remote", Description: "The other router's end"},
			actions.Column{Name: "bridge", Label: "Bridge", Description: "The bridge it is a port of"},
			actions.Column{Name: "mtu", Label: "MTU"},
			actions.Column{Name: "state", Label: "State"}),
			Run: func(c VXLANInspector, ns, pod string) (Rows, error) { return c.VXLANTunnels(ns, pod) }})
	actions.RegisterInspections[DHCPClientInspector]("DHCPClientCapable",
		actions.Inspection[DHCPClientInspector]{ID: "dhcp_client", Label: "DHCP client", Columns: append(cols("interface", "Interface"),
			actions.Column{Name: "state", Label: "State", Description: "bound with a lease, asking while no server has answered"},
			actions.Column{Name: "address", Label: "Address"}, actions.Column{Name: "gateway", Label: "Gateway"}, actions.Column{Name: "dns", Label: "DNS"},
			actions.Column{Name: "domain", Label: "Domain"}, actions.Column{Name: "server", Label: "Server"},
			actions.Column{Name: "lease", Label: "Lease", Description: "Seconds the server granted, renewed at half of them"}),
			Run: func(c DHCPClientInspector, ns, pod string) (Rows, error) { return c.DHCPClient(ns, pod) }})
}
