package actions

import (
	"fmt"
	"net"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"kubendt/executor"
	"kubendt/types"
)

// Kind is what a parameter holds. It drives validation and tells the UI
// what to offer: an interface picker, an address field, a port.
type Kind string

const (
	KindIface         Kind = "iface"
	KindIfaceList     Kind = "iface_list"
	KindCIDR          Kind = "cidr" // an address with a prefix length, or a bare address
	KindIP            Kind = "ip"
	KindPort          Kind = "port"
	KindText          Kind = "text"
	KindObject        Kind = "object"   // a nested spec the action validates itself
	KindCommand       Kind = "command"  // a string or an argv array
	KindExecutor      Kind = "executor" // the name of a registered executor
	KindAddressFamily Kind = "family"   // "4" or "6"
	KindNumber        Kind = "number"   // a non-negative integer, the action checks its range
	KindIPList        Kind = "ip_list"
	KindDomainList    Kind = "domain_list" // DNS names, letters, digits, dots and hyphens
	KindNumberList    Kind = "number_list" // non-negative integers, the action checks their range
	KindFile          Kind = "file"        // a file of the namespace's file manager, its content reaches the action in FileContent
	KindMAC           Kind = "mac"         // a 48-bit MAC address
	KindWordList      Kind = "word_list"   // words from a set the action checks, a connection state for one
	KindBool          Kind = "bool"        // a switch, off when absent
	KindPrefixList    Kind = "prefix_list" // network prefixes, 10.1.0.0/16 and not an address inside it
)

// Param is one field of ActionEntry an action reads, by its JSON name.
type Param struct {
	Name     string
	Kind     Kind
	Required bool
}

// Optional returns the same param without the required flag.
func (p Param) Optional() Param {
	p.Required = false
	return p
}

// P builds a param list.
func P(params ...Param) []Param { return params }

