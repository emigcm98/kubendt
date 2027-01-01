package helpers

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// An image a site builds is on no registry: it is imported on each worker by
// hand, and a pod that lands on a worker without it never starts. The workers
// say what they hold in their status, so a node on one they do not report is
// told before anything is made.
//
// A kubelet lists its largest images, fifty unless it is told otherwise, and
// a few names of each. One it does not list may still be there, so this warns
// and never refuses.

// NodeSchedulable says whether the scheduler would place a lab pod, which
// tolerates nothing, on the node. A pod pinned with nodeName skips it.
func NodeSchedulable(node *v1.Node) bool {
	if node.Spec.Unschedulable {
		return false
	}
	for _, t := range node.Spec.Taints {
		if t.Effect == v1.TaintEffectNoSchedule || t.Effect == v1.TaintEffectNoExecute {
			return false
		}
	}
	return true
}

// clusterNodes lists the nodes of the cluster, a variable so the tests answer
// without one.
var clusterNodes = func(ctx context.Context) ([]v1.Node, error) {
	if kubeclient.Clientset == nil {
		return nil, fmt.Errorf("no cluster to ask")
	}
	list, err := kubeclient.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

// The editor asks on every change of a draft, so a reading stands a while.
const workersFreshFor = 20 * time.Second

var (
	workersMu   sync.Mutex
	workersRead []v1.Node
	workersAt   time.Time
)

func forgetWorkers() {
	workersMu.Lock()
	workersRead, workersAt = nil, time.Time{}
	workersMu.Unlock()
}

// readWorkers is the nodes of the cluster, a few seconds old at most.
func readWorkers(ctx context.Context) ([]v1.Node, error) {
	workersMu.Lock()
	defer workersMu.Unlock()
	if workersRead != nil && time.Since(workersAt) < workersFreshFor {
		return workersRead, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	nodes, err := clusterNodes(ctx)
	if err != nil {
		return nil, err
	}
	workersRead, workersAt = nodes, time.Now()
	return nodes, nil
}

// reports says whether a node lists an image among the ones it holds.
func reports(node *v1.Node, image string) bool {
	name, version := imageRef(image)
	for _, held := range node.Status.Images {
		for _, n := range held.Names {
			if hn, hv := imageRef(n); hn == name && hv == version {
				return true
			}
		}
	}
	return false
}

// WorkersWith tells, of the workers a node may land on, which report an image
// and which do not, by name. placed is the node, nil for any worker. It
// answers false when the cluster could not be asked.
func WorkersWith(ctx context.Context, image string, placed *types.NodeSpec) (have, lack []string, ok bool) {
	nodes, err := readWorkers(ctx)
	if err != nil {
		return nil, nil, false
	}
	have, lack = []string{}, []string{}
	for i := range nodes {
		n := &nodes[i]
		switch {
		case placed != nil && placed.NodeName != "":
			if n.Name != placed.NodeName {
				continue
			}
		case !NodeSchedulable(n):
			continue
		case placed != nil && len(placed.NodeSelector) > 0 && !labels.SelectorFromSet(placed.NodeSelector).Matches(labels.Set(n.Labels)):
			continue
		}
		if reports(n, image) {
			have = append(have, n.Name)
		} else {
			lack = append(lack, n.Name)
		}
	}
	sort.Strings(have)
	sort.Strings(lack)
	return have, lack, true
}

// imageSourceOf is what the driver of a node says of the image each site
// builds for it, nil for a driver that says nothing.
func imageSourceOf(driver string) *drivers_meta.ImageSource {
	inst, err := drivers_registry.NewByName(driver)
	if err != nil {
		return nil
	}
	return imageSource(inst)
}

// howToGet says where an image the workers lack comes from.
func howToGet(source *drivers_meta.ImageSource) string {
	if source == nil || source.Built == "" {
		return "Import it on each worker, or push it to a private registry"
	}
	return fmt.Sprintf("Build it from %s and import it on each worker, or push it to a private registry", source.Built)
}

// missingImage is the warning for a node whose image is built on site and
// that a worker it may land on does not report. nil when they all do, when
// the image comes from a registry, or when the cluster cannot be asked.
func missingImage(node types.NodeSpec) *types.Warning {
	if name, _ := imageRef(node.Image); node.Image == "" || !siteBuilt(name) {
		return nil
	}
	have, lack, ok := WorkersWith(context.Background(), node.Image, &node)
	if !ok || len(lack) == 0 {
		return nil
	}
	detail := fmt.Sprintf("image %q is built on site and no worker reports having it. %s", node.Image, howToGet(imageSourceOf(node.Driver)))
	if len(have) > 0 {
		verb := "reports"
		if len(have) > 1 {
			verb = "report"
		}
		detail = fmt.Sprintf("image %q is built on site and only %s %s having it. A pod placed on %s does not start", node.Image, andList(have), verb, strings.Join(lack, " or "))
	}
	applog.Warnf("Node %q: %s", node.Name, detail)
	return &types.Warning{Node: node.Name, Kind: "image_not_on_workers", Detail: detail}
}

// siteImageHint is what a pod that cannot get its image is told when that
// image is one built on site, "" for any other.
func siteImageHint(pod *v1.Pod) string {
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	image := pod.Spec.Containers[0].Image
	if name, _ := imageRef(image); !siteBuilt(name) {
		return ""
	}
	return fmt.Sprintf(". %q is built on site and has to be on the worker the pod runs on. %s", image, howToGet(imageSourceOf(pod.Labels["kubendt/driver"])))
}
