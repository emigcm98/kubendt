package helpers

import (
	"errors"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// The pod is written by others while the toolbox goes in (its stamp, its
// status), so the update of the pod as read can conflict.
func TestInjectToolboxRetriesOnConflict(t *testing.T) {
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "r-0", Namespace: "lab"}, Spec: v1.PodSpec{Containers: []v1.Container{{Name: "main"}}}}
	inject := func(fail func(call int) error) (name string, calls int, got *v1.Pod, err error) {
		cs := fake.NewClientset(pod.DeepCopy())
		cs.PrependReactor("update", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if action.GetSubresource() != "ephemeralcontainers" {
				return false, nil, nil
			}
			calls++
			if e := fail(calls); e != nil {
				return true, nil, e
			}
			got = action.(k8stesting.UpdateAction).GetObject().(*v1.Pod)
			return true, got, nil
		})
		name, err = injectToolboxInto(cs.CoreV1().Pods("lab"), "lab", "r-0")
		return
	}
	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, "r-0", errors.New("the object has been modified"))

	name, calls, got, err := inject(func(call int) error {
		if call == 1 {
			return conflict
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("a conflict must be tried again: %d call(s), err %v", calls, err)
	}
	if len(got.Spec.EphemeralContainers) != 1 || got.Spec.EphemeralContainers[0].Name != name {
		t.Errorf("one toolbox under the name returned, got %v", got.Spec.EphemeralContainers)
	}

	if _, calls, _, err = inject(func(int) error { return conflict }); err == nil || calls < 2 || !strings.Contains(err.Error(), "could not inject the toolbox") {
		t.Errorf("a conflict that stays ends in the error, after several tries: %d call(s), err %v", calls, err)
	}
	if _, calls, _, err = inject(func(int) error { return errors.New("forbidden") }); err == nil || calls != 1 {
		t.Errorf("another error is not tried again: %d call(s), err %v", calls, err)
	}
	if _, err = injectToolboxInto(fake.NewClientset().CoreV1().Pods("lab"), "lab", "r-0"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("no pod: %v", err)
	}
}
