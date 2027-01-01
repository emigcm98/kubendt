package helpers

import (
	"bufio"
	"context"
	stderrors "errors"
	"fmt"
	"kubendt/actions"
	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/kubeclient"
	"regexp"
	"strings"
	"sync"
	"time"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Sentinel errors from CreateNamespace, so handlers can map them to precise
// HTTP responses instead of string-matching. ErrNamespaceExistsEmpty and
// ErrNamespaceHasResources both mean "name is taken"; they differ only in
// whether the existing namespace already holds resources.
var (
	ErrNamespaceExistsEmpty  = stderrors.New("namespace already exists but is empty")
	ErrNamespaceHasResources = stderrors.New("namespace already exists and contains resources")
)

func isNamespaceNonEmpty(namespace string) (bool, error) {
	ctx := context.TODO()

	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, err
	}
	if len(pods.Items) > 0 {
		return true, nil
	}

	// Thing to check (in the future):
	// deployments, services, etc.
	// Keeping these blocks here in case you want to enable them:

	// deployments, _ := kubeclient.Clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	// if len(deployments.Items) > 0 {
	//     return true, nil
	// }

	// services, _ := kubeclient.Clientset.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{})
	// if len(services.Items) > 0 {
	//     return true, nil
	// }

	return false, nil
}

// NamespaceStart is what a namespace is made with besides its name. External
// and Configuration are nil for what a namespace has when nobody says.
type NamespaceStart struct {
	Owner         string
	Guests        map[string]string
	External      *bool
	Configuration *bool
}

func CreateNamespace(namespace string, start NamespaceStart) error {
	// Check if the namespace already exists
	_, err := kubeclient.Clientset.CoreV1().Namespaces().Get(context.TODO(), namespace, metav1.GetOptions{})
	if err == nil {
		// Namespace exists, checking whether it is empty
		nonEmpty, checkErr := isNamespaceNonEmpty(namespace)
		if checkErr != nil {
			return fmt.Errorf("error checking namespace %s content: %w", namespace, checkErr)
		}
		if nonEmpty {
			return fmt.Errorf("%s: %w", namespace, ErrNamespaceHasResources)
		}
		return fmt.Errorf("%s: %w", namespace, ErrNamespaceExistsEmpty)
	}

	_, err = kubeclient.Clientset.CoreV1().Namespaces().Create(context.TODO(), newNamespace(namespace, start), metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("could not create namespace %s: %w", namespace, err)
	}
	// A brand new namespace cannot have applied operations. Anything on
	// record under this name is left over from a predecessor.
	if err := DeleteNamespaceDriverOperationHistory(namespace); err != nil {
		applog.Warnf("Could not clear leftover operation history for new namespace %s: %v", namespace, err)
	}
	if err := DeleteNamespaceLinkAttributes(namespace); err != nil {
		applog.Warnf("Could not clear leftover link attributes for new namespace %s: %v", namespace, err)
	}
	// The environment's limits for every container of the lab, when set.
	if err := EnsureLimitRange(namespace); err != nil {
		applog.Warnf("%v", err)
	}
	// A namesake deleted keeping its layout left it in the attic.
	if restored, err := RestoreLayoutFromAttic(namespace); err != nil {
		applog.Warnf("Could not restore the layout of namespace %s from the attic: %v", namespace, err)
	} else if restored {
		applog.Infof("Namespace %s took its layout back from the attic", namespace)
	}

	return nil
}

// newNamespace is a lab's namespace as it is made, owned by whoever asked for it.
func newNamespace(name string, start NamespaceStart) *v1.Namespace {
	ns := &v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				"kubendt/enabled": "true",
			},
		},
	}
	// Every pod this namespace gets is stamped by the operation that makes
	// it, so there is nothing to adopt: a pod without a stamp was recreated.
	ns.Annotations = map[string]string{RecoveryAdoptedAnnotation: time.Now().UTC().Format(time.RFC3339)}
	if start.Owner != "" {
		ns.Annotations[OwnerAnnotation] = start.Owner
	}
	if guests := formatGuests(start.Guests); guests != "" {
		ns.Annotations[AccessAnnotation] = guests
	}
	external := externalByDefault()
	if start.External != nil {
		external = *start.External
	}
	if !external {
		ns.Annotations[ExternalAnnotation] = externalOff
	}
	if start.Configuration != nil && !*start.Configuration {
		ns.Annotations[ConfigurationAnnotation] = configurationOff
	}
	return ns
}

