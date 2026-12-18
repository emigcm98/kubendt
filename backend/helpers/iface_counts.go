package helpers

import (
	"context"
	"fmt"
	"strconv"

	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// IfaceCountsConfigMapName is the well-known name of the kubendt-internal
// ConfigMap that holds the per-pod expected dataplane interface counts. It
// is mounted read-only at /etc/kubendt/iface-counts/ inside every guest pod
// (see CreateNetworkStatefulSet). The image's entrypoint reads the file whose
// name matches the pod's own hostname (StatefulSet guarantees hostname ==
// pod name) and waits until pod-side veths reach that count before
// snapshotting them and starting its guest.
//
// Why a separate ConfigMap from the user-facing file-manager ones:
//   - This one is kubendt's own internal state, users never touch it.
//   - The naming + labels (kubendt/internal=true, managed-by=kubendt-backend)
//     make it trivially filterable so it doesn't visually collide with
//     namespace file-manager ConfigMaps in kubectl listings.
//   - Pods mount it with Optional=true so a missing ConfigMap doesn't block
//     them; the entrypoint falls back to a fixed sleep in that case.
const IfaceCountsConfigMapName = "kubendt-internal-iface-counts"

// ifaceCountsConfigMaps is a variable so the tests can hand it a fake clientset.
var ifaceCountsConfigMaps = func(namespace string) corev1client.ConfigMapInterface {
	return kubeclient.Clientset.CoreV1().ConfigMaps(namespace)
}

// UpdateIfaceCountsConfigMap writes how many data interfaces each guest pod
// waits for before it starts its guest, read from the Topology objects. A lab
// with no guest pod carries no such object, so the one it had is deleted.
//
// nodes says which nodes are guests. It comes from the caller because deploy
// and modify publish the counts before the StatefulSets exist.
func UpdateIfaceCountsConfigMap(namespace string, nodes []types.NodeSpec) error {
	guests := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if n.IsGuest() {
			guests[n.Name] = true
		}
	}
	if len(guests) == 0 {
		return DeleteIfaceCountsConfigMap(namespace)
	}

	topologies, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("could not list topologies: %w", err)
	}

	data := make(map[string]string)
	for _, item := range topologies.Items {
		podName := item.GetName()
		base, _, ok := SplitIndexedPodName(podName)
		if !ok {
			base = podName
		}
		if !guests[base] {
			continue
		}
		linkCount, err := readLinkCountFromTopology(&item)
		if err != nil {
			// Skip pods with malformed CRDs rather than failing the whole
			// update; the entrypoint will fall back to its fixed sleep.
			continue
		}
		data[podName] = strconv.Itoa(linkCount)
	}
	// A VM with no links still has its row, a 0, so no rows is no VM pod.
	if len(data) == 0 {
		return DeleteIfaceCountsConfigMap(namespace)
	}

	desired := &v1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      IfaceCountsConfigMapName,
			Namespace: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "kubendt-backend",
				"kubendt/internal":             "true",
			},
		},
		Data: data,
	}

	existing, err := ifaceCountsConfigMaps(namespace).Get(context.TODO(), IfaceCountsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err := ifaceCountsConfigMaps(namespace).Create(context.TODO(), desired, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("could not create %s ConfigMap: %w", IfaceCountsConfigMapName, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not read %s ConfigMap: %w", IfaceCountsConfigMapName, err)
	}

	existing.Labels = desired.Labels
	existing.Data = desired.Data
	if _, err := ifaceCountsConfigMaps(namespace).Update(context.TODO(), existing, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("could not update %s ConfigMap: %w", IfaceCountsConfigMapName, err)
	}
	return nil
}

// DeleteIfaceCountsConfigMap removes the counts, when the topology is cleared
// or its last VM goes. One that is not there is no error.
func DeleteIfaceCountsConfigMap(namespace string) error {
	err := ifaceCountsConfigMaps(namespace).Delete(context.TODO(), IfaceCountsConfigMapName, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("could not delete %s ConfigMap: %w", IfaceCountsConfigMapName, err)
	}
	return nil
}

// readLinkCountFromTopology returns len(spec.links) for a Topology CRD,
// tolerating missing fields by treating them as zero links.
func readLinkCountFromTopology(item *unstructured.Unstructured) (int, error) {
	spec, ok := item.Object["spec"].(map[string]interface{})
	if !ok {
		return 0, nil
	}
	links, ok := spec["links"].([]interface{})
	if !ok {
		return 0, nil
	}
	return len(links), nil
}
