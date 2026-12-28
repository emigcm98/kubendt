package helpers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kubendt/kubeclient"
	"kubendt/types"

	"k8s.io/client-go/kubernetes/fake"
)

func linkUpdates(t *testing.T, raw string) []LinkUpdate {
	t.Helper()
	var out []LinkUpdate
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// linkLab is r1 linked to both replicas of h, to s and to the outside. The
// link to h-0 is named and has a delay on both ends, the one to h-1 a delay
// that a configure changed on r1, and s names the last link from its side.
func linkLab(t *testing.T) []types.NodeSpec {
	t.Helper()
	wired := func(uid int, intf, ip, peer, peerIntf, peerIP string) map[string]interface{} {
		l := crLink(uid, intf, peer, peerIntf)
		l["local_ip"], l["peer_ip"] = ip, peerIP
		return l
	}
	fakeHistoryStore(t)
	t.Setenv(LinkMTUEnv, "")
	r1 := topologyCR("lab", "r1-0", wired(11, "eth1", "10.0.1.1/24", "h-0", "eth1", "10.0.1.2/24"), wired(12, "eth2", "10.0.2.1/24", "h-1", "eth1", "10.0.2.2/24"),
		crLink(13, "eth3", "localhost", "ens18"), crLink(14, "eth4", "s-0", "eth1"))
	r1.SetAnnotations(map[string]string{linkNamesAnnotation: `{"11":"LAN"}`, uplinkLabelsAnnotation: `{"13":"Campus"}`,
		LinkAttrsAnnotation: `{"eth1":{"peer":"h-0","peer_intf":"eth1","delay":"10ms"},"eth2":{"peer":"h-1","peer_intf":"eth1","delay":"10ms","addrs":["fd00::1/64"],"peer_addrs":["fd00::2/64"]}}`})
	h0 := topologyCR("lab", "h-0", wired(11, "eth1", "10.0.1.2/24", "r1-0", "eth1", "10.0.1.1/24"))
	h0.SetAnnotations(map[string]string{linkNamesAnnotation: `{"11":"LAN"}`})
	s0 := topologyCR("lab", "s-0", crLink(14, "eth1", "r1-0", "eth4"))
	s0.SetAnnotations(map[string]string{LinkAttrsAnnotation: `{"eth1":{"peer":"r1-0","peer_intf":"eth4","mtu":1400}}`})
	dyn := fakeTopologies(t, r1, h0, s0, topologyCR("lab", "h-1", wired(12, "eth1", "10.0.2.2/24", "r1-0", "eth2", "10.0.2.1/24")))
	readLab(t, fake.NewClientset(), dyn)
	prev := kubeclient.DynamicClient
	kubeclient.DynamicClient = dyn
	t.Cleanup(func() { kubeclient.DynamicClient = prev })

	delay := func(iface, d string) PersistedDriverOperation {
		return PersistedDriverOperation{Action: types.ActionEntry{Type: "add_qdisc", Iface: iface, TCParams: &types.TCParamEntry{Qdisc: "netem", Delay: d}}}
	}
	route := PersistedDriverOperation{Action: types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.0.0/24", Gateway: "10.0.1.2"}}
	seedHistory(t, "lab", "r1-0", delay("eth1", "10ms"), delay("eth2", "50ms"), route)
	seedHistory(t, "lab", "h-0", delay("eth1", "10ms"))
	seedHistory(t, "lab", "h-1", delay("eth1", "10ms"))
	return []types.NodeSpec{
		{Name: "h", Type: "host", Driver: "HostDriver", Replicas: 2}, {Name: "r1", Type: "router", Driver: "FRRRouterDriver", Replicas: 1},
		{Name: "s", Type: "host", Driver: "HostDriver", Replicas: 1},
	}
}

func TestPlanLinkUpdatesRefuses(t *testing.T) {
	nodes := linkLab(t)
	for raw, want := range map[string]string{
		`[{"localIntf":"eth1","delay":"1ms"}]`:                                                             "update.links[0]: 'node' and 'localIntf'",
		`[{"node":"external","localIntf":"ens18","delay":"1ms"}]`:                                          "one of the lab's nodes",
		`[{"node":"h","localIntf":"eth1","delay":"1ms"}]`:                                                  "has 2 replicas",
		`[{"node":"r9","localIntf":"eth1","delay":"1ms"}]`:                                                 "does not exist",
		`[{"node":"r1","localIntf":"eth9","delay":"1ms"}]`:                                                 "no link on r1-0:eth9",
		`[{"node":"r1","localIntf":"eth1","peerNode":"h-1","delay":"1ms"}]`:                                "is linked to h-0:eth1",
		`[{"node":"r1","localIntf":"eth4","mtu":1300},{"node":"s","localIntf":"eth1"}]`:                    "update.links[1]: s-0:eth1 is in two entries",
		`[{"node":"r1","localIntf":"eth1","localIp":"10.0.1.9/24"}]`:                                       "an address cannot change",
		`[{"node":"h-0","localIntf":"eth1","localIp":"10.0.1.1/24"}]`:                                      "an address cannot change",
		`[{"node":"r1","localIntf":"eth3","peerLabel":"Lab"}]`:                                             "the label cannot change",
		`[{"node":"r1","localIntf":"eth3","mtu":1300}]`:                                                    "whose MTU is the host's",
		`[{"node":"r1","localIntf":"eth3","kind":"serial"}]`:                                               "takes no kind",
		`[{"node":"r1","localIntf":"eth4","kind":"rope"}]`:                                                 "update.links[0]: unknown kind",
		`[{"node":"r1","localIntf":"eth2","mtu":1000}]`:                                                    "the least IPv6 needs",
		`[{"node":"r1","localIntf":"eth1","delay":"fast"}]`:                                                "delay",
		`[{"node":"r1","localIntf":"eth1"},{"node":"r1","localIntf":"eth4","name":"way-too-long-a-name"}]`: "update.links[1].name",
	} {
		if _, err := PlanLinkUpdates("lab", linkUpdates(t, raw), ModifyChange{}, nodes); err == nil || !strings.HasPrefix(err.Error(), "VALIDATION:") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want a refusal saying %q", raw, err, want)
		}
	}

	down, err := BuildScalePlans([]types.ScaleSpec{{Name: "h", Replicas: 1}}, nodes, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		raw, want string
		rest      ModifyChange
	}{
		{`[{"node":"r1","localIntf":"eth4","mtu":1300}]`, "also in delete.links", ModifyChange{DeleteLinks: []types.LinkSpec{hostLink("s", "eth1", "r1", "eth4")}}},
		{`[{"node":"r1","localIntf":"eth4","mtu":1300}]`, "goes with a pod", ModifyChange{DeleteNodes: []string{"s"}}},
		{`[{"node":"r1","localIntf":"eth2","mtu":1300}]`, "goes with a pod", ModifyChange{Scale: down}},
	} {
		if _, err := PlanLinkUpdates("lab", linkUpdates(t, c.raw), c.rest, nodes); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want a refusal saying %q", c.raw, err, c.want)
		}
	}
	var u LinkUpdate
	if err := json.Unmarshal([]byte(`{"node":"r1","localIntf":"eth1","latency":"1ms"}`), &u); err == nil || !strings.Contains(err.Error(), "latency") {
		t.Errorf("an unknown field: %v", err)
	}
}