// DeleteNamespace deletes a KubeNDT-managed namespace and its associated resources.
// deletePositions: if true, also removes saved node positions from the database.
// deleteFiles: if true, removes all files stored in the namespace file-manager directory.
func DeleteNamespace(namespace string, deletePositions, deleteFiles bool) error {
	// Validate that it has the label "kubendt/enabled=true"
	ns, err := kubeclient.Clientset.CoreV1().Namespaces().Get(context.TODO(), namespace, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("could not get namespace %s: %w", namespace, err)
	}

	if ns.Labels["kubendt/enabled"] != "true" {
		return fmt.Errorf("namespace %s does not have the label 'kubendt/enabled=true'", namespace)
	}

	// The layout dies with the namespace unless it is kept, in which case it
	// waits in the attic for a namespace of the same name.
	if deletePositions {
		if err := DropLayoutAttic(namespace); err != nil {
			applog.Warnf("Could not drop the attic layout of %s: %v", namespace, err)
		}
	} else if err := StoreLayoutInAttic(namespace); err != nil {
		applog.Warnf("Could not keep the layout of %s in the attic: %v", namespace, err)
	}

	// Delete the namespace
	err = kubeclient.Clientset.CoreV1().Namespaces().Delete(context.TODO(), namespace, metav1.DeleteOptions{})
	if err != nil {
		return fmt.Errorf("error deleting namespace %s: %w", namespace, err)
	}

	if deletePositions {
		if err := DeletePositionsByNamespace(namespace); err != nil {
			applog.Warnf("Could not cleanup positions for %s: %v", namespace, err)
		}
	}

	if deleteFiles {
		if err := DeleteNamespaceFilesAll(namespace); err != nil {
			applog.Warnf("Could not delete namespace files for %s: %v", namespace, err)
		}
	} else {
		// What an older backend left on disk goes once it is only the marker.
		if err := DeleteNamespaceFileDir(namespace); err != nil {
			applog.Warnf("Could not cleanup namespace files folder %s: %v", namespace, err)
		}
	}

	if err := DeleteNamespaceDriverOperationHistory(namespace); err != nil {
		applog.Warnf("Could not cleanup driver operation history for %s: %v", namespace, err)
	}
	if err := DeleteNamespaceLinkAttributes(namespace); err != nil {
		applog.Warnf("Could not cleanup link attributes for %s: %v", namespace, err)
	}

	return nil
}

// exitInterface is the interface a node masquerades the lab out through,
// among the ones it masquerades: the pod's own on the cluster, or the end of
// an external uplink. A router that translates toward another node of the
// lab, as a home router does toward its provider, is no way out.
func exitInterface(masqueraded []string, uplinks map[string]bool) string {
	for _, iface := range masqueraded {
		if iface == actions.ProtectedInterface || uplinks[iface] {
			return iface
		}
	}
	return ""
}

// externalUplinks lists, by pod, the interfaces whose link ends outside the
// lab, on a worker's own network.
func externalUplinks(namespace string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	topologies, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, topo := range topologies.Items {
		links, _, _ := unstructured.NestedSlice(topo.Object, "spec", "links")
		for _, item := range links {
			link, ok := item.(map[string]interface{})
			if !ok || FromCRDPeerPod(fmt.Sprint(link["peer_pod"])) != externalNodeName {
				continue
			}
			if out[topo.GetName()] == nil {
				out[topo.GetName()] = map[string]bool{}
			}
			out[topo.GetName()][fmt.Sprint(link["local_intf"])] = true
		}
	}
	return out
}