// The fields of ActionEntry, by the JSON name the API takes.
var (
	Iface          = Param{Name: "iface", Kind: KindIface, Required: true}
	Ifaces         = Param{Name: "ifaces", Kind: KindIfaceList, Required: true}
	CIDR           = Param{Name: "cidr", Kind: KindCIDR, Required: true}
	Gateway        = Param{Name: "gateway", Kind: KindIP, Required: true}
	DstCIDR        = Param{Name: "dst_cidr", Kind: KindCIDR, Required: true}
	Device         = Param{Name: "device", Kind: KindIface, Required: true}
	Bridge         = Param{Name: "bridge", Kind: KindText, Required: true}
	ExternalPort   = Param{Name: "externalPort", Kind: KindPort, Required: true}
	InternalIP     = Param{Name: "internalIP", Kind: KindIP, Required: true}
	InternalPort   = Param{Name: "internalPort", Kind: KindPort, Required: true}
	Protocol       = Param{Name: "protocol", Kind: KindText, Required: true}
	DNSServer      = Param{Name: "dns_server", Kind: KindIP, Required: true}
	DNSDomain      = Param{Name: "dns_domain", Kind: KindText, Required: true}
	DNSServers     = Param{Name: "dns_servers", Kind: KindIPList, Required: true}
	DNSSearch      = Param{Name: "dns_search", Kind: KindDomainList, Required: false}
	TCParams       = Param{Name: "tcparams", Kind: KindObject, Required: true}
	OSPFArea       = Param{Name: "ospf_area", Kind: KindText, Required: true}
	RouterID       = Param{Name: "router_id", Kind: KindIP, Required: true}
	Command        = Param{Name: "command", Kind: KindCommand, Required: true}
	Executor       = Param{Name: "executor", Kind: KindExecutor, Required: false}
	AddressFamily  = Param{Name: "family", Kind: KindAddressFamily, Required: false}
	Redistribute   = Param{Name: "redistribute", Kind: KindText, Required: true}
	Timers         = Param{Name: "timers", Kind: KindObject, Required: true}
	Cost           = Param{Name: "cost", Kind: KindNumber, Required: true}
	Priority       = Param{Name: "priority", Kind: KindNumber, Required: true}
	HelloInterval  = Param{Name: "hello_interval", Kind: KindNumber, Required: true}
	DeadInterval   = Param{Name: "dead_interval", Kind: KindNumber, Required: true}
	NetworkType    = Param{Name: "network_type", Kind: KindText, Required: true}
	AreaType       = Param{Name: "area_type", Kind: KindText, Required: true}
	AuthType       = Param{Name: "auth_type", Kind: KindText, Required: true}
	AuthKey        = Param{Name: "auth_key", Kind: KindText, Required: true}
	AuthKeyID      = Param{Name: "auth_key_id", Kind: KindNumber, Required: false}
	AS             = Param{Name: "as", Kind: KindNumber, Required: true}
	RemoteAS       = Param{Name: "remote_as", Kind: KindNumber, Required: true}
	Neighbor       = Param{Name: "neighbor", Kind: KindIP, Required: true}
	MAC            = Param{Name: "mac", Kind: KindMAC, Required: true}
	Group          = Param{Name: "group", Kind: KindNumber, Required: true}
	Ports          = Param{Name: "ports", Kind: KindNumberList, Required: true}
	UpdateSource   = Param{Name: "update_source", Kind: KindText, Required: false}
	Multihop       = Param{Name: "multihop", Kind: KindNumber, Required: false}
	NET            = Param{Name: "net", Kind: KindText, Required: true}
	Level          = Param{Name: "level", Kind: KindText, Required: false}
	Prefix         = Param{Name: "prefix", Kind: KindCIDR, Required: false}
	Pool           = Param{Name: "pool", Kind: KindCIDR, Required: true}
	VLAN           = Param{Name: "vlan", Kind: KindNumber, Required: true}
	VLANs          = Param{Name: "vlans", Kind: KindNumberList, Required: true}
	NativeVLAN     = Param{Name: "native_vlan", Kind: KindNumber, Required: false}
	Mode           = Param{Name: "mode", Kind: KindText, Required: false}
	FailMode       = Param{Name: "mode", Kind: KindText, Required: true}
	Controller     = Param{Name: "controller", Kind: KindText, Required: true}
	Protocols      = Param{Name: "protocols", Kind: KindText, Required: false}
	Flow           = Param{Name: "flow", Kind: KindText, Required: true}
	ConfigFile     = Param{Name: "file", Kind: KindFile, Required: true}
	DatapathID     = Param{Name: "datapath_id", Kind: KindText, Required: true}
	Table          = Param{Name: "table", Kind: KindText, Required: true}
	P4Action       = Param{Name: "action", Kind: KindText, Required: true}
	Match          = Param{Name: "match", Kind: KindText, Required: true}
	ActionParams   = Param{Name: "params", Kind: KindText, Required: false}
	Chain          = Param{Name: "chain", Kind: KindText, Required: true}
	RuleNumber     = Param{Name: "rule", Kind: KindNumber, Required: true}
	Verdict        = Param{Name: "action", Kind: KindText, Required: true}
	InIface        = Param{Name: "in_iface", Kind: KindIface, Required: false}
	OutIface       = Param{Name: "out_iface", Kind: KindIface, Required: false}
	SrcCIDR        = Param{Name: "src_cidr", Kind: KindCIDR, Required: false}
	DstPort        = Param{Name: "dst_port", Kind: KindPort, Required: false}
	ConnState      = Param{Name: "state", Kind: KindWordList, Required: false}
	HelloMult      = Param{Name: "hello_multiplier", Kind: KindNumber, Required: true}
	Keepalive      = Param{Name: "keepalive", Kind: KindNumber, Required: true}
	Holdtime       = Param{Name: "holdtime", Kind: KindNumber, Required: true}
	LocalPref      = Param{Name: "local_preference", Kind: KindNumber, Required: false}
	MED            = Param{Name: "med", Kind: KindNumber, Required: false}
	Prepend        = Param{Name: "prepend", Kind: KindNumberList, Required: false}
	NextHopSelf    = Param{Name: "next_hop_self", Kind: KindBool, Required: false}
	RRClient       = Param{Name: "route_reflector_client", Kind: KindBool, Required: false}
	DefaultOrig    = Param{Name: "default_originate", Kind: KindBool, Required: false}
	Password       = Param{Name: "password", Kind: KindText, Required: false}
	Permit         = Param{Name: "permit", Kind: KindPrefixList, Required: false}
	Deny           = Param{Name: "deny", Kind: KindPrefixList, Required: false}
	SummaryOnly    = Param{Name: "summary_only", Kind: KindBool, Required: false}
	Metric         = Param{Name: "metric", Kind: KindNumber, Required: false}
	MetricType     = Param{Name: "metric_type", Kind: KindNumber, Required: false}
	Distance       = Param{Name: "distance", Kind: KindNumber, Required: false}
	BFD            = Param{Name: "bfd", Kind: KindBool, Required: false}
	BFDProfile     = Param{Name: "bfd_profile", Kind: KindText, Required: true}
	TransmitIval   = Param{Name: "transmit_interval", Kind: KindNumber, Required: false}
	ReceiveIval    = Param{Name: "receive_interval", Kind: KindNumber, Required: false}
	DetectMult     = Param{Name: "detect_multiplier", Kind: KindNumber, Required: false}
	Prefixes       = Param{Name: "prefixes", Kind: KindPrefixList, Required: false}
	Interval       = Param{Name: "interval", Kind: KindNumber, Required: false}
	Lifetime       = Param{Name: "lifetime", Kind: KindNumber, Required: false}
	VRID           = Param{Name: "vrid", Kind: KindNumber, Required: true}
	Addresses      = Param{Name: "addresses", Kind: KindIPList, Required: true}
	NoPreempt      = Param{Name: "no_preempt", Kind: KindBool, Required: false}
	RangeStart     = Param{Name: "range_start", Kind: KindIP, Required: false}
	RangeEnd       = Param{Name: "range_end", Kind: KindIP, Required: false}
	StaticLeases   = Param{Name: "static_leases", Kind: KindObject, Required: false}
	Hostname       = Param{Name: "hostname", Kind: KindText, Required: true}
	PrivateKey     = Param{Name: "private_key", Kind: KindText, Required: false}
	PublicKey      = Param{Name: "public_key", Kind: KindText, Required: true}
	PresharedKey   = Param{Name: "preshared_key", Kind: KindText, Required: false}
	ListenPort     = Param{Name: "listen_port", Kind: KindPort, Required: false}
	Endpoint       = Param{Name: "endpoint", Kind: KindText, Required: false}
	AllowedIPs     = Param{Name: "allowed_ips", Kind: KindPrefixList, Required: true}
	PeerName       = Param{Name: "name", Kind: KindText, Required: false}
	NoRoute        = Param{Name: "no_route", Kind: KindBool, Required: false}
	Local          = Param{Name: "local", Kind: KindIP, Required: true}
	Remote         = Param{Name: "remote", Kind: KindIP, Required: true}
	MTU            = Param{Name: "mtu", Kind: KindNumber, Required: false}
	VNI            = Param{Name: "vni", Kind: KindNumber, Required: true}
	RP             = Param{Name: "rp", Kind: KindIP, Required: true}
	GroupRange     = Param{Name: "group_range", Kind: KindCIDR, Required: false}
	MulticastGroup = Param{Name: "multicast_group", Kind: KindIP, Required: true}
	Labels         = Param{Name: "labels", Kind: KindNumberList, Required: false}
	Label          = Param{Name: "label", Kind: KindNumber, Required: true}
	OutLabel       = Param{Name: "out_label", Kind: KindNumber, Required: false}
	FirstLabel     = Param{Name: "first_label", Kind: KindNumber, Required: false}
	LastLabel      = Param{Name: "last_label", Kind: KindNumber, Required: false}
	Index          = Param{Name: "index", Kind: KindNumber, Required: true}
	PCE            = Param{Name: "pce", Kind: KindIP, Required: true}
	Color          = Param{Name: "color", Kind: KindNumber, Required: true}
	Minimize       = Param{Name: "minimize", Kind: KindText, Required: false}
	FarEdge        = Param{Name: "endpoint", Kind: KindIP, Required: true}
)