func TestPlanLinkUpdates(t *testing.T) {
	nodes := linkLab(t)
	for raw, want := range map[string]struct{ changes, shape bool }{
		`[{"node":"r1","localIntf":"eth1"}]`: {},
		// What the link has, told from the other end.
		`[{"node":"h-0","localIntf":"eth1","peerNode":"r1","peerIntf":"eth1","localIp":"10.0.1.2/24","name":"LAN","delay":"10ms","mtu":0}]`: {},
		`[{"node":"r1","localIntf":"eth1","name":""}]`:      {changes: true},
		`[{"node":"r1","localIntf":"eth4","mtu":1300}]`:     {changes: true},
		`[{"node":"r1","localIntf":"eth4","mtu":0}]`:        {changes: true},
		`[{"node":"r1","localIntf":"eth4","kind":"radio"}]`: {changes: true},
		`[{"node":"r1","localIntf":"eth1","delay":"20ms"}]`: {changes: true, shape: true},
		`[{"node":"r1","localIntf":"eth1","delay":""}]`:     {changes: true, shape: true},
		`[{"node":"r1","localIntf":"eth3","loss":"1%"}]`:    {changes: true, shape: true},
		// Asked for as declared, which a configure had changed on one end.
		`[{"node":"r1","localIntf":"eth2","delay":"10ms"}]`: {changes: true, shape: true},
		`[{"node":"r1","localIntf":"eth2","name":"WAN"}]`:   {changes: true},
	} {
		changes, err := PlanLinkUpdates("lab", linkUpdates(t, raw), ModifyChange{}, nodes)
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if (len(changes) == 1) != want.changes || (len(changes) == 1 && changes[0].Shape != want.shape) {
			t.Errorf("%s: got %+v", raw, changes)
		}
	}
}

// The link keeps its entry on the end the topology named it from, its extra
// addresses and its uid, and the name goes on both ends.
func TestApplyLinkUpdatesWritesTheDeclaration(t *testing.T) {
	nodes := linkLab(t)
	changes, err := PlanLinkUpdates("lab", linkUpdates(t, `[{"node":"r1","localIntf":"eth4","name":"core","mtu":0,"kind":"serial"},{"node":"h-1","localIntf":"eth1","mtu":1300},{"node":"h-0","localIntf":"eth1","name":""}]`), ModifyChange{}, nodes)
	if err != nil || len(changes) != 3 {
		t.Fatalf("got %+v, %v", changes, err)
	}
	if w := ApplyLinkUpdates("lab", changes, nil); len(w) > 0 {
		t.Fatalf("warnings: %+v", w)
	}
	links, err := readLinks("lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]types.LinkSpec{}
	for _, l := range links {
		if l.Node != "r1-0" {
			l = fromOtherEnd(l)
		}
		got[*l.UID] = l
	}
	if l := got[14]; l.Name != "core" || l.MTU != 0 || l.Kind != "serial" {
		t.Errorf("the link to s: %+v", l)
	}
	if l := got[12]; l.MTU != 1300 || l.Delay != "10ms" || !reflect.DeepEqual(l.LocalIP, types.Addrs{"10.0.2.1/24", "fd00::1/64"}) {
		t.Errorf("the link to h-1: %+v", l)
	}
	if l := got[11]; l.Name != "" || l.Delay != "10ms" {
		t.Errorf("the link to h-0: %+v", l)
	}
	attrs, err := LoadLinkAttributes("lab")
	if err != nil {
		t.Fatal(err)
	}
	if a, b := attrs["s-0/eth1"], attrs["r1-0/eth4"]; a.Kind != "serial" || b.Kind != "serial" {
		t.Errorf("each end reads %+v and %+v", a, b)
	}
}
