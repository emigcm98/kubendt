package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxhost"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/drivers/drivers/linuxswitch"
	"kubendt/drivers/drivers/ovs"
	"kubendt/drivers/drivers/p4bmv2"
	"kubendt/drivers/drivers/vyos"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"

	coordinationv1 "k8s.io/api/coordination/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func recoveryPod(name, stamp string, ready bool) *v1.Pod {
	return recoveryPodAt(name, stamp, ready, 0)
}

// recoveryPodAt is a pod whose main container restarted that many times.
func recoveryPodAt(name, stamp string, ready bool, restarts int32) *v1.Pod {
	status := v1.ConditionFalse
	if ready {
		status = v1.ConditionTrue
	}
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: k8stypes.UID("uid-" + name)},
		Spec:       v1.PodSpec{Containers: []v1.Container{{Name: "main"}}},
		Status: v1.PodStatus{
			Conditions:        []v1.PodCondition{{Type: v1.PodReady, Status: status}},
			ContainerStatuses: []v1.ContainerStatus{{Name: "main", RestartCount: restarts}},
		},
	}
	if stamp != "" {
		pod.Annotations = map[string]string{helpers.PodStampAnnotation: stamp}
	}
	return pod
}

func TestRecoveryTasks(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	seen := map[k8stypes.UID]time.Time{}
	wait := map[string]time.Time{}
	going := recoveryPod("going-0", "", true)
	going.DeletionTimestamp = &metav1.Time{Time: t0}
	pods := []*v1.Pod{
		recoveryPod("fine-0", "0", true),
		recoveryPodAt("restarted-0", "2", true, 2),
		recoveryPod("new-0", "", true),
		recoveryPod("booting-0", "", false),
		recoveryPod("half-0", helpers.PodStampApplying, true),
		recoveryPod("gaveup-0", helpers.PodStampFailed, true),
		going,
	}
	// booting-vm-0 loses its state, the rest are taken for nodes that keep it.
	keeps := func(pod *v1.Pod) bool { return pod.Name != "booting-vm-0" }
	names := func(tasks []recoveryTask) string {
		out := ""
		for _, t := range tasks {
			out += t.Pod + ":" + t.Kind + " "
		}
		return out
	}

	// First sight of a Ready pod without a stamp only starts its clock. One
	// left applying is always handed over, the worker checks its claim.
	if got := names(recoveryTasks("lab", pods, t0, seen, wait, keeps, nil)); got != "half-0:recreate " {
		t.Errorf("first sweep: %q", got)
	}
	if _, ok := seen["uid-new-0"]; !ok || len(seen) != 1 {
		t.Errorf("clocks after the first sweep: %v", seen)
	}
	// Still inside the settle time.
	if got := names(recoveryTasks("lab", pods, t0.Add(recoverySettle-time.Second), seen, wait, keeps, nil)); got != "half-0:recreate " {
		t.Errorf("inside the settle time: %q", got)
	}
	// Settled: recovered, with the pods that carry a stamp, are not Ready or
	// are going left alone.
	if got := names(recoveryTasks("lab", pods, t0.Add(recoverySettle), seen, wait, keeps, nil)); got != "half-0:recreate new-0:recover " {
		t.Errorf("settled: %q", got)
	}
	// After a failed try it waits.
	wait["lab/new-0"] = t0.Add(time.Minute)
	if got := names(recoveryTasks("lab", pods, t0.Add(30*time.Second), seen, wait, keeps, nil)); got != "half-0:recreate " {
		t.Errorf("inside the wait after a failure: %q", got)
	}
	if got := names(recoveryTasks("lab", pods, t0.Add(2*time.Minute), seen, wait, keeps, nil)); got != "half-0:recreate new-0:recover " {
		t.Errorf("after the wait: %q", got)
	}
	// A container that restarted in place since the stamp, the pod being the same.
	// One that loses its state is handed over whether or not it is Ready
	// again, it is recreated with nothing to wait for. One that keeps it
	// waits to be Ready: a host in a crash loop is nobody's to work on.
	bounced := []*v1.Pod{recoveryPodAt("bounced-0", "0", true, 1), recoveryPodAt("booting-vm-0", "0", false, 2), recoveryPodAt("same-0", "1", true, 1),
		recoveryPodAt("looping-host-0", "0", false, 5)}
	clocks := map[k8stypes.UID]time.Time{}
	recoveryTasks("lab", bounced, t0, clocks, wait, keeps, nil)
	if got := names(recoveryTasks("lab", bounced, t0.Add(recoverySettle), clocks, wait, keeps, nil)); got != "booting-vm-0:restarted bounced-0:restarted " {
		t.Errorf("restarted in place: %q", got)
	}
	// A pod that stops being Ready loses its clock, one stamped meanwhile too.
	pods[2] = recoveryPod("new-0", "", false)
	recoveryTasks("lab", pods, t0.Add(3*time.Minute), seen, wait, keeps, nil)
	if len(seen) != 0 {
		t.Errorf("clocks after the pod stopped being Ready: %v", seen)
	}
}

