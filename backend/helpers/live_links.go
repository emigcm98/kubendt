package helpers

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"

	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DriverTakesLinksLive says whether a node of the named driver works with a
// link added or removed while it runs. An unknown driver goes by its runtime.
func DriverTakesLinksLive(driverName string, qemu bool) bool {
	if qemu {
		return false
	}
	inst, err := drivers_registry.NewByName(driverName)
	if err != nil {
		return true
	}
	return drivers_meta.TakesLinksLive(inst)
}

// ReleaseRemovedInterfaces lets a running pod's driver drop what it held of
// the interfaces whose links a modify removed, on KubeNDT Meshnet's path
// where the pod is not recreated. Pods in skip are, and a pod already gone
// has nothing to release.
func ReleaseRemovedInterfaces(namespace string, removed map[string]*RemovedEnds, skip map[string]struct{}) []types.Warning {
	pods := make([]string, 0, len(removed))
	for pod := range removed {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	var warnings []types.Warning
	for _, podName := range pods {
		if _, s := skip[podName]; s || removed[podName] == nil {
			continue
		}
		pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil || pod.DeletionTimestamp != nil {
			continue
		}
		drv, err := GetDriverForListedPod(pod)
		if err != nil {
			continue
		}
		rel, ok := drv.(drivers_meta.InterfaceReleaser)
		if !ok {
			continue
		}
		ifaces := make([]string, 0, len(removed[podName].Ifaces))
		for iface := range removed[podName].Ifaces {
			ifaces = append(ifaces, iface)
		}
		sort.Strings(ifaces)
		var failed []string
		for _, iface := range ifaces {
			for _, cmd := range rel.ReleaseInterface(iface) {
				if _, stderr, err := ExecInPod(namespace, podName, cmd); err != nil {
					log.Printf("⚠️ Modify: could not release %s on %s/%s: %v %s", iface, namespace, podName, err, stderr)
					failed = append(failed, iface)
					break
				}
			}
		}
		if len(failed) > 0 {
			warnings = append(warnings, types.Warning{Node: podName, Kind: "interface_not_released",
				Detail: fmt.Sprintf("the node still holds %s, whose link was removed; a restart clears it", strings.Join(failed, ", "))})
		}
	}
	return warnings
}
