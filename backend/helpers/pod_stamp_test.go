package helpers

import (
	"encoding/json"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestStampOf(t *testing.T) {
	pod := func(value string) *v1.Pod {
		p := &v1.Pod{}
		if value != "-" {
			p.Annotations = map[string]string{PodStampAnnotation: value}
		}
		return p
	}
	for value, want := range map[string]struct {
		state    string
		restarts int
	}{
		"-":        {"", 0},
		"":         {"", 0},
		"applying": {PodStampApplying, 0},
		"failed":   {PodStampFailed, 0},
		"0":        {PodStampApplied, 0},
		"3":        {PodStampApplied, 3},
		"-1":       {"", 0},
		"soon":     {"", 0},
	} {
		if state, restarts := StampOf(pod(value)); state != want.state || restarts != want.restarts {
			t.Errorf("%q: got %q %d", value, state, restarts)
		}
	}
}

// The patch names the pod's UID, so the API server refuses it for a pod
// recreated under the same name.
func TestStampPatch(t *testing.T) {
	var got struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	if err := json.Unmarshal(stampPatch("uid-1", "applying", ""), &got); err != nil {
		t.Fatal(err)
	}
	if got.Metadata.UID != "uid-1" || got.Metadata.Annotations[PodStampAnnotation] != "applying" || len(got.Metadata.Annotations) != 1 {
		t.Errorf("patch %+v", got.Metadata)
	}
	// An applied stamp says which sandbox it was written in.
	got.Metadata = metav1.ObjectMeta{}
	_ = json.Unmarshal(stampPatch("uid-1", "2", "2026-11-29T15:17:31Z"), &got)
	if got.Metadata.Annotations[PodStampAnnotation] != "2" || got.Metadata.Annotations[PodSandboxAnnotation] != "2026-11-29T15:17:31Z" {
		t.Errorf("applied patch %+v", got.Metadata)
	}
}

// A pod whose sandbox was made anew keeps its UID and loses its netns: only
// the sandbox's own time tells.
func TestSameSandbox(t *testing.T) {
	made := time.Date(2026, 11, 29, 15, 17, 31, 0, time.UTC)
	pod := func(stamped string, sandboxAt time.Time, reported bool) *v1.Pod {
		p := &v1.Pod{}
		if stamped != "" {
			p.Annotations = map[string]string{PodSandboxAnnotation: stamped}
		}
		if reported {
			p.Status.Conditions = []v1.PodCondition{{Type: v1.PodReadyToStartContainers, Status: v1.ConditionTrue, LastTransitionTime: metav1.NewTime(sandboxAt)}}
		}
		return p
	}
	if got := SandboxMarker(pod("", made, true)); got != "2026-11-29T15:17:31Z" {
		t.Errorf("marker %q", got)
	}
	for name, c := range map[string]struct {
		pod  *v1.Pod
		want bool
	}{
		"the sandbox it was stamped in":     {pod("2026-11-29T15:17:31Z", made, true), true},
		"a sandbox made later":              {pod("2026-11-29T15:17:31Z", made.Add(11*time.Second), true), false},
		"a stamp from before the marker":    {pod("", made, true), false},
		"a cluster that reports no sandbox": {pod("2026-11-29T15:17:31Z", made, false), false},
	} {
		if got := SameSandbox(c.pod); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
