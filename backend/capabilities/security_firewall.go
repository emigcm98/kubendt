package capabilities

import (
	"fmt"
	"slices"

	"kubendt/actions"
	"kubendt/types"
)

// FirewallRule is one filter rule in words every driver renders its own way:
// the chain, verdict, protocol and states as the action takes them.
type FirewallRule struct {
	V6          bool
	Chain       string // forward, input or output
	Number      int    // its place in the chain, lowest first
	Action      string // accept, drop or reject
	InIface     string
	OutIface    string
	Source      string
	Destination string
	Protocol    string // tcp, udp or icmp, empty for any
	DstPort     int
	States      []string // new, established, related, invalid
}

// FirewallCapable filters what a node forwards, receives and sends, by
// numbered rules per chain and family and a policy per chain.
type FirewallCapable interface {
	AddFirewallRule(r FirewallRule) [][]string
	RemoveFirewallRule(v6 bool, chain string, number int) [][]string
	SetFirewallPolicy(v6 bool, chain, policy string) [][]string
}

const maxFirewallRule = 9999

var (
	firewallChains   = []string{"forward", "input", "output"}
	firewallVerdicts = []string{"accept", "drop", "reject"}
	firewallStates   = []string{"new", "established", "related", "invalid"}
	firewallProtos   = []string{"tcp", "udp", "icmp"}
)

// firewallV6 is the family of a firewall action: its family param, else
// the one of its addresses, 4 when it names none. An address of the other
// family than the one asked for is refused.
func firewallV6(a types.ActionEntry) (bool, error) {
	v6 := a.Family == "6"
	if a.Family == "" {
		v6 = IsIPv6(a.SrcCIDR) || IsIPv6(a.DstCIDR)
	}
	for _, addr := range []string{a.SrcCIDR, a.DstCIDR} {
		if addr != "" && IsIPv6(addr) != v6 {
			return false, fmt.Errorf("%s is not of the rule's family", addr)
		}
	}
	return v6, nil
}

// A rule's chain and its number in it.
var (
	firewallChain  = actions.Chain.OneOf(firewallChains...)
	firewallNumber = actions.RuleNumber.Between(1, maxFirewallRule)
)

// firewallRuleOf checks an add request and turns it into a rule.
func firewallRuleOf(a types.ActionEntry) (FirewallRule, error) {
	v6, err := firewallV6(a)
	if err != nil {
		return FirewallRule{}, err
	}
	if a.DstPort != 0 && a.Protocol != "tcp" && a.Protocol != "udp" {
		return FirewallRule{}, fmt.Errorf("dst_port needs protocol tcp or udp")
	}
	// Nothing comes in on the way out, nor leaves on the way in.
	if a.InIface != "" && a.Chain == "output" {
		return FirewallRule{}, fmt.Errorf("in_iface does not apply to the output chain")
	}
	if a.OutIface != "" && a.Chain == "input" {
		return FirewallRule{}, fmt.Errorf("out_iface does not apply to the input chain")
	}
	var states []string
	for _, s := range a.ConnState {
		if !slices.Contains(states, s) {
			states = append(states, s)
		}
	}
	return FirewallRule{
		V6: v6, Chain: a.Chain, Number: a.Rule, Action: a.Action,
		InIface: a.InIface, OutIface: a.OutIface, Source: a.SrcCIDR, Destination: a.DstCIDR,
		Protocol: a.Protocol, DstPort: a.DstPort, States: states,
	}, nil
}

func familyWord(v6 bool) string {
	if v6 {
		return "6"
	}
	return "4"
}

// A rule is one per family, chain and number, a policy one per family and
// chain. A family the action leaves to its addresses keys as 4 when they do
// not say, so an add and its remove meet.
func keyFirewallRule(a types.ActionEntry) string {
	v6, _ := firewallV6(a)
	return familyWord(v6) + " " + a.Chain + " " + itoa(a.Rule)
}

func keyFirewallChain(a types.ActionEntry) string {
	v6, _ := firewallV6(a)
	return familyWord(v6) + " " + a.Chain
}

// A rule may name eth0: an edge filters what comes in from its uplink, and
// nothing KubeNDT does to a node rides that interface.
func init() {
	rule := actions.P(firewallChain, firewallNumber, actions.Verdict.OneOf(firewallVerdicts...), actions.AddressFamily, actions.InIface, actions.OutIface,
		actions.SrcCIDR, actions.DstCIDR.Optional(), actions.Protocol.Optional().OneOf(firewallProtos...), actions.DstPort, actions.ConnState.OneOf(firewallStates...))
	actions.Register[FirewallCapable](
		actions.Capability{ID: "FirewallCapable", Family: actions.FamilySecurity, Label: "Firewall", Description: "Numbered filter rules per chain (forward, input, output) and a policy per chain, stateful or not, IPv4 and IPv6."},
		actions.Action[FirewallCapable]{Type: "firewall_add_rule", Label: "Add firewall rule", Params: rule, AllowProtectedIface: true, State: "firewall_rule", Key: keyFirewallRule,
			Run: func(c FirewallCapable, a types.ActionEntry) ([][]string, error) {
				r, err := firewallRuleOf(a)
				if err != nil {
					return nil, err
				}
				return c.AddFirewallRule(r), nil
			}},
		actions.Action[FirewallCapable]{Type: "firewall_remove_rule", Label: "Remove firewall rule", Params: actions.P(firewallChain, firewallNumber, actions.AddressFamily), State: "firewall_rule", Key: keyFirewallRule, Clears: true,
			Run: func(c FirewallCapable, a types.ActionEntry) ([][]string, error) {
				v6, err := firewallV6(a)
				if err != nil {
					return nil, err
				}
				return c.RemoveFirewallRule(v6, a.Chain, a.Rule), nil
			}},
		actions.Action[FirewallCapable]{Type: "firewall_set_policy", Label: "Set chain policy", Params: actions.P(firewallChain, actions.Verdict.OneOf("accept", "drop"), actions.AddressFamily), State: "firewall_policy", Key: keyFirewallChain,
			Run: func(c FirewallCapable, a types.ActionEntry) ([][]string, error) {
				v6, err := firewallV6(a)
				if err != nil {
					return nil, err
				}
				return c.SetFirewallPolicy(v6, a.Chain, a.Action), nil
			}},
	)
}