// ProtectedInterface is the pod's cluster interface. An action on it would
// cut the pod off, so only the actions that say so may name it.
const ProtectedInterface = "eth0"

// fieldIndex maps every JSON name of ActionEntry to its field, built once so
// a param is read by the name the API uses and never by a second copy.
var fieldIndex = func() map[string][]int {
	out := map[string][]int{}
	t := reflect.TypeOf(types.ActionEntry{})
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		out[name] = f.Index
	}
	return out
}()

func hasField(name string) bool {
	_, ok := fieldIndex[name]
	return ok
}

// fieldValue returns a param's value and whether the request set it: a
// non-empty string or slice, a non-zero number, a non-nil pointer.
func fieldValue(a types.ActionEntry, name string) (reflect.Value, bool) {
	v := reflect.ValueOf(a).FieldByIndex(fieldIndex[name])
	switch v.Kind() {
	case reflect.String:
		return v, v.String() != ""
	case reflect.Int:
		return v, v.Int() != 0
	case reflect.Slice:
		return v, v.Len() > 0
	case reflect.Pointer:
		return v, !v.IsNil()
	default:
		return v, !v.IsZero()
	}
}

// Validate checks a request against the declared params before anything
// runs: required fields present, each value of its kind, and no interface
// param naming eth0 unless the action may. The error names the field.
func (d *Descriptor) Validate(a types.ActionEntry) error {
	for _, p := range d.Params {
		v, present := fieldValue(a, p.Name)
		if !present {
			if p.Required {
				return fmt.Errorf("%s: missing required field %q", d.Type, p.Name)
			}
			continue
		}
		if err := checkKind(p.Kind, v); err != nil {
			return fmt.Errorf("%s: field %q %w", d.Type, p.Name, err)
		}
		if d.AllowProtectedIface {
			continue
		}
		for _, name := range ifaceNames(p.Kind, v) {
			if name == ProtectedInterface {
				return fmt.Errorf("action %q is not allowed on protected interface %s (only %s)", d.Type, ProtectedInterface, strings.Join(allowedOnProtected(), ", "))
			}
		}
	}
	return nil
}

