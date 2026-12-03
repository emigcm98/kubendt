package helpers

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"kubendt/types"
)

// LinkKind is what a link's cable is: the speed it carries, the same in both
// directions, and how it is drawn. A link without a kind carries what its
// pods give. The kind is the link's, like its MTU, never a shaping of a pod.
type LinkKind struct {
	Name string `json:"name" example:"fastethernet"`
	// Label is how a selector names it.
	Label string `json:"label" example:"FastEthernet"`
	// RateKbit is the speed in kbit/s, 0 for a kind without one.
	RateKbit int `json:"rateKbit" example:"100000"`
	// Rate is the same in tc units, empty without one.
	Rate string `json:"rate,omitempty" example:"100mbit"`
	// Stroke is how the graph draws it: solid, serial, wireless or wifi.
	Stroke string `json:"stroke" example:"solid"`
}

// The kinds, in the order a selector lists them. Speeds are the ones the
// names stand for on network gear; a serial's is a T1's.
var linkKinds = []LinkKind{
	{Name: "ethernet", Label: "Ethernet", RateKbit: 10_000, Stroke: "solid"},
	{Name: "fastethernet", Label: "FastEthernet", RateKbit: 100_000, Stroke: "solid"},
	{Name: "gigabitethernet", Label: "GigabitEthernet", RateKbit: 1_000_000, Stroke: "solid"},
	{Name: "tengigabitethernet", Label: "TenGigabitEthernet", RateKbit: 10_000_000, Stroke: "solid"},
	{Name: "serial", Label: "Serial", RateKbit: 1544, Stroke: "serial"},
	{Name: "radio", Label: "Radio", Stroke: "wireless"},
	{Name: "wifi", Label: "Wi-Fi", Stroke: "wifi"},
}

// LinkKinds lists the kinds a link may have.
func LinkKinds() []LinkKind {
	out := make([]LinkKind, len(linkKinds))
	for i, k := range linkKinds {
		if k.RateKbit > 0 {
			k.Rate = fmtTCRate(float64(k.RateKbit) * 1000)
		}
		out[i] = k
	}
	return out
}

// LinkKindOf finds a kind by name.
func LinkKindOf(name string) (LinkKind, bool) {
	for _, k := range LinkKinds() {
		if k.Name == name {
			return k, true
		}
	}
	return LinkKind{}, false
}

func linkKindNames() string {
	names := make([]string, len(linkKinds))
	for i, k := range linkKinds {
		names[i] = k.Name
	}
	return strings.Join(names, ", ")
}

// ValidateLinkKinds checks the kind each link asks for: a known one, and none
// on a link to the external network, whose end is the host's interface.
func ValidateLinkKinds(links []types.LinkSpec) error {
	for i, l := range links {
		if l.Kind == "" {
			continue
		}
		if _, ok := LinkKindOf(l.Kind); !ok {
			return fmt.Errorf("link[%d]: unknown kind %q, the kinds are %s", i, l.Kind, linkKindNames())
		}
		if l.Node == externalNodeName || l.PeerNode == externalNodeName {
			return fmt.Errorf("link[%d]: a link to the external network takes no kind", i)
		}
	}
	return nil
}

// LinkKindsUnsupported is the error code of a request that names a link kind
// on a cluster whose Meshnet cannot give a link a speed of its own.
const LinkKindsUnsupported = "LINK_KIND_UNSUPPORTED"

// LinksWithKinds names the links that ask for a kind, as node:interface.
func LinksWithKinds(links []types.LinkSpec) []string {
	var out []string
	for _, l := range links {
		if l.Kind != "" {
			out = append(out, fmt.Sprintf("%s:%s (%s)", l.Node, l.LocalIntf, l.Kind))
		}
	}
	sort.Strings(out)
	return out
}

// meshnetCRDTakesLinkRate says whether a link end can declare its own speed,
// apart from its shaping: KubeNDT Meshnet from the release that brings the
// field. Without it in the CRD's schema the declaration is pruned.
func meshnetCRDTakesLinkRate(crd map[string]interface{}) bool {
	spec, _ := crd["spec"].(map[string]interface{})
	versions, _ := spec["versions"].([]interface{})
	for _, v := range versions {
		version, _ := v.(map[string]interface{})
		if version["name"] != TopologyGVR.Version {
			continue
		}
		link := dig(version, "schema", "openAPIV3Schema", "properties", "spec", "properties", "links", "items", "properties")
		_, ok := link[MeshnetLinkRateField]
		return ok
	}
	return false
}

// MeshnetLinkRateField is the field of a link end, in KubeNDT Meshnet's CRD,
// that carries the link's own speed.
const MeshnetLinkRateField = "line_rate"

// LinkKindsDeclared says this backend writes a link's speed into its
// Topologies. Without it a kind is taken nowhere: a link stored as serial
// that runs at full speed would be worse than a refusal.
var LinkKindsDeclared = true

// lineRateOf is the speed a link of that kind declares, "" for none.
func lineRateOf(kind string) string {
	k, _ := LinkKindOf(kind)
	return k.Rate
}

