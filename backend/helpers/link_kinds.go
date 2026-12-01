package helpers

import (
	"fmt"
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
	// Stroke is how the graph draws it: solid, serial or wireless.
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
	{Name: "wifi", Label: "Wi-Fi", Stroke: "wireless"},
}

// LinkKinds lists the kinds a link may have.
func LinkKinds() []LinkKind {
	out := make([]LinkKind, len(linkKinds))
	for i, k := range linkKinds {
		if k.RateKbit > 0 {
			k.Rate = fmt.Sprintf("%dkbit", k.RateKbit)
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
// Topologies. Until it does, a kind is taken nowhere: a link stored as serial
// that runs at full speed would be worse than a refusal.
var LinkKindsDeclared = false