var wordRe = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

var domainRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

func checkKind(k Kind, v reflect.Value) error {
	switch k {
	case KindIface:
		return types.ValidateLinuxInterfaceName(v.String())
	case KindIfaceList:
		for i := 0; i < v.Len(); i++ {
			if err := types.ValidateLinuxInterfaceName(v.Index(i).String()); err != nil {
				return err
			}
		}
	case KindCIDR:
		s := v.String()
		if _, _, err := net.ParseCIDR(s); err != nil && net.ParseIP(s) == nil {
			return fmt.Errorf("must be an address with a prefix length, got %q", s)
		}
	case KindIP:
		if net.ParseIP(v.String()) == nil {
			return fmt.Errorf("must be an IP address, got %q", v.String())
		}
	case KindIPList:
		for i := 0; i < v.Len(); i++ {
			if net.ParseIP(v.Index(i).String()) == nil {
				return fmt.Errorf("must be IP addresses, got %q", v.Index(i).String())
			}
		}
	case KindPrefixList:
		for i := 0; i < v.Len(); i++ {
			s := v.Index(i).String()
			if _, n, err := net.ParseCIDR(s); err != nil || n.String() != s {
				return fmt.Errorf("must be network prefixes like 10.1.0.0/16, got %q", s)
			}
		}
	case KindDomainList:
		for i := 0; i < v.Len(); i++ {
			if !domainRe.MatchString(v.Index(i).String()) {
				return fmt.Errorf("must be DNS names, got %q", v.Index(i).String())
			}
		}
	case KindWordList:
		for i := 0; i < v.Len(); i++ {
			if !wordRe.MatchString(v.Index(i).String()) {
				return fmt.Errorf("must be words of letters, digits and hyphens, got %q", v.Index(i).String())
			}
		}
	case KindPort:
		if n := v.Int(); n < 1 || n > 65535 {
			return fmt.Errorf("must be a port between 1 and 65535, got %d", n)
		}
	case KindExecutor:
		if _, err := executor.Get(v.String()); err != nil {
			return fmt.Errorf("must name a registered executor, got %q", v.String())
		}
	case KindAddressFamily:
		if s := v.String(); s != "4" && s != "6" {
			return fmt.Errorf("must be 4 or 6, got %q", s)
		}
	case KindNumber:
		n := v
		if n.Kind() == reflect.Pointer {
			n = n.Elem()
		}
		if n.Int() < 0 {
			return fmt.Errorf("must not be negative, got %d", n.Int())
		}
	case KindNumberList:
		for i := 0; i < v.Len(); i++ {
			if n := v.Index(i).Int(); n < 0 {
				return fmt.Errorf("must not hold negative numbers, got %d", n)
			}
		}
	case KindMAC:
		if hw, err := net.ParseMAC(v.String()); err != nil || len(hw) != 6 {
			return fmt.Errorf("must be a MAC address, got %q", v.String())
		}
	case KindFile:
		s := v.String()
		if strings.HasPrefix(s, "/") || strings.Contains(s, "..") || strings.ContainsAny(s, "\n\r\x00") {
			return fmt.Errorf("must name a file of the namespace's file manager, got %q", s)
		}
	}
	return nil
}

