package helpers

import (
	"encoding/json"
	"testing"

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
	if err := json.Unmarshal(stampPatch("uid-1", "2"), &got); err != nil {
		t.Fatal(err)
	}
	if got.Metadata.UID != "uid-1" || got.Metadata.Annotations[PodStampAnnotation] != "2" || len(got.Metadata.Annotations) != 1 {
		t.Errorf("patch %+v", got.Metadata)
	}
}
