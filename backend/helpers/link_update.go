package helpers

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"kubendt/applog"
	"kubendt/types"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// LinkUpdate is an entry of a modify's update.links: a link by one of its ends
// (node and localIntf) and the fields to change, read as a NodeUpdate's are.
// peerNode and peerIntf may name the other end, to be sure of the link.
type LinkUpdate struct {
	types.LinkSpec
	given givenFields
}

func (u *LinkUpdate) UnmarshalJSON(data []byte) (err error) {
	u.given, err = decodeGiven(data, &u.LinkSpec)
	return err
}

func (u LinkUpdate) MarshalJSON() ([]byte, error) { return encodeGiven(u.LinkSpec, u.given) }

// What a running link can change, and which of it is its shaping. The rest
// makes it another link.
var (
	linkShapingFields = givenFields{"delay", "jitter", "loss", "bandwidth"}
	linkUpdateFields  = append(givenFields{"name", "mtu", "kind"}, linkShapingFields...)
)

// LinkChange is a link a modify updates, as it is and as it is to be, seen
// from the end the request names and with its ends by pod name.
type LinkChange struct {
	Before, After types.LinkSpec
	// Shape says its ends are shaped again: the shaping it declares is another,
	// or was asked for and something else is on them.
	Shape bool
}

func (c LinkChange) String() string {
	return fmt.Sprintf("%s:%s - %s:%s", c.After.Node, c.After.LocalIntf, c.After.PeerNode, c.After.PeerIntf)
}

// PlanLinkUpdates checks a modify's update.links against the links of the
// namespace and says what it changes. A link that already is as asked is left
// out. change is the rest of the request, nodes the ones it finds.
func PlanLinkUpdates(namespace string, updates []LinkUpdate, change ModifyChange, nodes []types.NodeSpec) ([]LinkChange, error) {
	if len(updates) == 0 {
		return nil, nil
	}
	links, err := readLinks(namespace, nil)
	if err != nil {
		return nil, err
	}
	deleted, err := nodesToDelete(change.DeleteNodes, nodes)
	if err != nil {
		return nil, err
	}
	gone, removed := podsGoing(nodes, deleted, change.Scale), LinkEnds(change.DeleteLinks, nodes)
	replicas := map[string]int{}
	for _, n := range nodes {
		replicas[n.Name] = n.Replicas
	}

	changes := make([]LinkChange, 0, len(updates))
	after := make([]types.LinkSpec, 0, len(updates))
	seen := map[string]bool{}
	for i, u := range updates {
		before, err := linkOf(u.LinkSpec, i, links, nodes, replicas)
		if err != nil {
			return nil, updateRefused(err)
		}
		ends := []string{before.Node + "/" + before.LocalIntf, before.PeerNode + "/" + before.PeerIntf}
		_, nodeGoes := gone[before.Node]
		_, peerGoes := gone[before.PeerNode]
		where := fmt.Sprintf("link[%d]: %s:%s", i, before.Node, before.LocalIntf)
		switch {
		case seen[ends[0]]:
			return nil, updateRefused(fmt.Errorf("%s is in two entries", where))
		case removed[ends[0]]:
			return nil, updateRefused(fmt.Errorf("%s is also in delete.links; use one or the other", where))
		case nodeGoes || peerGoes:
			return nil, updateRefused(fmt.Errorf("%s goes with a pod this request removes", where))
		}
		seen[ends[0]] = true
		if before.PeerNode != externalNodeName {
			seen[ends[1]] = true
		}
		if field := newLinkField(u, before); field != "" {
			return nil, updateRefused(fmt.Errorf("%s: %s cannot change on a link that is there; delete it and add it with the new one", where, field))
		}

		given := slices.DeleteFunc(slices.Clone(u.given), func(f string) bool { return !linkUpdateFields.names(f) })
		link := overlay(before, u.LinkSpec, given)
		if link.PeerNode == externalNodeName && link.MTU != 0 && link.MTU != before.MTU {
			return nil, updateRefused(fmt.Errorf("%s goes to the external network, whose MTU is the host's", where))
		}
		if err := ValidateLinkName(link.Name, i); err != nil {
			return nil, updateRefused(err)
		}
		after = append(after, link)
		changes = append(changes, LinkChange{Before: before, After: link})
	}
	if err := ValidateLinkAttributes(after); err != nil {
		return nil, updateRefused(err)
	}

	var histories map[string][]PersistedDriverOperation
	shapes := func(u LinkUpdate) bool { return slices.ContainsFunc(u.given, linkShapingFields.names) }
	if slices.ContainsFunc(updates, shapes) {
		if histories, _, err = namespaceHistories(namespace); err != nil {
			return nil, err
		}
	}
	for i := range changes {
		was, is := attrsOf(changes[i].Before), attrsOf(changes[i].After)
		changes[i].Shape = !reflect.DeepEqual(was.shaping(), is.shaping()) || (shapes(updates[i]) && !shapedAsDeclared(histories, changes[i].After))
	}
	return slices.DeleteFunc(changes, func(c LinkChange) bool { return !c.Shape && !c.declares() }), nil
}

