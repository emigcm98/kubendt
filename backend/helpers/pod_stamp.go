package helpers

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"sync"
	"time"

	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// A pod's stamp says whether KubeNDT put its configuration on this pod: an
// annotation on the pod itself, so a pod Kubernetes makes anew is born
// without one. Its value is "applying" while that is under way, "failed"
// when it did not end well, and otherwise the restart count of the main
// container at the time, a process that restarts in place being another way
// of losing what was applied.
const (
	PodStampAnnotation = "kubendt/applied"
	PodStampApplying   = "applying"
	PodStampFailed     = "failed"
	// What StampOf answers for a pod with a count for a stamp.
	PodStampApplied = "applied"
)

// StampOf reads a pod's stamp: its state, empty for a pod without one, and
// for an applied one the restart count it was stamped at.
func StampOf(pod *v1.Pod) (state string, restarts int) {
	switch value := pod.Annotations[PodStampAnnotation]; value {
	case "":
		return "", 0
	case PodStampApplying, PodStampFailed:
		return value, 0
	default:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return "", 0
		}
		return PodStampApplied, n
	}
}

// stampPatch writes the stamp on the pod with that UID alone, so a pod
// recreated meanwhile under the same name is never stamped by mistake.
func stampPatch(uid k8stypes.UID, value string) []byte {
	patch, _ := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"uid": string(uid), "annotations": map[string]string{PodStampAnnotation: value}},
	})
	return patch
}

// StampedPod is one pod as it was when read: its stamps go to that pod alone,
// and its applied stamp carries the restart count it had then, so a pod
// replaced meanwhile is never stamped for work done on another, and a
// container that restarted during the work shows.
type StampedPod struct {
	Namespace string
	Name      string
	UID       k8stypes.UID
	Restarts  int
}

// IdentifyPod reads the pod to stamp. nil when it cannot be read, which
// every stamp then takes as nothing to do.
func IdentifyPod(namespace, podName string) *StampedPod {
	if kubeclient.Clientset == nil {
		return nil
	}
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
	if err != nil || len(pod.Spec.Containers) == 0 {
		return nil
	}
	return &StampedPod{Namespace: namespace, Name: podName, UID: pod.UID, Restarts: mainRestarts(pod)}
}

// Stamp writes a state on the pod, a few times over when the write fails: a
// stamp left behind says something that is no longer true. A pod that is
// gone or was replaced ends it at once.
func (p *StampedPod) Stamp(value string) {
	if p == nil {
		return
	}
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		_, err = kubeclient.Clientset.CoreV1().Pods(p.Namespace).Patch(context.TODO(), p.Name, k8stypes.MergePatchType, stampPatch(p.UID, value), metav1.PatchOptions{})
		if err == nil || apierrors.IsNotFound(err) || apierrors.IsConflict(err) || apierrors.IsInvalid(err) {
			break
		}
	}
	if err != nil {
		log.Printf("⚠️ Could not stamp %s/%s as %s: %v", p.Namespace, p.Name, value, err)
	}
}

// Applied stamps the pod as carrying its configuration.
func (p *StampedPod) Applied() {
	if p != nil {
		p.Stamp(strconv.Itoa(p.Restarts))
	}
}

// StampApplied marks as carrying their configuration the named pods that
// have no stamp yet, each at its main container's restart count: the pods an
// operation made and replayed nothing on. One list, then a patch per pod.
func StampApplied(namespace string, podNames []string) {
	if len(podNames) == 0 || kubeclient.Clientset == nil {
		return
	}
	list, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		log.Printf("⚠️ Could not list the pods of %s to stamp them: %v", namespace, err)
		return
	}
	wanted := make(map[string]bool, len(podNames))
	for _, n := range podNames {
		wanted[n] = true
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for i := range list.Items {
		pod := &list.Items[i]
		if !wanted[pod.Name] || pod.DeletionTimestamp != nil || len(pod.Spec.Containers) == 0 || pod.Annotations[PodStampAnnotation] != "" {
			continue
		}
		id := &StampedPod{Namespace: namespace, Name: pod.Name, UID: pod.UID, Restarts: mainRestarts(pod)}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			id.Applied()
		}()
	}
	wg.Wait()
}
