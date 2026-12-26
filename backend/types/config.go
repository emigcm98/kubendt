package types

import "encoding/json"

// ActionFlags controls how an action is handled by the configurator.
type ActionFlags struct {
	// Persist controls whether the action is saved to history and deduplicated.
	// Default is true.
	Persist bool
	// Get controls whether command output is captured and returned in the API response.
	// Default is false.
	Get bool
}

// DefaultActionFlags returns the default flags for an action: persist=true, get=false.
func DefaultActionFlags() ActionFlags {
	return ActionFlags{Persist: true, Get: false}
}

type ConfigureNetworkRequest struct {
	Targets []PodConfig `json:"targets"`
	// Links shapes links by one of their ends. Each entry becomes add_qdisc
	// or del_qdisc actions on the interfaces of both ends, run with Targets.
	Links []LinkShaping `json:"links,omitempty"`
}

// LinkShaping shapes a link named by one of its ends. The peer end comes
// from the topology, so node and localIntf are enough; peerNode and peerIntf,
// when given, are checked against it.
type LinkShaping struct {
	Node      string `json:"node" example:"host-0"`
	LocalIntf string `json:"localIntf" example:"eth1"`
	PeerNode  string `json:"peerNode,omitempty" example:"switch-0"`
	PeerIntf  string `json:"peerIntf,omitempty" example:"eth1"`
	// Shaping goes on node's interface, the node to peer direction. Delay is one-way.
	Shaping *TCParamEntry `json:"shaping,omitempty"`
	// Symmetric puts the same shaping on the peer's interface. Reverse puts a
	// different one there instead. A link to the external network has no peer to shape.
	Symmetric bool          `json:"symmetric,omitempty" example:"true"`
	Reverse   *TCParamEntry `json:"reverse,omitempty"`
	// Remove clears the shaping on both ends.
	Remove bool `json:"remove,omitempty" example:"false"`
	// MTU sets the link's MTU on both ends, kept as a property of the link
	// and re-applied after a restart; 0 goes back to the platform's value.
	MTU *int `json:"mtu,omitempty" example:"1400"`
	// Kind changes the link's kind, and with it the speed the link carries,
	// kept like its MTU; "" takes it away. Needs KubeNDT Meshnet.
	Kind *string `json:"kind,omitempty" example:"serial"`
}

type PodConfig struct {
	Pod     string        `json:"pod" example:"router1"`
	Actions []ActionEntry `json:"actions"`
}

