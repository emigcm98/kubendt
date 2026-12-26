package drivers_base

import (
	"testing"

	"kubendt/actions"
	"kubendt/drivers/drivers/exos"
	"kubendt/drivers/drivers/faucet"
	"kubendt/drivers/drivers/freertr"
	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxhost"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/drivers/drivers/linuxswitch"
	"kubendt/drivers/drivers/openwrt"
	"kubendt/drivers/drivers/ovs"
	"kubendt/drivers/drivers/p4bmv2"
	"kubendt/drivers/drivers/vyos"
	"kubendt/drivers/drivers/xrd"
)

// What each driver offers to read, by capability.
func TestInspectionsPerDriver(t *testing.T) {
	want := map[string]map[string][]string{
		"HostDriver":             {"L2Capable": {"interfaces"}, "L3Capable": {"neighbors", "routes"}, "DHCPClientCapable": {"dhcp_client"}, "MulticastReceiverCapable": {"multicast_groups"}},
		"FaucetControllerDriver": {"L2Capable": {"interfaces"}, "L3Capable": {"neighbors", "routes"}, "SDNControllerCapable": {"datapath_ports", "datapaths", "learned_hosts"}},
		"LinuxSwitchDriver":      {"L2Capable": {"interfaces"}, "L3Capable": {"neighbors", "routes"}, "SwitchCapable": {"bridge_fdb"}, "VLANCapable": {"vlan_ports"}, "STPCapable": {"stp_bridges", "stp_ports"}},
		"OpenVSwitchDriver":      {"L2Capable": {"interfaces"}, "SwitchCapable": {"bridge_fdb"}, "VLANCapable": {"vlan_ports"}, "STPCapable": {"stp_bridges", "stp_ports"}, "OpenFlowCapable": {"openflow_bridges", "openflow_flows"}},
		"P4SwitchDriver":         {"L2Capable": {"interfaces"}, "P4Capable": {"p4_counters", "p4_entries", "p4_multicast_groups", "p4_ports", "p4_registers", "p4_tables"}},
		"LinuxRouterDriver":      {"L2Capable": {"interfaces"}, "GRECapable": {"gre_tunnels"}, "VXLANCapable": {"vxlan_tunnels"}, "L3Capable": {"neighbors", "routes"}, "NATCapable": {"nat_rules"}, "FirewallCapable": {"firewall_rules"}, "SwitchCapable": {"bridge_fdb"}, "VLANCapable": {"vlan_ports"}, "STPCapable": {"stp_bridges", "stp_ports"}},
		"FRRRouterDriver":        {"L2Capable": {"interfaces"}, "MPLSCapable": {"mpls_labels"}, "LDPCapable": {"ldp_bindings", "ldp_neighbors"}, "SegmentRoutingCapable": {"sr_nodes"}, "SRPolicyCapable": {"srte_pce", "srte_policies"}, "GRECapable": {"gre_tunnels"}, "VXLANCapable": {"vxlan_tunnels"}, "L3Capable": {"neighbors", "routes"}, "NATCapable": {"nat_rules"}, "FirewallCapable": {"firewall_rules"}, "SwitchCapable": {"bridge_fdb"}, "VLANCapable": {"vlan_ports"}, "STPCapable": {"stp_bridges", "stp_ports"}, "OSPFCapable": {"ospf_interfaces", "ospf_neighbors"}, "OSPF6Capable": {"ospf6_interfaces", "ospf6_neighbors"}, "RIPCapable": {"rip_routes"}, "BGPCapable": {"bgp_routes", "bgp_summary"}, "ISISCapable": {"isis_neighbors"}, "BFDCapable": {"bfd_peers"}, "RouterAdvertCapable": {"router_adverts"}, "VRRPCapable": {"vrrp_groups"}, "PIMCapable": {"igmp_groups", "multicast_routes", "pim_neighbors", "pim_rp"}},
		"VyOSRouterDriver":       {"L2Capable": {"interfaces"}, "MPLSCapable": {"mpls_labels"}, "LDPCapable": {"ldp_bindings", "ldp_neighbors"}, "SegmentRoutingCapable": {"sr_nodes"}, "GRECapable": {"gre_tunnels"}, "VXLANCapable": {"vxlan_tunnels"}, "L3Capable": {"neighbors", "routes"}, "NATCapable": {"nat_rules"}, "FirewallCapable": {"firewall_rules"}, "SwitchCapable": {"bridge_fdb"}, "OSPFCapable": {"ospf_interfaces", "ospf_neighbors"}, "OSPF6Capable": {"ospf6_interfaces", "ospf6_neighbors"}, "RIPCapable": {"rip_routes"}, "BGPCapable": {"bgp_routes", "bgp_summary"}, "ISISCapable": {"isis_neighbors"}, "BFDCapable": {"bfd_peers"}, "RouterAdvertCapable": {"router_adverts"}, "VRRPCapable": {"vrrp_groups"}, "DHCPServerCapable": {"dhcp_leases"}, "PIMCapable": {"igmp_groups", "multicast_routes", "pim_neighbors", "pim_rp"}},
		"XRDRouterDriver":        {"L2Capable": {"interfaces"}, "MPLSCapable": {"mpls_labels"}, "LDPCapable": {"ldp_bindings", "ldp_neighbors"}, "SegmentRoutingCapable": {"sr_nodes"}, "PCECapable": {"pce_clients", "pce_paths"}, "SRPolicyCapable": {"srte_pce", "srte_policies"}, "L3Capable": {"neighbors", "routes"}, "BGPCapable": {"bgp_routes", "bgp_summary"}, "ISISCapable": {"isis_neighbors"}},
		"EXOSSwitchDriver":       {"SwitchCapable": {"bridge_fdb"}, "VLANCapable": {"vlan_ports"}, "STPCapable": {"stp_bridges", "stp_ports"}},
		"FreeRtrRouterDriver":    {"L2Capable": {"interfaces"}, "MPLSCapable": {"mpls_labels"}, "LDPCapable": {"ldp_bindings", "ldp_neighbors"}, "SegmentRoutingCapable": {"sr_nodes"}, "L3Capable": {"neighbors", "routes"}, "OSPFCapable": {"ospf_interfaces", "ospf_neighbors"}, "OSPF6Capable": {"ospf6_interfaces", "ospf6_neighbors"}, "RIPCapable": {"rip_routes"}, "ISISCapable": {"isis_neighbors"}, "BFDCapable": {"bfd_peers"}, "VRRPCapable": {"vrrp_groups"}},
	}
	// An OpenWrt router reads what the FRR router it is built on reads, but
	// the VLANs and the spanning tree of a bridge, the GRE and VXLAN tunnels
	// and MPLS, which it leaves out, and the leases of its own DHCP server
	// and its WireGuard interfaces.
	want["OpenWrtRouterDriver"] = map[string][]string{"DHCPServerCapable": {"dhcp_leases"}, "WireGuardCapable": {"wg_interfaces", "wg_peers"}}
	for capability, reads := range want["FRRRouterDriver"] {
		if capability != "VLANCapable" && capability != "STPCapable" && capability != "GRECapable" && capability != "VXLANCapable" && capability != "MPLSCapable" && capability != "LDPCapable" && capability != "SegmentRoutingCapable" && capability != "SRPolicyCapable" {
			want["OpenWrtRouterDriver"][capability] = reads
		}
	}
	drivers := map[string]any{
		"OpenWrtRouterDriver": openwrt.NewOpenWrtRouterDriver(), "FreeRtrRouterDriver": freertr.NewFreeRtrRouterDriver(), "XRDRouterDriver": xrd.NewXRDRouterDriver(),
		"HostDriver": linuxhost.NewHostDriver(), "FaucetControllerDriver": faucet.NewFaucetControllerDriver(), "LinuxSwitchDriver": linuxswitch.NewLinuxSwitchDriver(), "OpenVSwitchDriver": ovs.NewOpenVSwitchDriver(), "P4SwitchDriver": p4bmv2.NewP4SwitchDriver(),
		"LinuxRouterDriver": linuxrouter.NewLinuxRouterDriver(), "FRRRouterDriver": frr.NewFRRRouterDriver(), "VyOSRouterDriver": vyos.NewVyOSRouterDriver(), "EXOSSwitchDriver": exos.NewEXOSSwitchDriver(),
	}
	for name, drv := range drivers {
		got := map[string][]string{}
		for _, c := range actions.ForDriver(drv) {
			for _, in := range c.Inspections {
				got[c.ID] = append(got[c.ID], in.ID)
			}
		}
		for capID, ids := range want[name] {
			if len(got[capID]) != len(ids) {
				t.Errorf("%s %s: got %v, want %v", name, capID, got[capID], ids)
				continue
			}
			for i := range ids {
				if got[capID][i] != ids[i] {
					t.Errorf("%s %s: got %v, want %v", name, capID, got[capID], ids)
					break
				}
			}
		}
		for capID := range got {
			if _, ok := want[name][capID]; !ok {
				t.Errorf("%s offers %v under %s, not expected", name, got[capID], capID)
			}
		}
	}
	if _, ok := actions.LookupInspection("ospf_neighbors"); !ok {
		t.Error("ospf_neighbors is not registered")
	}
}
