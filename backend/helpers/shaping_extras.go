package helpers

import (
	"context"
	"fmt"
	"sync/atomic"

	"kubendt/kubeclient"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// shapingExtras is what the installed CRD lets a link's shaping carry beyond
// the fields of KubeNDT Meshnet 1.0.0. One it lacks would be pruned from the
// declaration, so a shaping that needs it stays in the pod.
type shapingExtras struct {
	Distribution, Gemodel, Slot bool
}

// crdShapingExtras holds them as last read. They are read again wherever the
// declarations are read or written, so the gate that settles where a qdisc
// action runs and the pass that declares it go by the same answer, and never
// by one assumed.
var crdShapingExtras atomic.Value

func shapingExtrasNow() shapingExtras {
	x, _ := crdShapingExtras.Load().(shapingExtras)
	return x
}

// refreshShapingExtras reads them from the CRD's schema. A cluster without
// the CRD has no Topology to declare in. Any other failure is the caller's
// to stop on, since "none" would move declared shapings out.
func refreshShapingExtras() error {
	if kubeclient.DynamicClient == nil {
		return fmt.Errorf("no cluster client")
	}
	crd, err := kubeclient.DynamicClient.Resource(crdGVR).Get(context.TODO(), TopologyGVR.Resource+"."+TopologyGVR.Group, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		crdShapingExtras.Store(shapingExtras{})
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not read the Topology CRD: %w", err)
	}
	crdShapingExtras.Store(shapingExtrasOf(crd.Object))
	return nil
}

func shapingExtrasOf(crd map[string]interface{}) shapingExtras {
	spec, _ := crd["spec"].(map[string]interface{})
	versions, _ := spec["versions"].([]interface{})
	for _, v := range versions {
		version, _ := v.(map[string]interface{})
		if version["name"] != TopologyGVR.Version {
			continue
		}
		shaping := dig(version, "schema", "openAPIV3Schema", "properties", "spec", "properties", "links", "items", "properties", "shaping", "properties")
		has := func(k string) bool { _, ok := shaping[k]; return ok }
		return shapingExtras{Distribution: has("distribution"), Gemodel: has("gemodel"), Slot: has("slot")}
	}
	return shapingExtras{}
}
