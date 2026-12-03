package helpers

import (
	"reflect"
	"testing"

	"kubendt/kubeclient"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func topologyWithRows(rows ...map[string]interface{}) *unstructured.Unstructured {
	links := make([]interface{}, 0, len(rows))
	for _, r := range rows {
		links = append(links, r)
	}
	return &unstructured.Unstructured{Object: map[string]interface{}{"status": map[string]interface{}{"links": links}}}
}

func topologyWithLinks(links ...map[string]interface{}) *unstructured.Unstructured {
	list := make([]interface{}, 0, len(links))
	for _, l := range links {
		list = append(list, l)
	}
	return &unstructured.Unstructured{Object: map[string]interface{}{"spec": map[string]interface{}{"links": list}}}
}

func TestLinkRecord(t *testing.T) {
	record := FormatLinkRecord(map[string]LinkEnd{"eth2": {"14", "bbbbbb"}, "eth1": {"12", "aaaaaa"}})
	if record != "eth1=12/aaaaaa,eth2=14/bbbbbb" {
		t.Fatalf("got %q", record)
	}
	if got := ParseLinkRecord(record); !reflect.DeepEqual(got, map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth2": {"14", "bbbbbb"}}) {
		t.Fatalf("got %v", got)
	}
	if got := ParseLinkRecord(" eth1=12/aaaaaa ,,broken,=3,eth4=,eth5=x/aaaaaa,eth6=7"); !reflect.DeepEqual(got, map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth6": {"7", ""}}) {
		t.Fatalf("what does not parse must be left out, got %v", got)
	}
	if FormatLinkRecord(nil) != "" {
		t.Error("no interface, no record")
	}
}

func TestLinkSignatures(t *testing.T) {
	a := map[string]interface{}{"local_intf": "eth1", "uid": int64(3), "peer_pod": "h-0", "peer_intf": "eth1"}
	b := map[string]interface{}{"local_intf": "eth2", "uid": int64(4), "peer_pod": "h-1", "peer_intf": "eth1"}
	other := map[string]interface{}{"local_intf": "eth1", "uid": int64(3), "peer_pod": "h-2", "peer_intf": "eth1"}
	shaped := map[string]interface{}{"local_intf": "eth1", "uid": int64(3), "peer_pod": "h-0", "peer_intf": "eth1", "mtu": int64(1300)}

	got := linkSignatures(topologyWithLinks(a, b, map[string]interface{}{}))
	if len(got) != 2 || got["eth1"] == "" || got["eth1"] == got["eth2"] {
		t.Fatalf("one signature per declared interface, got %v", got)
	}
	if linkSignatures(topologyWithLinks(shaped))["eth1"] != got["eth1"] {
		t.Error("an MTU on the same link is the same link")
	}
	if linkSignatures(topologyWithLinks(other))["eth1"] == got["eth1"] {
		t.Error("the same interface towards another pod is another link")
	}
	if len(linkSignatures(nil)) != 0 {
		t.Error("no Topology, no links")
	}
}

func TestRemadeByStatus(t *testing.T) {
	record := "eth1=12/aaaaaa,eth2=14/bbbbbb,eth3=16/cccccc"
	cases := []struct {
		name string
		rows []map[string]interface{}
		want []string
	}{
		{"the same indexes", []map[string]interface{}{{"local_intf": "eth1", "ifindex": int64(12)}, {"local_intf": "eth2", "ifindex": int64(14)}}, nil},
		{"one made anew", []map[string]interface{}{{"local_intf": "eth1", "ifindex": int64(31)}, {"local_intf": "eth2", "ifindex": int64(14)}}, []string{"eth1"}},
		{"a link added since is not in the record", []map[string]interface{}{{"local_intf": "eth9", "ifindex": int64(40)}}, nil},
		{"a link removed since has no row", nil, nil},
		{"a row without an index says nothing, the stock Meshnet", []map[string]interface{}{{"local_intf": "eth1"}}, nil},
	}
	for _, c := range cases {
		if got := RemadeByStatus(record, topologyWithRows(c.rows...)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := RemadeByStatus(record, nil); got != nil {
		t.Errorf("no Topology: got %v", got)
	}
	if got := RemadeByStatus("", topologyWithRows(map[string]interface{}{"local_intf": "eth1", "ifindex": int64(31)})); got != nil {
		t.Errorf("no record, no check: got %v", got)
	}
}

func TestRemadeEnds(t *testing.T) {
	recorded := map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth2": {"14", "bbbbbb"}, "eth3": {"16", "cccccc"}, "eth4": {"18", ""}}
	links := map[string]string{"eth1": "aaaaaa", "eth2": "zzzzzz", "eth3": "cccccc", "eth4": "dddddd"}
	cases := []struct {
		name string
		now  map[string]string
		want []string
	}{
		{"all as recorded", map[string]string{"eth1": "12", "eth2": "14", "eth3": "16"}, nil},
		{"another index under the same link", map[string]string{"eth1": "31", "eth3": "16"}, []string{"eth1"}},
		{"another index under another link is KubeNDT's change", map[string]string{"eth1": "12", "eth2": "40"}, nil},
		{"an interface that is gone is a link being removed", map[string]string{"eth1": "12"}, nil},
		{"an entry without a link decides nothing", map[string]string{"eth4": "50"}, nil},
	}
	for _, c := range cases {
		if got := remadeEnds(recorded, c.now, links); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMergeEnds(t *testing.T) {
	recorded := map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth2": {"14", "bbbbbb"}, "eth3": {"16", "cccccc"}}
	links := map[string]string{"eth1": "aaaaaa", "eth2": "zzzzzz", "eth4": "dddddd"}
	now := map[string]string{"eth1": "31", "eth2": "40", "eth4": "42"}

	// eth1 was made anew and nobody dealt with it, eth2 is another link now,
	// eth3 was removed, eth4 is new.
	want := map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth2": {"40", "zzzzzz"}, "eth4": {"42", "dddddd"}}
	if got := mergeEnds(recorded, now, links, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("a refresh must not hide an interface made anew: got %v", got)
	}
	want["eth1"] = LinkEnd{"31", "aaaaaa"}
	if got := mergeEnds(recorded, now, links, map[string]bool{"eth1": true}); !reflect.DeepEqual(got, want) {
		t.Errorf("an accepted interface takes its new index: got %v", got)
	}
	if got := mergeEnds(nil, now, links, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("a pod just configured is recorded as it is: got %v", got)
	}
	// Deleted and not made again yet: the old entry waits for the new index.
	if got := mergeEnds(recorded, map[string]string{}, map[string]string{"eth1": "aaaaaa", "eth9": "eeeeee"}, nil); !reflect.DeepEqual(got, map[string]LinkEnd{"eth1": {"12", "aaaaaa"}}) {
		t.Errorf("got %v", got)
	}
}

func TestReportsInterfaces(t *testing.T) {
	if !ReportsInterfaces(topologyWithRows(map[string]interface{}{"local_intf": "eth1", "ifindex": int64(7)})) {
		t.Error("a row with an index is a report")
	}
	if ReportsInterfaces(topologyWithRows(map[string]interface{}{"local_intf": "eth1"})) || ReportsInterfaces(nil) {
		t.Error("rows without an index, or no Topology, report nothing")
	}
}

func TestRecoveryInterfacesMode(t *testing.T) {
	for value, want := range map[string]string{"": "on", "report": "report", " Report ": "report", "off": "off", "false": "off", "0": "off", "anything": "on"} {
		t.Setenv(RecoveryInterfacesEnv, value)
		if got := RecoveryInterfacesMode(); got != want {
			t.Errorf("%q: got %s, want %s", value, got, want)
		}
	}
	t.Setenv(RecoveryInterfacesEnv, "")
	t.Setenv("KUBENDT_MESHNET_PATH", MeshnetPathStock)
	if RecoveryInterfacesMode() != "off" {
		t.Error("the forced stock passes delete the neighbours' ends: nothing to look at")
	}
}

func TestRecordIncomplete(t *testing.T) {
	topology := func(declared []string, rows ...map[string]interface{}) *unstructured.Unstructured {
		links := make([]interface{}, 0, len(declared))
		for _, iface := range declared {
			links = append(links, map[string]interface{}{"local_intf": iface, "uid": int64(1), "peer_pod": "h-0", "peer_intf": "eth1"})
		}
		status := make([]interface{}, 0, len(rows))
		for _, r := range rows {
			status = append(status, r)
		}
		return &unstructured.Unstructured{Object: map[string]interface{}{"spec": map[string]interface{}{"links": links}, "status": map[string]interface{}{"links": status}}}
	}
	rows := []map[string]interface{}{{"local_intf": "eth1", "ifindex": int64(12)}, {"local_intf": "eth2", "ifindex": int64(14)}, {"local_intf": "eth3"}}
	all := topology([]string{"eth1", "eth2", "eth3"}, rows...)
	if RecordIncomplete("eth1=12/aaaaaa,eth2=14/bbbbbb", "eth1=0,eth2=0", all) {
		t.Error("every reported interface is recorded, a failed row counts for nothing")
	}
	if !RecordIncomplete("eth1=12/aaaaaa", "eth1=0", all) || !RecordIncomplete("", "", all) || !RecordIncomplete("eth1=12;old", "", all) {
		t.Error("a reported interface the record lacks makes it incomplete")
	}
	if RecordIncomplete("eth1=12/aaaaaa", "eth1=0", topology([]string{"eth1"}, rows...)) {
		t.Error("a row that outlived its link is not one to record")
	}
	if RecordIncomplete("", "", topology([]string{"eth1"}, map[string]interface{}{"local_intf": "eth1"})) || RecordIncomplete("", "", nil) {
		t.Error("nothing reported, nothing to record: the stock Meshnet")
	}
}

func TestRecordIncompleteByCount(t *testing.T) {
	topology := func(index, remakes int64) *unstructured.Unstructured {
		row := map[string]interface{}{"local_intf": "eth1", "ifindex": index}
		if remakes > 0 {
			row["remakes"] = remakes
		}
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"spec":   map[string]interface{}{"links": []interface{}{map[string]interface{}{"local_intf": "eth1", "uid": int64(1), "peer_pod": "h-0", "peer_intf": "eth1"}}},
			"status": map[string]interface{}{"links": []interface{}{row}},
		}}
	}
	record := "eth1=12/aaaaaa"
	cases := []struct {
		name    string
		counts  string
		index   int64
		remakes int64
		want    bool
	}{
		{"the row's count, a daemon that counts none", "eth1=0", 12, 0, false},
		{"the row's count", "eth1=2", 12, 2, false},
		{"a record from before the count", "", 12, 0, true},
		{"taken off a row that was late", "eth1=0", 12, 1, true},
		{"of a row that started over since", "eth1=2", 12, 0, true},
		{"a making nobody dealt with is not brought up to date", "eth1=0", 31, 1, false},
		{"nor is one without its count", "", 31, 1, false},
	}
	for _, c := range cases {
		if got := RecordIncomplete(record, c.counts, topology(c.index, c.remakes)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRemakes(t *testing.T) {
	text := FormatRemakes(map[string]int{"eth2": 1, "eth1": 0})
	if text != "eth1=0,eth2=1" {
		t.Fatalf("got %q", text)
	}
	if got := ParseRemakes(" eth1=0 ,,broken,=3,eth4=,eth5=x,eth6=-1,eth2=1"); !reflect.DeepEqual(got, map[string]int{"eth1": 0, "eth2": 1}) {
		t.Fatalf("what does not parse must be left out, got %v", got)
	}
	if FormatRemakes(nil) != "" || len(ParseRemakes("")) != 0 {
		t.Error("no interface, no counts")
	}
}

func TestRemadeByCount(t *testing.T) {
	topology := func(peer string, rows ...map[string]interface{}) *unstructured.Unstructured {
		status := make([]interface{}, 0, len(rows))
		for _, r := range rows {
			status = append(status, r)
		}
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"spec":   map[string]interface{}{"links": []interface{}{map[string]interface{}{"local_intf": "eth1", "uid": int64(1), "peer_pod": peer, "peer_intf": "eth1"}}},
			"status": map[string]interface{}{"links": status},
		}}
	}
	row := func(index int64, remakes interface{}) map[string]interface{} {
		r := map[string]interface{}{"local_intf": "eth1", "ifindex": index}
		if remakes != nil {
			r["remakes"] = remakes
		}
		return r
	}
	link := linkSignatures(topology("h-0"))["eth1"]
	recorded := map[string]LinkEnd{"eth1": {"12", link}}
	cases := []struct {
		name    string
		counted map[string]int
		topo    *unstructured.Unstructured
		want    []string
	}{
		{"another index and a count above the recorded one", map[string]int{"eth1": 0}, topology("h-0", row(31, int64(1))), []string{"eth1"}},
		{"the count as the API's JSON gives it", map[string]int{"eth1": 1}, topology("h-0", row(31, float64(2))), []string{"eth1"}},
		{"under another link it is KubeNDT's change", map[string]int{"eth1": 0}, topology("h-9", row(31, int64(1))), nil},
		{"a count raised under the same index was before the record", map[string]int{"eth1": 0}, topology("h-0", row(12, int64(1))), nil},
		{"another index and the same count: the pod is asked", map[string]int{"eth1": 1}, topology("h-0", row(31, int64(1))), nil},
		{"a row that started over, then made again once: the pod is asked", map[string]int{"eth1": 2}, topology("h-0", row(31, int64(1))), nil},
		{"a record without its count: the pod is asked", map[string]int{}, topology("h-0", row(31, int64(1))), nil},
		{"a daemon that does not count: the pod is asked", map[string]int{"eth1": 0}, topology("h-0", row(31, nil)), nil},
		{"a row without an index says nothing", map[string]int{"eth1": 0}, topology("h-0", map[string]interface{}{"local_intf": "eth1", "remakes": int64(3)}), nil},
	}
	for _, c := range cases {
		if got := remadeByCount(recorded, c.counted, c.topo); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := remadeByCount(map[string]LinkEnd{"eth1": {"12", ""}}, map[string]int{"eth1": 0}, topology("h-0", row(31, int64(1)))); got != nil {
		t.Errorf("an entry without a link decides nothing: got %v", got)
	}
}

func TestCountsOf(t *testing.T) {
	// eth1 was made anew and nobody dealt with it, so its old entry stays;
	// eth2 is the interface the pod has; eth3 stays without ever a count.
	ends := map[string]LinkEnd{"eth1": {"12", "aaaaaa"}, "eth2": {"40", "bbbbbb"}, "eth3": {"16", "cccccc"}}
	now := map[string]string{"eth1": "31", "eth2": "40", "eth3": "50"}
	got := countsOf(ends, now, map[string]int{"eth1": 1, "eth2": 3, "eth3": 1}, map[string]int{"eth1": 0, "eth2": 1})
	if !reflect.DeepEqual(got, map[string]int{"eth1": 0, "eth2": 3}) {
		t.Errorf("an entry kept keeps its count, one written takes the row's: got %v", got)
	}
	// A daemon that counts none gives every written entry a zero.
	if got := countsOf(map[string]LinkEnd{"eth1": {"12", "aaaaaa"}}, map[string]string{"eth1": "12"}, map[string]int{}, nil); !reflect.DeepEqual(got, map[string]int{"eth1": 0}) {
		t.Errorf("got %v", got)
	}
}

func TestReportedOnly(t *testing.T) {
	got := reportedOnly(map[string]string{"eth1": "12", "eth2": "14"}, map[string]string{"eth1": "12"})
	if !reflect.DeepEqual(got, map[string]string{"eth1": "12"}) {
		t.Errorf("an interface whose row carries no index is not recorded yet, got %v", got)
	}
}

// With no cluster to exec in, only the daemon's count can give the verdict.
func TestRemadeInPodByCountAsksNoPod(t *testing.T) {
	oldDynamic, oldClientset := kubeclient.DynamicClient, kubeclient.Clientset
	t.Cleanup(func() { kubeclient.DynamicClient, kubeclient.Clientset = oldDynamic, oldClientset })
	kubeclient.Clientset = nil

	row := shownLink(1, "eth1", "up", "")
	row["ifindex"], row["remakes"] = int64(31), int64(1)
	obj := topology("s-0", []map[string]interface{}{specLink(1, "eth1")}, []map[string]interface{}{row}, "")
	kinds := map[schema.GroupVersionResource]string{TopologyGVR: "TopologyList"}
	kubeclient.DynamicClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds, obj)

	record := "eth1=12/" + linkSignatures(obj)["eth1"]
	got, err := RemadeInPod(obj.GetNamespace(), "s-0", record, "eth1=0")
	if err != nil || !reflect.DeepEqual(got, []string{"eth1"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
