package handlers

import (
	"testing"
	"time"

	"kubendt/helpers"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

func recoveryPod(name, stamp string, ready bool) *v1.Pod {
	status := v1.ConditionFalse
	if ready {
		status = v1.ConditionTrue
	}
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: k8stypes.UID("uid-" + name)},
		Spec:       v1.PodSpec{Containers: []v1.Container{{Name: "main"}}},
		Status:     v1.PodStatus{Conditions: []v1.PodCondition{{Type: v1.PodReady, Status: status}}},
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
		recoveryPod("restarted-0", "2", true),
		recoveryPod("new-0", "", true),
		recoveryPod("booting-0", "", false),
		recoveryPod("half-0", helpers.PodStampApplying, true),
		recoveryPod("gaveup-0", helpers.PodStampFailed, true),
		going,
	}
	names := func(tasks []recoveryTask) string {
		out := ""
		for _, t := range tasks {
			out += t.Pod + ":" + t.Kind + " "
		}
		return out
	}

	// First sight of a Ready pod without a stamp only starts its clock. One
	// left applying is always handed over, the worker checks its claim.
	if got := names(recoveryTasks("lab", pods, t0, seen, wait)); got != "half-0:recreate " {
		t.Errorf("first sweep: %q", got)
	}
	if _, ok := seen["uid-new-0"]; !ok || len(seen) != 1 {
		t.Errorf("clocks after the first sweep: %v", seen)
	}
	// Still inside the settle time.
	if got := names(recoveryTasks("lab", pods, t0.Add(recoverySettle-time.Second), seen, wait)); got != "half-0:recreate " {
		t.Errorf("inside the settle time: %q", got)
	}
	// Settled: recovered, with the pods that carry a stamp, are not Ready or
	// are going left alone.
	if got := names(recoveryTasks("lab", pods, t0.Add(recoverySettle), seen, wait)); got != "half-0:recreate new-0:recover " {
		t.Errorf("settled: %q", got)
	}
	// After a failed try it waits.
	wait["lab/new-0"] = t0.Add(time.Minute)
	if got := names(recoveryTasks("lab", pods, t0.Add(30*time.Second), seen, wait)); got != "half-0:recreate " {
		t.Errorf("inside the wait after a failure: %q", got)
	}
	if got := names(recoveryTasks("lab", pods, t0.Add(2*time.Minute), seen, wait)); got != "half-0:recreate new-0:recover " {
		t.Errorf("after the wait: %q", got)
	}
	// A pod that stops being Ready loses its clock, one stamped meanwhile too.
	pods[2] = recoveryPod("new-0", "", false)
	recoveryTasks("lab", pods, t0.Add(3*time.Minute), seen, wait)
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