// FileParam is the file parameter of the action, if it takes one: the
// planner reads that file before the action runs.
func (d *Descriptor) FileParam() (Param, bool) {
	for _, p := range d.Params {
		if p.Kind == KindFile {
			return p, true
		}
	}
	return Param{}, false
}

// MapInterfaces returns the action with every interface param passed through
// f, for drivers whose dataplane names interfaces differently from the pod.
// The request itself is left untouched.
func (d *Descriptor) MapInterfaces(a types.ActionEntry, f func(string) (string, error)) (types.ActionEntry, error) {
	v := reflect.ValueOf(&a).Elem()
	for _, p := range d.Params {
		field := v.FieldByIndex(fieldIndex[p.Name])
		switch p.Kind {
		case KindIface:
			if field.String() == "" {
				continue
			}
			mapped, err := f(field.String())
			if err != nil {
				return a, err
			}
			field.SetString(mapped)
		case KindIfaceList:
			copied := reflect.MakeSlice(field.Type(), field.Len(), field.Len())
			reflect.Copy(copied, field)
			for i := 0; i < copied.Len(); i++ {
				mapped, err := f(copied.Index(i).String())
				if err != nil {
					return a, err
				}
				copied.Index(i).SetString(mapped)
			}
			field.Set(copied)
		}
	}
	return a, nil
}

func ifaceNames(k Kind, v reflect.Value) []string {
	switch k {
	case KindIface:
		return []string{v.String()}
	case KindIfaceList:
		out := make([]string, v.Len())
		for i := range out {
			out[i] = v.Index(i).String()
		}
		return out
	}
	return nil
}

// allowedOnProtected lists the actions that may name eth0, for the message.
func allowedOnProtected() []string {
	mu.RLock()
	defer mu.RUnlock()
	var out []string
	for t, d := range byType {
		if d.AllowProtectedIface {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}