func TestRecoveryEnabled(t *testing.T) {
	for value, want := range map[string]bool{"": true, "on": true, "true": true, "off": false, "OFF": false, "false": false, "0": false, " no ": false} {
		t.Setenv(RecoveryEnv, value)
		if got := RecoveryEnabled(); got != want {
			t.Errorf("%q: got %v", value, got)
		}
	}
}

// Which path a recovery takes, and when it waits instead.
func TestRecoveryMeshnet(t *testing.T) {
	fork := MeshnetStatus{State: "ok", Flavour: helpers.MeshnetFork, CRD: helpers.MeshnetCRDFork, Support: helpers.MeshnetDevelopment, Images: []MeshnetImage{{Image: "m", Nodes: 3}}}
	degraded := fork
	degraded.State = "degraded"
	upgrading := degraded
	upgrading.Images = []MeshnetImage{{Image: "m", Nodes: 2}, {Image: "n", Nodes: 1}}
	stock := MeshnetStatus{State: "ok", Flavour: helpers.MeshnetStock, CRD: helpers.MeshnetCRDStock, Support: helpers.MeshnetSupported, Images: []MeshnetImage{{Image: "s", Nodes: 3}}}
	stockDegraded := stock
	stockDegraded.State = "degraded"
	daemons := map[string]string{"w1": "running", "w2": "not-running"}
	for name, c := range map[string]struct {
		m      MeshnetStatus
		node   string
		forced bool
		path   string
		ready  bool
	}{
		"fork, all ready":                         {fork, "w1", false, helpers.MeshnetPathFork, true},
		"fork, a worker down, the pod on another": {degraded, "w1", false, helpers.MeshnetPathFork, true},
		"fork, the pod's own daemon down":         {degraded, "w2", false, helpers.MeshnetPathFork, false},
		"fork, a node with no daemon":             {degraded, "w3", false, helpers.MeshnetPathFork, false},
		"fork, two images while it upgrades":      {upgrading, "w1", false, helpers.MeshnetPathStock, false},
		"fork, the stock path forced":             {fork, "w1", true, helpers.MeshnetPathStock, true},
		"stock, all ready":                        {stock, "w1", false, helpers.MeshnetPathStock, true},
		"stock, a worker down":                    {stockDegraded, "w1", false, helpers.MeshnetPathStock, false},
	} {
		m, ready := recoveryMeshnet(c.m, daemons, c.node, c.forced)
		if m.Path != c.path || ready != c.ready {
			t.Errorf("%s: got %s %v, want %s %v", name, m.Path, ready, c.path, c.ready)
		}
	}
}