func GetInterfacesInNamespace(namespace string) (map[string]map[string]interface{}, error) {
	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("error fetching pods in namespace %s: %w", namespace, err)
	}
	uplinks := externalUplinks(namespace)

	var wg sync.WaitGroup
	var mu sync.Mutex
	result := make(map[string]map[string]interface{})

	for _, pod := range pods.Items {
		wg.Add(1)

		go func(pod v1.Pod) {
			defer wg.Done()

			podName := pod.Name
			podType := pod.Labels["kubendt/type"]

			// Try via driver (VyOS: SSH to guest; others: default driver).
			drv, _ := GetDriverForListedPod(&pod)

			// Launch in parallel:
			//   - interface inspection (SSH show interfaces ~1.8s)
			//   - NAT/internet check (SSH show nat source rules ~1.8s)
			// Both are independent; running them sequentially would double the time.
			type intfResult struct {
				states map[string]bool
				err    error
			}
			type natResult struct {
				iface string
			}

			intfCh := make(chan intfResult, 1)
			natCh := make(chan natResult, 1)

			// Interface goroutine
			go func() {
				states := make(map[string]bool)
				if drv != nil {
					if inspector, ok := drv.(drivers_meta.EffectiveInterfaceStateInspector); ok {
						s, inspectErr := inspector.GetEffectiveInterfaceStates(namespace, podName)
						if inspectErr != nil {
							applog.Warnf("EffectiveInterfaceStateInspector failed for %s/%s: %v, falling back to ip a", namespace, podName, inspectErr)
						} else {
							intfCh <- intfResult{states: s}
							return
						}
					}
				}
				intfCh <- intfResult{states: states, err: nil}
			}()

			// NAT goroutine (routers that can read their SNAT interfaces)
			go func() {
				if podType == "router" && drv != nil {
					if nat, ok := drv.(drivers_meta.SNATInterfaceInspector); ok {
						ifaces, _ := nat.GetSNATInterfaces(namespace, podName)
						natCh <- natResult{iface: exitInterface(ifaces, uplinks[podName])}
						return
					}
				}
				natCh <- natResult{}
			}()

			// Collect interface result
			intfStates := make(map[string]bool)
			if r := <-intfCh; len(r.states) > 0 {
				intfStates = r.states
			}

			// Fallback to ip a when the driver returned nothing. Through
			// ExecNetns, so an image without iproute2 (mongo in example 5)
			// answers from the toolbox instead of showing every port down.
			if len(intfStates) == 0 {
				stdout, _, err := ExecNetns(namespace, podName, []string{"ip", "a"})
				if err != nil {
					applog.Errorf("ip a failed for pod %s: %v", podName, err)
					<-natCh
					return
				}

				scanner := bufio.NewScanner(strings.NewReader(stdout))
				var currentIntf string
				var isUp bool

				for scanner.Scan() {
					line := strings.TrimSpace(scanner.Text())

					if matches := regexp.MustCompile(`^\d+: ([^:@]+)[:@].*<(.*?)>`).FindStringSubmatch(line); len(matches) > 2 {
						if currentIntf != "" && currentIntf != "eth0" && currentIntf != "lo" && !strings.HasPrefix(currentIntf, "tap") {
							intfStates[currentIntf] = isUp
						}
						currentIntf = matches[1]
						flags := matches[2]
						isUp = strings.Contains(flags, "UP")
					}
				}

				if currentIntf != "" && currentIntf != "eth0" && currentIntf != "lo" && !strings.HasPrefix(currentIntf, "tap") {
					intfStates[currentIntf] = isUp
				}
			}

			// Recoger resultado de NAT
			internetIface := (<-natCh).iface

			data := map[string]interface{}{
				"interfaces": intfStates,
			}
			if podType == "router" {
				if internetIface != "" {
					data["internet"] = internetIface
				} else {
					data["internet"] = false
				}
			}

			mu.Lock()
			result[podName] = data
			mu.Unlock()
		}(pod)
	}

	wg.Wait()
	return result, nil
}

func ValidateNamespaceEnabled(namespace string) error {
	ns, err := kubeclient.Clientset.CoreV1().Namespaces().Get(context.TODO(), namespace, metav1.GetOptions{})
	if err != nil {
		if errors.IsNotFound(err) {
			return fmt.Errorf("namespace '%s' does not exist", namespace)
		}
		return fmt.Errorf("error validating namespace '%s': %w", namespace, err)
	}

	if ns.DeletionTimestamp != nil {
		return fmt.Errorf("namespace '%s' does not exist or is terminating", namespace)
	}

	if ns.Labels["kubendt/enabled"] != "true" {
		return fmt.Errorf("namespace '%s' is not enabled for KubeNDT", namespace)
	}

	return nil
}