// ShapingAboveLinks warns for each end, of those given as pod/iface (nil for
// all), whose shaping asks a rate above what its link's kind carries. The
// shaping stays as asked and the traffic gets the lower of the two, so the
// rate has no effect. An htb in the pod counts by its link rate.
func ShapingAboveLinks(namespace string, ends map[string]bool) []types.Warning {
	attrs, err := LoadLinkAttributes(namespace)
	if err != nil {
		return nil
	}
	if !slices.ContainsFunc(slices.Collect(maps.Keys(attrs)), func(end string) bool {
		k, _ := LinkKindOf(attrs[end].Kind)
		return k.RateKbit > 0 && (ends == nil || ends[end])
	}) {
		return nil
	}
	histories, _, err := namespaceHistories(namespace)
	if err != nil {
		return nil
	}
	return shapingAboveLinks(attrs, histories, ends)
}

func shapingAboveLinks(attrs map[string]LinkAttrs, histories map[string][]PersistedDriverOperation, ends map[string]bool) []types.Warning {
	var out []types.Warning
	for pod, ops := range histories {
		asked := map[string]string{}
		for _, op := range ops {
			switch a := opAction(op); a.Type {
			case "add_qdisc":
				if a.TCParams != nil {
					asked[a.Iface] = a.TCParams.Rate
				}
			case "del_qdisc":
				delete(asked, a.Iface)
			}
		}
		for iface, rate := range asked {
			kind, ok := LinkKindOf(attrs[pod+"/"+iface].Kind)
			if !ok || kind.RateKbit == 0 || (ends != nil && !ends[pod+"/"+iface]) {
				continue
			}
			r, err := tcRate("rate", rate)
			if err != nil || !r.set || rateBits(r.canon) <= float64(kind.RateKbit)*1000 {
				continue
			}
			out = append(out, types.Warning{Node: pod, Kind: "shaping_above_link",
				Detail: fmt.Sprintf("%s:%s asks %s, the link is %s and carries %s, which is what the traffic gets", pod, iface, fmtTCRate(rateBits(r.canon)), kind.Name, kind.Rate)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Detail < out[j].Detail })
	return out
}

// LinkEnds names both ends of links, as pod/iface, the uplinks' own end only.
func LinkEnds(links []types.LinkSpec, nodes []types.NodeSpec) map[string]bool {
	out := map[string]bool{}
	for _, l := range links {
		out[ResolvePodNameFromLink(l.Node, nodes)+"/"+l.LocalIntf] = true
		if peer := peerPodOf(l, nodes); peer != externalNodeName {
			out[peer+"/"+l.PeerIntf] = true
		}
	}
	return out
}

// netem keeps 1000 packets unless told otherwise: seconds of queue on a slow
// link, and under a fast one too few for what a long delay holds, since the
// cable hands it frames of the MTU. A netem declared under a link's speed
// without a limit of its own gets one sized to the slower of the two rates,
// the queue KubeNDT Meshnet gives a cable alone (its LineRateSizes) plus the
// packets the delay holds.
const netemDefaultLimit = 1000

func netemLimitUnder(lineRate string, shaping map[string]interface{}, mtu int) int {
	bits := rateBits(lineRate)
	if r, ok := shaping["rate"].(string); ok {
		if b := rateBits(r); b > 0 && (bits <= 0 || b < bits) {
			bits = b
		}
	}
	heldMs := 0.0
	held := func(k string, from map[string]interface{}) bool {
		s, ok := from[k].(string)
		if v, err := tcTime(k, s, 0, tcMaxDelayMs); ok && err == nil && v.set {
			heldMs += v.n
			return true
		}
		return false
	}
	held("delay", shaping)
	held("jitter", shaping)
	// What waits for a slot to open, its longest wait.
	if slot, _ := shaping["slot"].(map[string]interface{}); slot != nil && !held("max_delay", slot) {
		held("min_delay", slot)
	}
	return netemQueueLimit(bits, heldMs, mtu)
}

// netemQueueLimit is the packets a netem of that rate keeps: a tenth of a
// second of it or sixteen frames, a bucket, and what its delay holds.
func netemQueueLimit(bits, heldMs float64, mtu int) int {
	if bits <= 0 || mtu <= 0 {
		return netemDefaultLimit
	}
	perSec := bits / 8
	frame := float64(mtu + 14)
	bucket := math.Max(perSec/1000, float64(2*(mtu+18)))
	queue := math.Max(perSec/10, 16*1514) + bucket
	return int(min(math.Ceil((queue+perSec*heldMs/1000)/frame), tcMaxLimit))
}

// queueUnderLink gives its limit to a netem declared under a link's speed
// or with a rate of its own.
func queueUnderLink(shaping map[string]interface{}, lineRate string, mtu int) map[string]interface{} {
	if len(shaping) == 0 || shaping["qdisc"] != "netem" {
		return shaping
	}
	if _, has := shaping["limit"]; has {
		return shaping
	}
	if r, _ := shaping["rate"].(string); lineRate == "" && rateBits(r) <= 0 {
		return shaping
	}
	out := maps.Clone(shaping)
	out["limit"] = int64(netemLimitUnder(lineRate, shaping, mtu))
	return out
}

// asAsked is a declared shaping without the limit queueUnderLink gave it, as
// the user asked for it. link is the end's spec.
func asAsked(link, shaping map[string]interface{}) map[string]interface{} {
	limit, ok := linkUID(shaping["limit"])
	lineRate, _ := link[MeshnetLinkRateField].(string)
	mtu, _ := linkUID(link["mtu"])
	if !ok {
		return shaping
	}
	bare := maps.Clone(shaping)
	delete(bare, "limit")
	if given, _ := linkUID(queueUnderLink(bare, lineRate, int(mtu))["limit"]); given != limit {
		return shaping
	}
	return bare
}
