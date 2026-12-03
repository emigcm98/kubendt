package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// What the recovery of pods Kubernetes recreated keeps in the cluster, next
// to the stamp of each pod.
const (
	// RecoveryAdoptedAnnotation marks a namespace whose pods were taken as
	// configured once, when the recovery first saw it: from then on a pod
	// without a stamp there was recreated behind KubeNDT's back.
	RecoveryAdoptedAnnotation = "kubendt/recovery-adopted"
	// RecoveryErrorAnnotation is why the recovery of a pod gave up, on the pod.
	RecoveryErrorAnnotation = "kubendt/recovery-error"
)

// RecoveryAdopted says whether the namespace carries the adoption mark.
func RecoveryAdopted(ns *v1.Namespace) bool {
	return ns.Annotations[RecoveryAdoptedAnnotation] != ""
}

// MarkRecoveryAdopted puts the adoption mark on a namespace. A namespace
// KubeNDT makes, or deploys into, is marked at once: every pod it gets is
// stamped by the operation that makes it.
func MarkRecoveryAdopted(namespace string) error {
	if kubeclient.Clientset == nil {
		return nil
	}
	patch, _ := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"annotations": map[string]string{RecoveryAdoptedAnnotation: time.Now().UTC().Format(time.RFC3339)}},
	})
	_, err := kubeclient.Clientset.CoreV1().Namespaces().Patch(context.TODO(), namespace, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// EnsureRecoveryAdopted marks a namespace that is not marked yet, for an
// operation that is about to make all its pods.
func EnsureRecoveryAdopted(namespace string) {
	if kubeclient.Clientset == nil {
		return
	}
	ns, err := kubeclient.Clientset.CoreV1().Namespaces().Get(context.TODO(), namespace, metav1.GetOptions{})
	if err != nil || RecoveryAdopted(ns) {
		return
	}
	if err := MarkRecoveryAdopted(namespace); err != nil {
		applog.Warnf("Could not mark %s as adopted by the recovery: %v", namespace, err)
	}
}

// PodClaims are the claims in force in a namespace, by pod, in one read.
func PodClaims(namespace string) (map[string]*NamespaceOperationLock, error) {
	list, err := leases(namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/kind=claim"})
	if err != nil {
		return nil, fmt.Errorf("could not read the pod claims of %s: %w", namespace, err)
	}
	now := lockNow().UTC()
	out := map[string]*NamespaceOperationLock{}
	for i := range list.Items {
		l := &list.Items[i]
		if pod, ok := strings.CutPrefix(l.Name, podClaimPrefix); ok && !leaseExpired(l, now) {
			out[pod] = lockOf(l)
		}
	}
	return out, nil
}

// SetRecoveryError leaves on the pod why its recovery gave up, or clears it.
func (p *StampedPod) SetRecoveryError(reason string) {
	if p == nil {
		return
	}
	var value interface{}
	if reason != "" {
		if len(reason) > 500 {
			reason = reason[:500]
		}
		value = reason
	}
	patch, _ := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"uid": string(p.UID), "annotations": map[string]interface{}{RecoveryErrorAnnotation: value}},
	})
	if _, err := kubeclient.Clientset.CoreV1().Pods(p.Namespace).Patch(context.TODO(), p.Name, k8stypes.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		applog.Warnf("Could not note the recovery's outcome on %s/%s: %v", p.Namespace, p.Name, err)
	}
}

// RecordPodEvent writes a Kubernetes Event on a pod, so `kubectl describe`
// and the namespace's events tell what the recovery did. Never fatal: the
// backend may lack the right to create events.
func RecordPodEvent(pod *StampedPod, eventType, reason, message string) {
	if pod == nil || kubeclient.Clientset == nil {
		return
	}
	now := metav1.NewTime(time.Now())
	ev := &v1.Event{
		ObjectMeta:     metav1.ObjectMeta{GenerateName: pod.Name + ".", Namespace: pod.Namespace},
		InvolvedObject: v1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID, APIVersion: "v1"},
		Type:           eventType,
		Reason:         reason,
		Message:        message,
		Source:         v1.EventSource{Component: "kubendt-backend"},
		FirstTimestamp: now,
		LastTimestamp:  now,
		Count:          1,
	}
	if _, err := kubeclient.Clientset.CoreV1().Events(pod.Namespace).Create(context.TODO(), ev, metav1.CreateOptions{}); err != nil {
		applog.Warnf("Could not write the event %s on %s/%s: %v", reason, pod.Namespace, pod.Name, err)
	}
}