// declares says whether the link says something else of itself, its name
// among it.
func (c LinkChange) declares() bool {
	return c.Before.Name != c.After.Name || !reflect.DeepEqual(attrsOf(c.Before), attrsOf(c.After))
}

func updateRefused(err error) error {
	return fmt.Errorf("VALIDATION:%s", strings.Replace(err.Error(), "link[", "update.links[", 1))
}

// linkOf finds the link an entry names by one of its ends and returns it from
// that end.
func linkOf(asked types.LinkSpec, i int, links []types.LinkSpec, nodes []types.NodeSpec, replicas map[string]int) (types.LinkSpec, error) {
	node, iface := strings.TrimSpace(asked.Node), strings.TrimSpace(asked.LocalIntf)
	if node == "" || iface == "" || node == externalNodeName {
		return types.LinkSpec{}, fmt.Errorf("link[%d]: 'node' and 'localIntf' name one of the lab's nodes and its interface", i)
	}
	if err := ValidateLinkEndpoint(node, replicas, i, "node"); err != nil {
		return types.LinkSpec{}, err
	}
	pod := ResolvePodNameFromLink(node, nodes)
	for _, l := range links {
		if l.PeerNode == pod && l.PeerIntf == iface {
			l = fromOtherEnd(l)
		}
		if l.Node != pod || l.LocalIntf != iface {
			continue
		}
		peer := strings.TrimSpace(asked.PeerNode)
		if (peer != "" && ResolvePodNameFromLink(peer, nodes) != l.PeerNode) || (asked.PeerIntf != "" && asked.PeerIntf != l.PeerIntf) {
			return types.LinkSpec{}, fmt.Errorf("link[%d]: %s:%s is linked to %s:%s", i, pod, iface, l.PeerNode, l.PeerIntf)
		}
		return l, nil
	}
	return types.LinkSpec{}, fmt.Errorf("link[%d]: no link on %s:%s in the topology", i, pod, iface)
}

// fromOtherEnd is the same link seen from its peer.
func fromOtherEnd(l types.LinkSpec) types.LinkSpec {
	l.Node, l.PeerNode = l.PeerNode, l.Node
	l.LocalIntf, l.PeerIntf = l.PeerIntf, l.LocalIntf
	l.LocalIP, l.PeerIP = l.PeerIP, l.LocalIP
	return l
}

// newLinkField names a field the entry gives that is another link's: what it
// has may be said again.
func newLinkField(u LinkUpdate, link types.LinkSpec) string {
	switch {
	case u.given.names("localIp") && !sameAddrs(u.LocalIP, link.LocalIP), u.given.names("peerIp") && !sameAddrs(u.PeerIP, link.PeerIP):
		return "an address"
	case u.given.names("peerLabel") && strings.TrimSpace(u.PeerLabel) != link.PeerLabel:
		return "the label"
	case u.UID != nil && (link.UID == nil || *u.UID != *link.UID):
		return "the uid"
	}
	return ""
}

