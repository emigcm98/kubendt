package helpers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

func TestBandwidthRecord(t *testing.T) {
	record := formatBandwidthRecord(map[string]int{"eth3": 100000, "eth1": 1544})
	if record != "eth1=1544,eth3=100000" {
		t.Errorf("record %q", record)
	}
	if got := parseBandwidthRecord(record); !reflect.DeepEqual(got, map[string]int{"eth1": 1544, "eth3": 100000}) {
		t.Errorf("read back %v", got)
	}
	if got := parseBandwidthRecord(" eth1=x,=5,eth2=0,eth4"); len(got) != 0 {
		t.Errorf("what does not parse is left out: %v", got)
	}
	if got := parseBandwidthRecord(""); len(got) != 0 {
		t.Errorf("no record: %v", got)
	}
}

func TestWantedBandwidth(t *testing.T) {
	links := []types.LinkSpec{
		{Node: "ra-0", LocalIntf: "eth1", PeerNode: "rb-0", PeerIntf: "eth1"},
		{Node: "ra-0", LocalIntf: "eth2", PeerNode: "h-0", PeerIntf: "eth1"},
		{Node: "ra-0", LocalIntf: "eth3", PeerNode: "ap-0", PeerIntf: "eth1"},
		{Node: "rb-0", LocalIntf: "eth2", PeerNode: externalNodeName, PeerIntf: "ens18"},
		{Node: "rb-0", LocalIntf: "eth3", PeerNode: "h-0", PeerIntf: "eth2"},
	}
	// Attributes sit on either end's key, as LoadLinkAttributes gives them.
	attrs := map[string]LinkAttrs{
		"rb-0/eth1": {Kind: "serial"},
		"ra-0/eth2": {Kind: "fastethernet"},
		"ra-0/eth3": {Kind: "wifi"},
		"rb-0/eth2": {Kind: "serial"},
		"rb-0/eth3": {MTU: 1400},
	}
	want := map[string]map[string]int{
		"ra-0": {"eth1": 1544, "eth2": 100000},
		"rb-0": {"eth1": 1544},
		"h-0":  {"eth1": 100000},
	}
	if got := wantedBandwidth(links, attrs); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBandwidthChanges(t *testing.T) {
	for name, tc := range map[string]struct{ want, told, changes map[string]int }{
		"a new pod":             {map[string]int{"eth1": 1544}, nil, map[string]int{"eth1": 1544}},
		"told already":          {map[string]int{"eth1": 1544}, map[string]int{"eth1": 1544}, map[string]int{}},
		"another kind":          {map[string]int{"eth1": 10000}, map[string]int{"eth1": 1544}, map[string]int{"eth1": 10000}},
		"the kind taken away":   {nil, map[string]int{"eth1": 1544}, map[string]int{"eth1": 0}},
		"a link gone, one left": {map[string]int{"eth1": 1544}, map[string]int{"eth1": 1544, "eth3": 100000}, map[string]int{"eth3": 0}},
		"nothing either way":    {nil, nil, map[string]int{}},
	} {
		if got := bandwidthChanges(tc.want, tc.told); !reflect.DeepEqual(got, tc.changes) {
			t.Errorf("%s: got %v, want %v", name, got, tc.changes)
		}
	}
}

// fakeBandwidthDriver tells by writing what it was asked, one row per call.
type fakeBandwidthDriver struct{}

func (fakeBandwidthDriver) LinkBandwidthCommands(kbit map[string]int) [][]string {
	return [][]string{{"tell", formatBandwidthRecord(kbit)}}
}

func TestTellLinkBandwidth(t *testing.T) {
	pod := func(name, driver string, ready bool) *v1.Pod {
		status := v1.ConditionFalse
		if ready {
			status = v1.ConditionTrue
		}
		return &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "lab", UID: k8stypes.UID("uid-" + name), Labels: map[string]string{"kubendt/driver": driver}},
			Status: v1.PodStatus{Phase: v1.PodRunning, Conditions: []v1.PodCondition{{Type: v1.PodReady, Status: status}},
				ContainerStatuses: []v1.ContainerStatus{{Ready: ready}}},
		}
	}
	client := fake.NewClientset(pod("ra-0", "router", true), pod("rb-0", "router", true), pod("rc-0", "router", false), pod("h-0", "host", true))
	prevPods, prevDriver, prevRun := bandwidthPods, bandwidthDriverOf, runBandwidthCommands
	t.Cleanup(func() { bandwidthPods, bandwidthDriverOf, runBandwidthCommands = prevPods, prevDriver, prevRun })
	bandwidthPods = func(ns string) corev1client.PodInterface { return client.CoreV1().Pods(ns) }
	bandwidthDriverOf = func(p *v1.Pod) (interface{}, error) {
		if p.Labels["kubendt/driver"] == "router" {
			return fakeBandwidthDriver{}, nil
		}
		return struct{}{}, nil
	}
	var (
		mu   sync.Mutex
		ran  []string
		fail = map[string]bool{}
	)
	runBandwidthCommands = func(namespace, podName string, drv interface{}, commands [][]string) error {
		mu.Lock()
		defer mu.Unlock()
		if fail[podName] {
			return errors.New("vtysh is not there")
		}
		for _, c := range commands {
			ran = append(ran, podName+": "+strings.Join(c, " "))
		}
		return nil
	}
	pods := func() map[string]*v1.Pod {
		list, err := client.CoreV1().Pods("lab").List(context.TODO(), metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*v1.Pod{}
		for i := range list.Items {
			out[list.Items[i].Name] = &list.Items[i]
		}
		return out
	}
	pass := func(attrs map[string]LinkAttrs, only map[string]bool) ([]string, []types.Warning) {
		mu.Lock()
		ran = nil
		mu.Unlock()
		links := []types.LinkSpec{
			{Node: "ra-0", LocalIntf: "eth1", PeerNode: "rb-0", PeerIntf: "eth1"},
			{Node: "ra-0", LocalIntf: "eth2", PeerNode: "h-0", PeerIntf: "eth1"},
			{Node: "rb-0", LocalIntf: "eth2", PeerNode: "rc-0", PeerIntf: "eth1"},
		}
		warnings := tellLinkBandwidth("lab", links, attrs, pods(), only)
		sort.Strings(ran)
		return ran, warnings
	}
	record := func(name string) string { return pods()[name].Annotations[PodBandwidthAnnotation] }
	kinds := map[string]LinkAttrs{"ra-0/eth1": {Kind: "serial"}, "ra-0/eth2": {Kind: "fastethernet"}, "rb-0/eth2": {Kind: "ethernet"}}

	// Every Ready router is told once; a host is not asked, a pod that is not
	// Ready waits for its own pass.
	got, warnings := pass(kinds, nil)
	want := []string{"ra-0: tell eth1=1544,eth2=100000", "rb-0: tell eth1=1544,eth2=10000"}
	if !reflect.DeepEqual(got, want) || len(warnings) != 0 {
		t.Fatalf("first pass ran %v, warnings %v", got, warnings)
	}
	if record("ra-0") != "eth1=1544,eth2=100000" || record("rc-0") != "" || record("h-0") != "" {
		t.Errorf("records: ra-0 %q, rc-0 %q, h-0 %q", record("ra-0"), record("rc-0"), record("h-0"))
	}

	// Nothing changed: nothing runs.
	if got, _ := pass(kinds, nil); len(got) != 0 {
		t.Errorf("a second pass ran %v", got)
	}

	// A kind changed and another taken away, with only one pod asked for.
	changed := map[string]LinkAttrs{"ra-0/eth1": {Kind: "ethernet"}, "rb-0/eth2": {Kind: "ethernet"}}
	if got, _ := pass(changed, map[string]bool{"ra-0": true}); !reflect.DeepEqual(got, []string{"ra-0: tell eth1=10000,eth2=0"}) {
		t.Errorf("only ra-0: ran %v", got)
	}
	if record("ra-0") != "eth1=10000" || record("rb-0") != "eth1=1544,eth2=10000" {
		t.Errorf("after the change: ra-0 %q, rb-0 %q", record("ra-0"), record("rb-0"))
	}

	// A failure is a warning and leaves the record as it was, to try again.
	fail["rb-0"] = true
	got, warnings = pass(changed, nil)
	if len(got) != 0 || len(warnings) != 1 || warnings[0].Kind != "link_bandwidth_not_set" || warnings[0].Node != "rb-0" {
		t.Errorf("a failed tell: ran %v, warnings %+v", got, warnings)
	}
	fail["rb-0"] = false
	if got, _ := pass(changed, nil); !reflect.DeepEqual(got, []string{"rb-0: tell eth1=10000"}) {
		t.Errorf("the retry ran %v", got)
	}

	// Every kind gone: the routers forget, and so do their records.
	if got, _ := pass(nil, nil); !reflect.DeepEqual(got, []string{"ra-0: tell eth1=0", "rb-0: tell eth1=0,eth2=0"}) {
		t.Errorf("no kinds: ran %v", got)
	}
	if _, has := pods()["ra-0"].Annotations[PodBandwidthAnnotation]; has {
		t.Errorf("the record stays: %q", fmt.Sprint(pods()["ra-0"].Annotations))
	}
}
