package capabilities

import (
	"fmt"
	"strconv"
	"strings"
)

// FirewallBase is the Linux firewall: iptables rules in the pod's netns,
// run from the toolbox when the image has no iptables. A rule carries its
// number in a comment, which is how it is found again and where it goes.
type FirewallBase struct{}

func iptablesChain(chain string) string { return strings.ToUpper(chain) }

// The comment that names a rule's number, and the awk programs over
// `iptables -S <chain>` that give the rule's place in it, and the place of
// the first rule with a higher number. Only -A lines count, as positions do.
func ruleComment(number int) string { return "kubendt-" + strconv.Itoa(number) }

func ruleIndexScript(tool, chain string, number int) string {
	return fmt.Sprintf(`%s -S %s | awk '/^-A /{i++; for(f=1;f<NF;f++) if($f=="--comment"&&$(f+1)=="%s"){print i; exit}}'`,
		tool, chain, ruleComment(number))
}

func ruleAfterScript(tool, chain string, number int) string {
	return fmt.Sprintf(`%s -S %s | awk '/^-A /{i++; for(f=1;f<NF;f++) if($f=="--comment"&&$(f+1)~/^kubendt-[0-9]+$/&&substr($(f+1),9)+0>%d){print i; exit}}'`,
		tool, chain, number)
}

// Kubernetes workers load br_netfilter, so the frames a node bridges would
// cross its FORWARD chain, which a Linux box without that module does not
// do. A node with a firewall turns it off in its netns where it may.
const bridgeNetfilterOff = `for f in iptables ip6tables; do p=/proc/sys/net/bridge/bridge-nf-call-$f; if [ -w $p ]; then echo 0 > $p || :; fi; done`

// An interface name may hold any character but whitespace, ':' and '/', so
// it is quoted for the script; the other values are checked to be safe.
func shellWord(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func iptablesRuleSpec(r FirewallRule) []string {
	var s []string
	if r.InIface != "" {
		s = append(s, "-i", shellWord(r.InIface))
	}
	if r.OutIface != "" {
		s = append(s, "-o", shellWord(r.OutIface))
	}
	if r.Source != "" {
		s = append(s, "-s", r.Source)
	}
	if r.Destination != "" {
		s = append(s, "-d", r.Destination)
	}
	if p := r.Protocol; p != "" {
		if p == "icmp" && r.V6 {
			p = "ipv6-icmp"
		}
		s = append(s, "-p", p)
	}
	if r.DstPort != 0 {
		s = append(s, "--dport", strconv.Itoa(r.DstPort))
	}
	if len(r.States) > 0 {
		s = append(s, "-m", "conntrack", "--ctstate", strings.ToUpper(strings.Join(r.States, ",")))
	}
	return append(s, "-m", "comment", "--comment", ruleComment(r.Number), "-j", strings.ToUpper(r.Action))
}

// AddFirewallRule replaces the rule of the same number in place, or inserts
// it before the first one numbered higher, or appends it. A rule written by
// other means stays where it is.
func (FirewallBase) AddFirewallRule(r FirewallRule) [][]string {
	t, c := natTool(r.V6), iptablesChain(r.Chain)
	script := fmt.Sprintf(`%s; set -- %s; i=$(%s); if [ -n "$i" ]; then %s -R %s "$i" "$@"; else p=$(%s); if [ -n "$p" ]; then %s -I %s "$p" "$@"; else %s -A %s "$@"; fi; fi`,
		bridgeNetfilterOff, strings.Join(iptablesRuleSpec(r), " "), ruleIndexScript(t, c, r.Number), t, c,
		ruleAfterScript(t, c, r.Number), t, c, t, c)
	return [][]string{{"sh", "-c", script}}
}

func (FirewallBase) RemoveFirewallRule(v6 bool, chain string, number int) [][]string {
	t, c := natTool(v6), iptablesChain(chain)
	return [][]string{{"sh", "-c", fmt.Sprintf(`while i=$(%s); [ -n "$i" ]; do %s -D %s "$i" || exit 1; done`, ruleIndexScript(t, c, number), t, c)}}
}

func (FirewallBase) SetFirewallPolicy(v6 bool, chain, policy string) [][]string {
	return [][]string{{"sh", "-c", fmt.Sprintf("%s; %s -P %s %s", bridgeNetfilterOff, natTool(v6), iptablesChain(chain), strings.ToUpper(policy))}}
}

// parseFirewallRules reads `iptables -v -S` of the filter table: a policy
// row per built-in chain and a row per rule, the number from its comment,
// what it matches, its verdict and its counters (`-c packets bytes`).
func parseFirewallRules(text, family string) Rows {
	var rows Rows
	for _, line := range strings.Split(text, "\n") {
		tokens := strings.Fields(line)
		if len(tokens) < 3 || (tokens[0] != "-P" && tokens[0] != "-A") {
			continue
		}
		chain := tokens[1]
		if c := strings.ToLower(chain); c == "input" || c == "forward" || c == "output" {
			chain = c
		}
		row := map[string]string{"family": family, "chain": chain, "rule": "", "match": "", "action": "", "packets": "", "bytes": ""}
		if tokens[0] == "-P" {
			row["rule"] = "policy"
			row["action"] = strings.ToLower(tokens[2])
			if len(tokens) >= 6 && tokens[3] == "-c" {
				row["packets"], row["bytes"] = tokens[4], tokens[5]
			}
			rows = append(rows, row)
			continue
		}
		var match, target []string
		for i := 2; i < len(tokens); i++ {
			switch {
			case tokens[i] == "-c" && i+2 < len(tokens):
				row["packets"], row["bytes"] = tokens[i+1], tokens[i+2]
				i += 2
			case tokens[i] == "-m" && i+3 < len(tokens) && tokens[i+1] == "comment" && tokens[i+2] == "--comment" && strings.HasPrefix(tokens[i+3], "kubendt-"):
				row["rule"] = strings.TrimPrefix(tokens[i+3], "kubendt-")
				i += 3
			case tokens[i] == "-j" && i+1 < len(tokens):
				target = tokens[i+1:]
				i = len(tokens)
			default:
				match = append(match, tokens[i])
			}
		}
		if len(target) > 0 {
			switch target[0] {
			case "ACCEPT", "DROP", "REJECT":
				target[0] = strings.ToLower(target[0])
			}
		}
		row["match"] = strings.Join(match, " ")
		row["action"] = strings.Join(target, " ")
		rows = append(rows, row)
	}
	return rows
}

func linuxFirewallRules(read linuxReader) (Rows, error) {
	v4, err := read([]string{"iptables", "-v", "-S"})
	if err != nil {
		return nil, err
	}
	v6, err := read([]string{"ip6tables", "-v", "-S"})
	if err != nil {
		return nil, err
	}
	return append(parseFirewallRules(string(v4), "4"), parseFirewallRules(string(v6), "6")...), nil
}

func (FirewallBase) FirewallRules(namespace, pod string) (Rows, error) {
	return linuxFirewallRules(netnsReader(namespace, pod))
}