// ActionEntry describes a single configuration action applied to a pod interface.
type ActionEntry struct {
	Type    string `json:"type" example:"ip"`
	Iface   string `json:"iface,omitempty" example:"eth1"`
	CIDR    string `json:"cidr,omitempty" example:"192.168.1.1/24"`
	Gateway string `json:"gateway,omitempty" example:"192.168.1.254"`
	DstCIDR string `json:"dst_cidr,omitempty" example:"10.0.0.0/8"`
	Device  string `json:"device,omitempty" example:"/dev/net/tun"`
	// MAC is the address set_mac gives an interface, or the one a static
	// neighbor (add_static_neighbor, keyed by iface and neighbor) resolves to.
	MAC string `json:"mac,omitempty" example:"02:00:00:00:01:01"`
	// Family picks IPv4 or IPv6 for an action that carries no address to
	// tell them apart (remove_default_route); 4 when empty.
	Family     string   `json:"family,omitempty" example:"6"`
	Bridge     string   `json:"bridge,omitempty" example:"br0"`
	Ifaces     []string `json:"ifaces,omitempty"`
	VLAN       int      `json:"vlan,omitempty" example:"10"`
	VLANs      []int    `json:"vlans,omitempty"`
	NativeVLAN int      `json:"native_vlan,omitempty" example:"99"`
	Mode       string   `json:"mode,omitempty" example:"rstp"`
	Controller string   `json:"controller,omitempty" example:"tcp:10.0.100.1:6653"`
	Protocols  string   `json:"protocols,omitempty" example:"OpenFlow13"`
	DatapathID string   `json:"datapath_id,omitempty" example:"0x1"`
	Flow       string   `json:"flow,omitempty" example:"priority=100,in_port=1,actions=drop"`
	// P4: a table, one of its actions, the match fields and the action's
	// parameters as simple_switch_CLI takes them, values separated by spaces.
	// Action is also a firewall rule's verdict or a chain's policy.
	Table  string `json:"table,omitempty" example:"MyIngress.ipv4_lpm"`
	Action string `json:"action,omitempty" example:"MyIngress.ipv4_forward"`
	Match  string `json:"match,omitempty" example:"10.0.2.2/32"`
	Params string `json:"params,omitempty" example:"08:00:00:00:02:22 2"`
	// File names a file of the namespace's file manager; the planner reads
	// it into FileContent when the action runs, so history keeps the name.
	File        string         `json:"file,omitempty" example:"faucet.yaml"`
	FileContent string         `json:"-"`
	Options     *ActionOptions `json:"options,omitempty"`
	// NAT
	ExternalPort int    `json:"externalPort,omitempty" example:"8080"`
	InternalIP   string `json:"internalIP,omitempty" example:"10.0.0.5"`
	InternalPort int    `json:"internalPort,omitempty" example:"80"`
	Protocol     string `json:"protocol,omitempty" example:"tcp"`

	// DNS
	DNSServer  string   `json:"dns_server,omitempty" example:"8.8.8.8"`
	DNSDomain  string   `json:"dns_domain,omitempty" example:"example.local"`
	DNSServers []string `json:"dns_servers,omitempty"`
	DNSSearch  []string `json:"dns_search,omitempty"`

	// TC / Qdisc
	TCParams *TCParamEntry `json:"tcparams,omitempty"`

	// OSPF
	OSPFArea string `json:"ospf_area,omitempty" example:"0"`
	RouterID string `json:"router_id,omitempty" example:"10.0.255.1"`
	// OSPF interface parameters. Priority 0 means never the DR, so a pointer
	// tells it apart from unset. Intervals are seconds.
	Cost     int  `json:"cost,omitempty" example:"100"`
	Priority *int `json:"priority,omitempty" example:"255"`
	// Group and Ports are a P4 multicast group and the ports it copies to.
	Group         int    `json:"group,omitempty" example:"1"`
	Ports         []int  `json:"ports,omitempty"`
	HelloInterval int    `json:"hello_interval,omitempty" example:"10"`
	DeadInterval  int    `json:"dead_interval,omitempty" example:"40"`
	NetworkType   string `json:"network_type,omitempty" example:"point-to-point"`
	// OSPF areas and authentication. AreaType is stub, totally-stub, nssa or
	// totally-nssa (the Cisco names; FRR says stub no-summary). AuthType is
	// plain (a key of up to 8 characters) or md5 (up to 16, with a key id).
	AreaType  string `json:"area_type,omitempty" example:"stub"`
	AuthType  string `json:"auth_type,omitempty" example:"md5"`
	AuthKey   string `json:"auth_key,omitempty" example:"s3cret"`
	AuthKeyID int    `json:"auth_key_id,omitempty" example:"1"`

	// RIP: the route source to redistribute and the protocol timers.
	Redistribute string     `json:"redistribute,omitempty" example:"connected"`
	Timers       *RIPTimers `json:"timers,omitempty"`
	// The metric redistributed routes get, 0 being a value for some
	// protocols, and OSPF's external type, 1 or 2.
	Metric     *int `json:"metric,omitempty" example:"20"`
	MetricType int  `json:"metric_type,omitempty" example:"1"`
	// Distance ranks a static route against the others to its prefix, the
	// lowest first: a backup route takes a higher one.
	Distance int `json:"distance,omitempty" example:"200"`

	// BGP: the local AS of bgp_set_router, a neighbour by address with its
	// AS, the interface or address the session binds to, and the TTL an
	// eBGP session may cross. Neighbor is also a static neighbour's address.
	AS           int    `json:"as,omitempty" example:"65001"`
	RemoteAS     int    `json:"remote_as,omitempty" example:"65002"`
	Neighbor     string `json:"neighbor,omitempty" example:"10.0.0.2"`
	UpdateSource string `json:"update_source,omitempty" example:"eth1"`
	Multihop     int    `json:"multihop,omitempty" example:"2"`
	// A neighbour's iBGP options and the password of its session.
	NextHopSelf          bool   `json:"next_hop_self,omitempty"`
	RouteReflectorClient bool   `json:"route_reflector_client,omitempty"`
	DefaultOriginate     bool   `json:"default_originate,omitempty"`
	Password             string `json:"password,omitempty" example:"s3cret"`
	// The timers of the BGP process, in seconds.
	Keepalive int `json:"keepalive,omitempty" example:"3"`
	Holdtime  int `json:"holdtime,omitempty" example:"9"`
	// What a neighbour's import or export policy sets on its routes. 0 is a
	// value for the preference and the MED, so pointers tell it from unset.
	// Prepend is the AS numbers put ahead of the path, the same one repeated
	// as a rule.
	LocalPreference *int  `json:"local_preference,omitempty" example:"200"`
	MED             *int  `json:"med,omitempty" example:"50"`
	Prepend         []int `json:"prepend,omitempty"`
	// The prefixes a policy lets through or stops, each with the more
	// specific ones inside it, and an aggregate announced alone.
	Permit      []string `json:"permit,omitempty"`
	Deny        []string `json:"deny,omitempty"`
	SummaryOnly bool     `json:"summary_only,omitempty"`

	// BFD: a session for a BGP neighbour or the gateway of a static route,
	// the profile its timers come from, and the values of a profile or of an
	// interface's timers, the intervals in milliseconds.
	BFD              bool   `json:"bfd,omitempty"`
	BFDProfile       string `json:"bfd_profile,omitempty" example:"fast"`
	TransmitInterval int    `json:"transmit_interval,omitempty" example:"100"`
	ReceiveInterval  int    `json:"receive_interval,omitempty" example:"100"`
	DetectMultiplier int    `json:"detect_multiplier,omitempty" example:"3"`

	// Router advertisements: the IPv6 prefixes an interface advertises, for
	// the hosts to make an address in each, the seconds between two
	// advertisements at most and the seconds those addresses last.
	Prefixes []string `json:"prefixes,omitempty"`
	Interval int      `json:"interval,omitempty" example:"10"`
	Lifetime int      `json:"lifetime,omitempty" example:"3600"`

	// VRRP: the group's number on its LAN, 1 to 255, and the addresses its
	// routers share. Priority and Interval are shared with OSPF and the
	// router advertisements. NoPreempt leaves the address with the router
	// that holds it when one of a higher priority comes back.
	VRID      int      `json:"vrid,omitempty" example:"10"`
	Addresses []string `json:"addresses,omitempty"`
	NoPreempt bool     `json:"no_preempt,omitempty"`

	// DHCP server: the addresses a pool hands out in the subnet CIDR names,
	// and the hosts that always get the same one. Gateway, DNSServers,
	// DNSDomain and Lifetime are shared with other actions.
	RangeStart   string            `json:"range_start,omitempty" example:"192.168.1.100"`
	RangeEnd     string            `json:"range_end,omitempty" example:"192.168.1.199"`
	StaticLeases []DHCPStaticLease `json:"static_leases,omitempty"`

	// The name a DNS record answers for, with Addresses, or the one a DHCP
	// client asks under.
	Hostname string `json:"hostname,omitempty" example:"printer.lan"`

	// IS-IS: the NET of the process and a level, which is the process type
	// (level-1, level-2, level-1-2), an interface's circuit type, or the
	// level routes are redistributed into (level-1 or level-2).
	NET   string `json:"net,omitempty" example:"49.0001.0000.0000.0001.00"`
	Level string `json:"level,omitempty" example:"level-2"`
	// The hellos an IS-IS interface lets pass before its neighbour is down,
	// next to hello_interval.
	HelloMultiplier int `json:"hello_multiplier,omitempty" example:"3"`

	// NAT64: the IPv6 prefix that stands for the IPv4 internet (the well
	// known 64:ff9b::/96 by default) and the IPv4 pool the translator maps
	// the IPv6 hosts onto.
	Prefix string `json:"prefix,omitempty" example:"64:ff9b::/96"`
	Pool   string `json:"pool,omitempty" example:"172.22.19.0/24"`

	// Firewall: a chain (forward, input or output), a rule by its number,
	// which is also its place in the chain, and what it matches. DstCIDR,
	// Protocol and Family are shared with the routes and NAT.
	Chain     string   `json:"chain,omitempty" example:"forward"`
	Rule      int      `json:"rule,omitempty" example:"10"`
	InIface   string   `json:"in_iface,omitempty" example:"eth1"`
	OutIface  string   `json:"out_iface,omitempty" example:"eth0"`
	SrcCIDR   string   `json:"src_cidr,omitempty" example:"192.168.1.0/24"`
	DstPort   int      `json:"dst_port,omitempty" example:"22"`
	ConnState []string `json:"state,omitempty"`

	// WireGuard: an interface's own key and port, and a peer by its public
	// key, with where it is, the addresses behind it, and whether those are
	// left out of the routing table. Iface, CIDR and Keepalive are shared.
	PrivateKey   string   `json:"private_key,omitempty" example:"OGGW7r4sQ0ZsYq0dHQmvV9kF1oB4yq1y2b6cQH0mXkE="`
	ListenPort   int      `json:"listen_port,omitempty" example:"51820"`
	PublicKey    string   `json:"public_key,omitempty" example:"Mz25PzvqLX5q+XEWpgveN3Hw9HL3blD9Vfcz8CdqA2I="`
	PresharedKey string   `json:"preshared_key,omitempty"`
	Endpoint     string   `json:"endpoint,omitempty" example:"198.51.100.2:51820"`
	AllowedIPs   []string `json:"allowed_ips,omitempty" example:"10.8.0.2/32"`
	Name         string   `json:"name,omitempty" example:"laptop"`
	NoRoute      bool     `json:"no_route,omitempty"`

	// Tunnels: the two addresses a tunnel runs between, this router's and
	// the other end's, the MTU of the interface and a VXLAN tunnel's number.
	// Iface and CIDR are shared.
	Local  string `json:"local,omitempty" example:"172.16.0.1"`
	Remote string `json:"remote,omitempty" example:"172.18.0.1"`
	MTU    int    `json:"mtu,omitempty" example:"1426"`
	VNI    int    `json:"vni,omitempty" example:"10"`

	// MPLS: the labels a route puts on what it carries, the outermost first,
	// the label an entry takes in and the one it hands it on with, none to
	// take it off. DstCIDR and Gateway are shared.
	Labels   []int `json:"labels,omitempty" example:"16005,16004"`
	Label    int   `json:"label,omitempty" example:"2003"`
	OutLabel int   `json:"out_label,omitempty" example:"2004"`

	// Segment routing: the block of labels a router keeps for it, 16000 to
	// 23999 when none is given, and the number its own address has in it.
	// CIDR is shared.
	FirstLabel int `json:"first_label,omitempty" example:"16000"`
	LastLabel  int `json:"last_label,omitempty" example:"23999"`
	Index      int `json:"index,omitempty" example:"1"`

	// Paths from a PCE: the address of the router that computes, a policy's
	// colour, and what its path keeps least, the links' own metric ("igp")
	// or their second one ("te"). Local, Endpoint, RouterID, Iface and Cost
	// are shared.
	PCE      string `json:"pce,omitempty" example:"10.0.255.6"`
	Color    int    `json:"color,omitempty" example:"10"`
	Minimize string `json:"minimize,omitempty" example:"te"`

	// Multicast: the rendezvous point of PIM and the groups it serves, all
	// of them when none is given, and the group a host joins.
	RP             string `json:"rp,omitempty" example:"10.0.0.2"`
	GroupRange     string `json:"group_range,omitempty" example:"224.0.0.0/4"`
	MulticastGroup string `json:"multicast_group,omitempty" example:"239.1.1.1"`

	// Custom, accepts a string ("sh -c" wrapper) or an array of args.
	// Only used when type == "custom". No driver label required on the pod.
	Command json.RawMessage `json:"command,omitempty" swaggertype:"string" example:"ip route show"`
	// Executor names where a custom command runs, kubectl (the pod's
	// container) by default. ssh_qemu is a shell in a VyOS guest, vyos_ssh_cli
	// an op-mode command there.
	Executor string `json:"executor,omitempty" example:"ssh_qemu"`
}

