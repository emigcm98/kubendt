package helpers

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseNodeMTUs(t *testing.T) {
	got := parseNodeMTUs(map[string]string{"w1": "1450", "w2": " 8950 ", "w3": "", "w4": "big", "w5": "0", "w6": "70000", "w7": "-5"})
	if !reflect.DeepEqual(got, map[string]int{"w1": 1450, "w2": 8950}) {
		t.Errorf("only the keys that carry an MTU, got %v", got)
	}
	if len(parseNodeMTUs(nil)) != 0 {
		t.Error("an empty ConfigMap gives nothing")
	}
}

func TestNodeLinkMTUsWithoutACluster(t *testing.T) {
	if got := NodeLinkMTUs(""); got != nil {
		t.Errorf("no client, nothing and no panic, got %v", got)
	}
}

func TestFragmentingLinks(t *testing.T) {
	end := func(pod, iface, worker, peer, peerIf string, cross bool, want int) mtuEnd {
		return mtuEnd{Pod: pod, Iface: iface, Worker: worker, Peer: peer, PeerIf: peerIf, Cross: cross, Want: want}
	}
	link := func(a, ai, wa, b, bi, wb string, want int) []mtuEnd {
		return []mtuEnd{end(a, ai, wa, b, bi, wa != wb, want), end(b, bi, wb, a, ai, wa != wb, want)}
	}
	var ends []mtuEnd
	ends = append(ends, link("a-0", "eth1", "w1", "b-0", "eth1", "w2", 0)...)    // across, the platform's
	ends = append(ends, link("a-0", "eth2", "w1", "c-0", "eth1", "w1", 0)...)    // one worker
	ends = append(ends, link("a-0", "eth3", "w1", "d-0", "eth1", "w2", 1400)...) // across, its own and small
	carries := map[string]int{"w1": 1450, "w2": 1400}

	if got := fragmentingLinks(ends, 1400, carries); got != nil {
		t.Errorf("everything fits at 1400, got %v", got)
	}
	got := fragmentingLinks(ends, 1450, carries)
	if len(got) != 1 || !strings.Contains(got[0], "a-0:eth1 ↔ b-0:eth1 at 1450 (w2 carries 1400)") {
		t.Errorf("the link across at the platform's value, once and against the smaller worker, got %v", got)
	}
	if got := fragmentingLinks(ends, 9000, map[string]int{}); got != nil {
		t.Errorf("nothing known of the nodes, nothing said, got %v", got)
	}
	if got := fragmentingLinks(ends, 9000, map[string]int{"w1": 1450}); len(got) != 1 {
		t.Errorf("a node without a key is not held against a link, got %v", got)
	}

	if w := fragmentWarning(ends, 1400, carries); w != nil {
		t.Errorf("no link, no warning, got %v", w)
	}
	w := fragmentWarning(ends, 1450, carries)
	if len(w) != 1 || w[0].Kind != "link_mtu_fragments" || !strings.Contains(w[0].Detail, "1 link(s)") {
		t.Errorf("got %v", w)
	}
	var many []mtuEnd
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		many = append(many, link("a-0", "eth"+n, "w1", "z-"+n, "eth1", "w2", 0)...)
	}
	if w := fragmentWarning(many, 1450, carries); len(w) != 1 || !strings.Contains(w[0].Detail, "7 link(s)") || !strings.Contains(w[0].Detail, "and 2 more") {
		t.Errorf("a long list is cut, got %v", w)
	}
}

func TestPlatformMTUFragments(t *testing.T) {
	carries := map[string]int{"master": 1300, "w1": 1450, "w2": 1400}
	if node, limit := PlatformMTUFragments(1450, carries, []string{"w1", "w2"}); node != "w2" || limit != 1400 {
		t.Errorf("the smallest of the nodes that take lab pods, got %s %d", node, limit)
	}
	if node, _ := PlatformMTUFragments(1400, carries, []string{"w1", "w2"}); node != "" {
		t.Errorf("at what every worker carries nothing is said, got %s", node)
	}
	if node, _ := PlatformMTUFragments(1450, nil, []string{"w1"}); node != "" {
		t.Errorf("nothing published, nothing said, got %s", node)
	}
	if node, _ := PlatformMTUFragments(1450, carries, []string{"gone"}); node != "" {
		t.Errorf("a key of a node that is not there does not count, got %s", node)
	}
}
