package openwrt

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/executor"
)

// The firewall rules of an OpenWrt router are rules of its own firewall,
// fw4, which is nftables: they sit at the head of its forward, input and
// output chains, ahead of what it lets through by itself (the flows it
// knows, its zones), so a numbered rule is the first to see a packet, as on
// the Linux router. fw4 writes its whole ruleset on every reload, so the
// rules are kept in files it includes, one per chain, and each counts into
// a counter of its own, which a reload does not empty.

var _ capabilities.FirewallCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.FirewallRuleInspector = (*OpenWrtRouterDriver)(nil)

// uciPolicyNumber is the place of a chain's policy among its rules: after
// every one of them. fw4 has one policy for both families and applies it
// after its zones, which accept what crosses them; a family's own drop is a
// last rule here.
const uciPolicyNumber = 99999

// uciRulesLib is the shell the firewall rule actions start with. A chain's
// rules are lines of /etc/kubendt-firewall/<chain>, "number family verdict
// match", and <chain>.nft is what fw4 includes, made from them.
//
//	fwinit              the folder, a file per chain and fw4's includes of them
//	fwname C F N        the counter of rule N of family F in chain C
//	fwgen               the included files, the rules by number, and their counters
//	fwset C N F [V M]   the rule written, or taken away, and fw4 loaded again;
//	                    one it will not take leaves the rules as they were
const uciRulesLib = `fw=/etc/kubendt-firewall
fwinit() {
	mkdir -p $fw; fnew=
	for c in objects forward input output; do
		[ -f $fw/$c.nft ] || : > $fw/$c.nft
		[ $c = objects ] || [ -f $fw/$c ] || : > $fw/$c
		s=kubendt_fw_$c; [ -z "$(uci -q get firewall.$s)" ] || continue
		uci set firewall.$s=include; uci set firewall.$s.type=nftables; uci set firewall.$s.path=$fw/$c.nft; fnew=1
		if [ $c = objects ]; then uci set firewall.$s.position=table-prepend; else uci set firewall.$s.position=chain-prepend; uci set firewall.$s.chain=$c; fi
	done
	[ -z "$fnew" ] || uci commit firewall
}
fwname() { [ "$3" = 99999 ] && echo "kubendt_$2_$1_policy" || echo "kubendt_$2_$1_$3"; }
fwgen() {
	: > $fw/objects.nft
	for c in forward input output; do
		sort -n -k1,1 -k2,2 $fw/$c | while read -r n f v m; do
			o=$(fwname $c $f $n); echo "counter $o { }" >> $fw/objects.nft
			echo "$m counter name \"$o\" $v comment \"kubendt-$f-${o##*_}\""
		done > $fw/$c.nft
	done
}
fwset() {
	cp $fw/$1 $fw/$1.was; grep -v "^$2 $3 " $fw/$1.was > $fw/$1
	[ -z "$4" ] || echo "$2 $3 $4 $5" >> $fw/$1
	fwgen
	if ferr=$(fw4 check 2>&1 >/dev/null); then rm -f $fw/$1.was; /etc/init.d/firewall reload >/dev/null 2>&1; return 0; fi
	mv $fw/$1.was $fw/$1; fwgen; echo "the firewall did not take it: $ferr"; return 1
}
`

func uciRules(body string) [][]string {
	return [][]string{{"sh", "-c", uciRulesLib + capabilities.BridgeNetfilterOff + "\n" + body}}
}

func uciFamily(v6 bool) (word, nfproto, ip string) {
	if v6 {
		return "6", "ipv6", "ip6"
	}
	return "4", "ipv4", "ip"
}

// nftAddress is an address or a network as nftables takes it, a network
// without the host bits iptables would drop by itself.
func nftAddress(s string) string {
	if _, n, err := net.ParseCIDR(s); err == nil {
		return n.String()
	}
	return s
}

// nftMatch is what a rule matches, in nftables' words.
func nftMatch(r capabilities.FirewallRule) string {
	_, nfproto, ip := uciFamily(r.V6)
	m := []string{"meta nfproto " + nfproto}
	if r.InIface != "" {
		m = append(m, `iifname "`+r.InIface+`"`)
	}
	if r.OutIface != "" {
		m = append(m, `oifname "`+r.OutIface+`"`)
	}
	if r.Source != "" {
		m = append(m, ip+" saddr "+nftAddress(r.Source))
	}
	if r.Destination != "" {
		m = append(m, ip+" daddr "+nftAddress(r.Destination))
	}
	switch {
	case r.DstPort != 0:
		m = append(m, r.Protocol+" dport "+strconv.Itoa(r.DstPort))
	case r.Protocol == "icmp" && r.V6:
		m = append(m, "meta l4proto ipv6-icmp")
	case r.Protocol != "":
		m = append(m, "meta l4proto "+r.Protocol)
	}
	if len(r.States) > 0 {
		m = append(m, "ct state "+strings.Join(r.States, ","))
	}
	return strings.Join(m, " ")
}

// AddFirewallRule writes the rule at its number, in the place of the one
// that had it, and it counts from nothing.
func (OpenWrtRouterDriver) AddFirewallRule(r capabilities.FirewallRule) [][]string {
	f, _, _ := uciFamily(r.V6)
	n := strconv.Itoa(r.Number)
	return uciRules(fmt.Sprintf("fwinit; nft reset counter inet fw4 $(fwname %s %s %s) >/dev/null 2>&1\nfwset %s %s %s %s '%s'", r.Chain, f, n, r.Chain, n, f, r.Action, nftMatch(r)))
}