// DHCPStaticLease is a host a DHCP pool knows by its MAC: it gets Address
// every time and is named Hostname in the leases.
type DHCPStaticLease struct {
	Hostname string `json:"hostname" example:"printer"`
	MAC      string `json:"mac" example:"02:00:00:00:01:01"`
	Address  string `json:"address" example:"192.168.1.20"`
}

// RIPTimers are the update, timeout and garbage collection intervals of a
// RIP process, in seconds.
type RIPTimers struct {
	Update  int `json:"update" example:"30"`
	Timeout int `json:"timeout" example:"180"`
	Garbage int `json:"garbage" example:"120"`
}

type ActionOptions struct {
	// PersistHistory controls whether the action is persisted in driver history.
	PersistHistory *bool `json:"persist_history,omitempty" example:"false"`
	// CaptureOutput controls whether command output is returned in the response.
	CaptureOutput *bool `json:"capture_output,omitempty" example:"true"`
}

// TCParamEntry is the shaping request of add_qdisc. Values use tc units and
// are validated before anything runs: a value outside its range fails the
// action instead of being dropped. Times accept ms, us or s (a bare number is
// ms), percentages accept an optional "%", rates accept bit, kbit, mbit or
// gbit, sizes accept b, kb, mb, kbit or mbit. Zero impairments are omitted.
//
// With netem (the default) every field but burst and latency combines in one
// qdisc: delay, jitter, loss, duplicate, corrupt, reorder and a rate. tbf is
// kept for a plain token bucket and takes rate, burst and latency only.
type TCParamEntry struct {
	Qdisc string `json:"qdisc,omitempty" example:"netem"` // netem (default) or tbf
	// netem
	Delay            string `json:"delay,omitempty" example:"100ms"`           // 0 to 60000 ms
	Jitter           string `json:"jitter,omitempty" example:"10ms"`           // 0 to 10000 ms, needs a delay
	DelayCorrelation string `json:"delay_correlation,omitempty" example:"25%"` // needs a jitter
	// Distribution of the jitter: uniform (default), normal, pareto or
	// paretonormal. tc does not report it back, the history keeps it.
	Distribution       string       `json:"distribution,omitempty" example:"normal"`
	Loss               string       `json:"loss,omitempty" example:"1%"`
	LossCorrelation    string       `json:"loss_correlation,omitempty" example:"10%"`
	Gemodel            *GemodelSpec `json:"gemodel,omitempty"` // Gilbert-Elliott loss, instead of loss
	Duplicate          string       `json:"duplicate,omitempty" example:"0.5%"`
	Corrupt            string       `json:"corrupt,omitempty" example:"0.1%"`
	Reorder            string       `json:"reorder,omitempty" example:"25%"` // needs a delay
	ReorderCorrelation string       `json:"reorder_correlation,omitempty" example:"50%"`
	Limit              *int         `json:"limit,omitempty" example:"1000"` // queue length in packets, 1 to 1000000
	// Rate caps the bandwidth: netem's link rate emulation, or tbf's rate (required there).
	// A netem with a rate and no limit gets a queue sized to that rate, its delay and its slot.
	Rate string `json:"rate,omitempty" example:"10mbit"`
	// Slot releases what netem holds in bursts, as a radio or Wi-Fi MAC sends.
	Slot *SlotSpec `json:"slot,omitempty"`
	// tbf only
	Burst   string `json:"burst,omitempty" example:"32kbit"` // defaults to 32kbit
	Latency string `json:"latency,omitempty" example:"50ms"` // 1 to 5000 ms, defaults to 50ms
	// htb only. Rate is the link rate the classes share, each class gets a
	// guaranteed rate, a ceil, a priority, the matches that send traffic to
	// it and a leaf queue. Exactly one class is the default for the rest.
	Classes []TCClassEntry `json:"classes,omitempty"`
}

