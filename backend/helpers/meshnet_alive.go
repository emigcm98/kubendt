package helpers

import (
	"context"

	"kubendt/kubeclient"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// MeshnetAlive says which pods of a namespace the stock Meshnet holds as
// alive: those whose Topology status carries the address and the network
// namespace its plugin wrote when the pod's sandbox was made. A pod deployed
// with no link had no Topology then, so it is not, however long it has run:
// its neighbour's plugin takes it for a pod still to come and wires nothing,
// and only its own recreation gives a first link its two ends.
func MeshnetAlive(namespace string) (map[string]bool, error) {
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	alive := make(map[string]bool, len(list.Items))
	for i := range list.Items {
		srcIP, _, _ := unstructured.NestedString(list.Items[i].Object, "status", "src_ip")
		netNS, _, _ := unstructured.NestedString(list.Items[i].Object, "status", "net_ns")
		alive[list.Items[i].GetName()] = srcIP != "" && netNS != ""
	}
	return alive, nil
}