func uciUnrule(chain, family string, number int) [][]string {
	n := strconv.Itoa(number)
	return uciRules(fmt.Sprintf("fwinit; fwset %s %s %s || exit 1\nnft delete counter inet fw4 $(fwname %s %s %s) 2>/dev/null; true", chain, n, family, chain, family, n))
}

func (OpenWrtRouterDriver) RemoveFirewallRule(v6 bool, chain string, number int) [][]string {
	f, _, _ := uciFamily(v6)
	return uciUnrule(chain, f, number)
}

// SetFirewallPolicy drops, as the last rule of the family in the chain,
// what none of them took; accept is that rule gone.
func (OpenWrtRouterDriver) SetFirewallPolicy(v6 bool, chain, policy string) [][]string {
	f, nfproto, _ := uciFamily(v6)
	if policy != "drop" {
		return uciUnrule(chain, f, uciPolicyNumber)
	}
	return uciRules(fmt.Sprintf("fwinit; fwset %s %d %s drop 'meta nfproto %s'", chain, uciPolicyNumber, f, nfproto))
}

var uciFirewallRead = []string{"sh", "-c", `for c in forward input output; do echo "== $c"; nft list chain inet fw4 $c 2>/dev/null; done; echo "== counters"; nft list counters table inet fw4 2>/dev/null`}

func (OpenWrtRouterDriver) FirewallRules(namespace, pod string) (capabilities.Rows, error) {
	out, err := executor.ExecAndGetNetns(namespace, pod, uciFirewallRead)
	if err != nil {
		return nil, fmt.Errorf("the firewall rules could not be read: %s", strings.TrimSpace(string(out)))
	}
	return uciFirewallRows(string(out)), nil
}

var (
	nftOwnRuleRe  = regexp.MustCompile(`^(.*?) ?counter name "(kubendt_[46]_[a-z]+_(?:\d+|policy))" (\S+).* comment "kubendt-([46])-(\d+|policy)"$`)
	nftCounterRe  = regexp.MustCompile(`counter (kubendt_\S+) \{\s*packets (\d+) bytes (\d+)`)
	nftPolicyRe   = regexp.MustCompile(`policy (accept|drop);`)
	nftCommentRe  = regexp.MustCompile(` ?comment "[^"]*"$`)
	nftCountedRe  = regexp.MustCompile(` ?counter packets (\d+) bytes (\d+)`)
	nftVerdictRe  = regexp.MustCompile(` ?(accept|drop|return|reject(?: with .*)?|(?:jump|goto) \S+)$`)
	nftNfprotoRe  = regexp.MustCompile(`^meta nfproto ipv[46] ?`)
	nftChainNames = []string{"forward", "input", "output"}
)

// uciFirewallRows reads the three chains as nftables lists them: for each
// chain a policy row per family, the numbered rules with what their
// counters hold, and fw4's own rules after them, with no number.
func uciFirewallRows(out string) capabilities.Rows {
	listing, counters, _ := strings.Cut(out, "== counters")
	counted := map[string][2]string{}
	for _, m := range nftCounterRe.FindAllStringSubmatch(counters, -1) {
		counted[m[1]] = [2]string{m[2], m[3]}
	}
	rows := capabilities.Rows{}
	for _, chain := range nftChainNames {
		_, text, found := strings.Cut(listing, "== "+chain+"\n")
		if !found {
			continue
		}
		text, _, _ = strings.Cut(text, "\n== ")
		policy := map[string]map[string]string{}
		for _, f := range []string{"4", "6"} {
			policy[f] = map[string]string{"family": f, "chain": chain, "rule": "policy", "match": "", "action": "accept", "packets": "", "bytes": ""}
			if m := nftPolicyRe.FindStringSubmatch(text); m != nil {
				policy[f]["action"] = m[1]
			}
		}
		var rules capabilities.Rows
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || line == "}" || strings.HasSuffix(line, "{") || strings.HasPrefix(line, "type ") {
				continue
			}
			if m := nftOwnRuleRe.FindStringSubmatch(line); m != nil {
				c := counted[m[2]]
				if m[5] == "policy" {
					policy[m[4]]["action"], policy[m[4]]["packets"], policy[m[4]]["bytes"] = m[3], c[0], c[1]
					continue
				}
				rules = append(rules, map[string]string{"family": m[4], "chain": chain, "rule": m[5], "match": nftNfprotoRe.ReplaceAllString(m[1], ""), "action": m[3], "packets": c[0], "bytes": c[1]})
				continue
			}
			row := map[string]string{"family": "", "chain": chain, "rule": "", "match": "", "action": "", "packets": "", "bytes": ""}
			line = nftCommentRe.ReplaceAllString(line, "")
			if m := nftCountedRe.FindStringSubmatch(line); m != nil {
				row["packets"], row["bytes"] = m[1], m[2]
				line = nftCountedRe.ReplaceAllString(line, "")
			}
			if m := nftVerdictRe.FindStringSubmatch(line); m != nil {
				row["action"] = m[1]
				line = nftVerdictRe.ReplaceAllString(line, "")
			}
			row["match"] = line
			rules = append(rules, row)
		}
		rows = append(rows, policy["4"], policy["6"])
		rows = append(rows, rules...)
	}
	return rows
}