// TCClassEntry is one htb class of a shaping request.
type TCClassEntry struct {
	Name string `json:"name,omitempty" example:"voice"`
	Rate string `json:"rate" example:"2mbit"`            // guaranteed, at most the link rate
	Ceil string `json:"ceil,omitempty" example:"10mbit"` // what it may borrow up to, defaults to the link rate
	Prio *int   `json:"prio,omitempty" example:"0"`      // 0 to 7, lower is served first
	// Match lists the flower rules that send traffic here. A class without
	// matches must be the default.
	Match   []TCMatch `json:"match,omitempty"`
	Default bool      `json:"default,omitempty" example:"false"`
	// Queue is the leaf: pfifo (default), fq_codel, sfq, or netem with Shaping.
	Queue string `json:"queue,omitempty" example:"fq_codel"`
	Limit *int   `json:"limit,omitempty" example:"100"` // pfifo length in packets, defaults to 1000
	// Shaping makes the leaf a netem with the composite impairments. Its rate
	// field is not used, the class rate and ceil cap the class.
	Shaping *TCParamEntry `json:"shaping,omitempty"`
}

// TCMatch is one flower rule. Ports need proto tcp or udp, dscp is the
// 6-bit codepoint, vlan matches tagged frames by id.
type TCMatch struct {
	Proto   string `json:"proto,omitempty" example:"tcp"` // tcp, udp or icmp
	Src     string `json:"src,omitempty" example:"192.168.1.0/24"`
	Dst     string `json:"dst,omitempty" example:"10.0.0.5"`
	SrcPort *int   `json:"srcPort,omitempty" example:"5201"`
	DstPort *int   `json:"dstPort,omitempty" example:"80"`
	DSCP    *int   `json:"dscp,omitempty" example:"46"`
	VLAN    *int   `json:"vlan,omitempty" example:"10"`
}

// SlotSpec is netem's slot: packets wait for the next slot, which opens
// between min_delay and max_delay after the one before (max_delay defaults to
// min_delay), and each slot lets out at most packets and bytes, any number
// when left out.
type SlotSpec struct {
	MinDelay string `json:"min_delay" example:"5ms"`
	MaxDelay string `json:"max_delay,omitempty" example:"10ms"`
	Packets  *int   `json:"packets,omitempty" example:"64"`
	Bytes    *int   `json:"bytes,omitempty" example:"100000"`
}

// GemodelSpec is netem's Gilbert-Elliott loss model: p is the probability of
// entering the bad state, r of leaving it, 1-h the loss probability in the
// bad state (100% by default) and 1-k in the good state (0% by default).
// Average loss is p / (p + r) with the defaults.
type GemodelSpec struct {
	P string `json:"p" example:"1%"`
	R string `json:"r,omitempty" example:"10%"`
	H string `json:"1-h,omitempty" example:"100%"`
	K string `json:"1-k,omitempty" example:"0%"`
}