// Which nodes still carry their configuration after their container restarted.
func TestKeepsItsState(t *testing.T) {
	keeper := linuxhost.NewHostDriver()
	loser := frr.NewFRRRouterDriver()
	op := func(kind string) helpers.PersistedDriverOperation {
		return helpers.PersistedDriverOperation{ActionType: kind}
	}
	for name, c := range map[string]struct {
		driver any
		ops    []helpers.PersistedDriverOperation
		want   bool
	}{
		"a host with routes and addresses": {keeper, []helpers.PersistedDriverOperation{op("set_default_route"), op("set_ip")}, true},
		"a host with no history":           {keeper, nil, true},
		"a Linux router that runs tayga":   {linuxrouter.NewLinuxRouterDriver(), []helpers.PersistedDriverOperation{op("enable_snat"), op("nat64_enable")}, false},
		"a host with a custom command":     {keeper, []helpers.PersistedDriverOperation{op("custom")}, false},
		"the type only in the action":      {keeper, []helpers.PersistedDriverOperation{{Action: types.ActionEntry{Type: "custom"}}}, false},
		"FRR, whatever its history":        {loser, nil, false},
		"an OVS switch":                    {ovs.NewOpenVSwitchDriver(), nil, false},
		"a P4 switch":                      {p4bmv2.NewP4SwitchDriver(), nil, false},
		"a VyOS VM":                        {vyos.NewVyOSRouterDriver(), nil, false},
		"a Linux bridge":                   {linuxswitch.NewLinuxSwitchDriver(), []helpers.PersistedDriverOperation{op("setup_bridge")}, true},
		"no driver":                        {nil, nil, false},
	} {
		if got := keepsItsState(c.driver, c.ops); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// A pod is recreated a few times in a while for a restarted container, no more.
func TestRecentRecreations(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	if kept, ok := recentRecreations(nil, now); !ok || len(kept) != 0 {
		t.Errorf("none before: %v %v", kept, ok)
	}
	two := []time.Time{ago(5 * time.Minute), ago(time.Minute)}
	if kept, ok := recentRecreations(two, now); !ok || len(kept) != 2 {
		t.Errorf("two in the window: %v %v", kept, ok)
	}
	three := append([]time.Time{ago(8 * time.Minute)}, two...)
	if kept, ok := recentRecreations(three, now); ok || len(kept) != 3 {
		t.Errorf("three in the window: %v %v", kept, ok)
	}
	// The old ones fall out of the window and it is allowed again.
	old := []time.Time{ago(time.Hour), ago(30 * time.Minute), ago(11 * time.Minute), ago(time.Minute)}
	if kept, ok := recentRecreations(old, now); !ok || len(kept) != 1 {
		t.Errorf("old ones forgotten: %v %v", kept, ok)
	}
}

// A stamped pod whose daemon reports another interface than the recorded one
// is handed over once it has been seen so for a moment, and only while Ready:
// the worker then asks the pod itself.
func TestRecoveryTasksRewired(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	seen := map[k8stypes.UID]time.Time{}
	keeps := func(*v1.Pod) bool { return true }
	rewired := func(pod *v1.Pod) bool { return strings.HasPrefix(pod.Name, "rewired") }
	pods := []*v1.Pod{recoveryPod("fine-0", "0", true), recoveryPod("rewired-0", "0", true), recoveryPod("rewired-down-0", "0", false)}
	if tasks := recoveryTasks("lab", pods, t0, seen, map[string]time.Time{}, keeps, rewired); len(tasks) != 0 {
		t.Fatalf("handed over at first sight: %v", tasks)
	}
	tasks := recoveryTasks("lab", pods, t0.Add(recoverySettle), seen, map[string]time.Time{}, keeps, rewired)
	if len(tasks) != 1 || tasks[0].Pod != "rewired-0" || tasks[0].Kind != recoveryRewired {
		t.Fatalf("got %v, want rewired-0 alone", tasks)
	}
	// A container that restarted is that case first, whatever its interfaces.
	bounced := []*v1.Pod{recoveryPodAt("rewired-1", "0", true, 1)}
	recoveryTasks("lab", bounced, t0, seen, map[string]time.Time{}, keeps, rewired)
	if tasks := recoveryTasks("lab", bounced, t0.Add(recoverySettle), seen, map[string]time.Time{}, keeps, rewired); len(tasks) != 1 || tasks[0].Kind != recoveryRestarted {
		t.Fatalf("got %v, want it taken as restarted", tasks)
	}
}

func TestRecoveryInterfacesMode(t *testing.T) {
	for value, want := range map[string]string{"": "on", "report": "report", " Report ": "report", "off": "off", "0": "off", "false": "off", "anything": "on"} {
		t.Setenv(RecoveryInterfacesEnv, value)
		if got := recoveryInterfaces(); got != want {
			t.Errorf("%q: got %q, want %q", value, got, want)
		}
	}
}

// A deploy stamps its pods and then lets go of the lock, and a sweep that read
// them a moment before still has them as tasks. The API here is that moment:
// the pod reads as stamped once the lock has been seen free. None of it may
// take the lock or a claim, the request that follows the deploy would be
// refused for nothing.
func TestRecoveryLeavesAPodStampedSinceAlone(t *testing.T) {
	pod := recoveryPod("a-0", "", true)
	pod.TypeMeta = metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}
	var mu sync.Mutex
	var writes []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method != http.MethodGet:
			writes = append(writes, r.Method+" "+r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/pods/a-0"):
			_ = json.NewEncoder(w).Encode(pod)
		case strings.HasSuffix(r.URL.Path, "/leases"):
			_ = json.NewEncoder(w).Encode(coordinationv1.LeaseList{TypeMeta: metav1.TypeMeta{Kind: "LeaseList", APIVersion: "coordination.k8s.io/v1"}})
		default:
			// The lock, gone: the deploy has ended and its pods are stamped.
			pod.Annotations = map[string]string{helpers.PodStampAnnotation: "0"}
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	prev := kubeclient.Clientset
	kubeclient.Clientset = cs
	t.Cleanup(func() { kubeclient.Clientset = prev })

	w := newRecoveryWatcher()
	w.work(t.Context(), "lab", []recoveryTask{{Pod: "a-0", UID: pod.UID, Kind: recoveryRecover}})
	mu.Lock()
	defer mu.Unlock()
	if len(writes) > 0 {
		t.Errorf("a pod with nothing to recover was locked or claimed: %v", writes)
	}
}

func TestRecoveryTaskStands(t *testing.T) {
	task := func(pod *v1.Pod, kind string) recoveryTask {
		return recoveryTask{Pod: pod.Name, UID: pod.UID, Kind: kind}
	}
	gone := recoveryPod("gone-0", "", true)
	gone.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	another := recoveryPod("new-0", "", true)
	another.UID = "another"
	cases := []struct {
		name string
		pod  *v1.Pod
		task recoveryTask
		want bool
	}{
		{"recreated and Ready", recoveryPod("new-0", "", true), task(recoveryPod("new-0", "", true), recoveryRecover), true},
		{"recreated, not Ready yet", recoveryPod("new-0", "", false), task(recoveryPod("new-0", "", false), recoveryRecover), false},
		{"stamped since the sweep", recoveryPod("new-0", "0", true), task(recoveryPod("new-0", "", true), recoveryRecover), false},
		{"restarted in place", recoveryPodAt("up-0", "0", true, 1), task(recoveryPodAt("up-0", "0", true, 1), recoveryRestarted), true},
		{"an interface made anew", recoveryPod("up-0", "0", true), task(recoveryPod("up-0", "0", true), recoveryRewired), true},
		{"left half configured", recoveryPod("half-0", helpers.PodStampApplying, true), task(recoveryPod("half-0", "", true), recoveryRecreate), true},
		{"given up on", recoveryPod("bad-0", helpers.PodStampFailed, true), task(recoveryPod("bad-0", "", true), recoveryRecover), false},
		{"being deleted", gone, task(gone, recoveryRecover), false},
		{"another pod under the name", another, task(recoveryPod("new-0", "", true), recoveryRecover), false},
		{"not there", nil, recoveryTask{Pod: "new-0", UID: "uid-new-0", Kind: recoveryRecover}, false},
	}
	for _, c := range cases {
		if got := c.task.stands(c.pod); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