// shapedAsDeclared says whether both ends carry what the link declares and
// nothing a configure put there since.
func shapedAsDeclared(histories map[string][]PersistedDriverOperation, l types.LinkSpec) bool {
	want := attrsOf(l)
	as := func(pod, iface string) bool {
		var has *types.TCParamEntry
		for _, op := range histories[pod] {
			if a := opAction(op); a.Type == "add_qdisc" && a.Iface == iface {
				has = a.TCParams
			}
		}
		if has == nil || !want.hasShaping() {
			return (has != nil) == want.hasShaping()
		}
		return reflect.DeepEqual(has, want.shaping())
	}
	return as(l.Node, l.LocalIntf) && (l.PeerNode == externalNodeName || as(l.PeerNode, l.PeerIntf))
}

// LinksAfter is the links of the changes as they are to be.
func LinksAfter(changes []LinkChange) []types.LinkSpec {
	out := make([]types.LinkSpec, len(changes))
	for i, c := range changes {
		out[i] = c.After
	}
	return out
}

// ApplyLinkUpdates writes what the updated links declare and shapes their
// ends. The link pass that follows gives them their MTU and their kind.
// declared is as in ApplyLinkAttributes. A failure is a warning.
func ApplyLinkUpdates(namespace string, changes []LinkChange, declared map[string]map[string]bool) []types.Warning {
	var warnings []types.Warning
	var shaped []types.LinkSpec
	cleared := map[string][]types.ActionEntry{}
	for _, c := range changes {
		l := c.After
		var err error
		if c.Before.Name != l.Name {
			err = setLinkName(namespace, l)
		}
		if was, is := attrsOf(c.Before), attrsOf(l); err == nil && !reflect.DeepEqual(was, is) {
			err = setLinkEntry(namespace, l.Node, l.LocalIntf, l.PeerNode, l.PeerIntf, true, func(e *linkAttrEntry) {
				e.Delay, e.Jitter, e.Loss, e.Bandwidth, e.MTU, e.Kind = is.Delay, is.Jitter, is.Loss, is.Bandwidth, is.MTU, is.Kind
			})
		}
		if err != nil {
			applog.Warnf("Modify: could not update the link %s of %s: %v", c, namespace, err)
			warnings = append(warnings, types.Warning{Node: l.Node, Kind: "link_attribute_failed", Detail: fmt.Sprintf("the link %s was not updated: %v", c, err)})
			continue
		}
		switch {
		case !c.Shape:
		case attrsOf(l).hasShaping():
			shaped = append(shaped, l)
		default:
			cleared[l.Node] = append(cleared[l.Node], types.ActionEntry{Type: "del_qdisc", Iface: l.LocalIntf})
			if l.PeerNode != externalNodeName {
				cleared[l.PeerNode] = append(cleared[l.PeerNode], types.ActionEntry{Type: "del_qdisc", Iface: l.PeerIntf})
			}
		}
	}
	for _, pod := range slices.Sorted(maps.Keys(cleared)) {
		warnings = append(warnings, ApplyPodActions(namespace, pod, cleared[pod], declared[pod])...)
	}
	return append(warnings, ApplyLinkAttributes(namespace, shaped, nil, declared)...)
}

// setLinkName writes what a link is called on the Topology of each of its
// ends, "" taking the name away.
func setLinkName(namespace string, l types.LinkSpec) error {
	if l.UID == nil {
		return fmt.Errorf("the link has no uid")
	}
	uid := strconv.Itoa(*l.UID)
	for _, pod := range []string{l.Node, l.PeerNode} {
		if pod == externalNodeName {
			continue
		}
		_, err := updateTopology(namespace, pod, func(obj *unstructured.Unstructured) (bool, error) {
			names := linkTexts(obj, linkNamesAnnotation)
			if names[uid] == l.Name {
				return false, nil
			}
			if names[uid] = l.Name; l.Name == "" {
				delete(names, uid)
			}
			setLinkTexts(obj, linkNamesAnnotation, names)
			return true, nil
		})
		if err != nil {
			return fmt.Errorf("could not name it on the Topology of %s: %w", pod, err)
		}
	}
	return nil
}
