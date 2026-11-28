package helpers

import (
	"context"
	"fmt"
	"log"
	"reflect"
	"sort"
	"sync"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// On KubeNDT Meshnet the MTU and the extra addresses of a link end are
// declared in the Topology and the daemon applies them when the end is made
// and whenever the declaration changes, so nothing execs into a container
// for them. A VM end gets the MTU only: its guest owns the addresses, and the
// tap and the guest are still the MTU pass's.

// endDeclaration is what one link end of a Topology declares.
type endDeclaration struct {
	MTU       int
	Addresses []string
}

// GuestPods names the pods of the nodes that run a VM guest, for a caller
// that has the node list before the pods exist.
func GuestPods(nodes []types.NodeSpec) map[string]bool {
	out := map[string]bool{}
	for _, n := range nodes {
		if !n.Qemu {
			continue
		}
		for i := 0; i < n.Replicas; i++ {
			out[fmt.Sprintf("%s-%d", n.Name, i)] = true
		}
	}
	return out
}

// DeclareLinks writes on every link end the MTU, the link's own or the
// platform's, and the addresses the link declares beyond local_ip, less those
// the pod's history removed, wherever the Topology does not say so already.
// An uplink is left alone, its MTU is the host's. With only set, just the
// Topologies of those pods. guests names the VM pods; nil reads them from the
// running pods. Returns the pods whose Topology it wrote.
func DeclareLinks(namespace string, only map[string]bool, guests map[string]bool) ([]string, error) {
	target, _, err := PlatformLinkMTU()
	if err != nil {
		return nil, err
	}
	if err := migrateLinkAttributes(namespace); err != nil {
		return nil, err
	}
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the Topologies of %s: %w", namespace, err)
	}
	attrs := attrsOfTopologies(list.Items)
	if guests == nil {
		if guests, err = runningGuests(namespace); err != nil {
			return nil, err
		}
	}

	var todo []string
	wanted := map[string]map[string]endDeclaration{}
	for i := range list.Items {
		pod := list.Items[i].GetName()
		if only != nil && !only[pod] {
			continue
		}
		want := declarationsOf(&list.Items[i], attrs, target, guests[pod], nil)
		if hasExtraAddresses(want) {
			want = declarationsOf(&list.Items[i], attrs, target, guests[pod], removedAddresses(namespace, pod))
		}
		if !declaresAlready(&list.Items[i], want) {
			todo = append(todo, pod)
			wanted[pod] = want
		}
	}
	sort.Strings(todo)

	var (
		mu       sync.Mutex
		written  []string
		firstErr error
		wg       sync.WaitGroup
	)
	sem := make(chan struct{}, 16)
	for _, pod := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func(pod string) {
			defer wg.Done()
			defer func() { <-sem }()
			changed, err := updateTopology(namespace, pod, func(obj *unstructured.Unstructured) (bool, error) {
				return writeDeclarations(obj, wanted[pod]), nil
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				log.Printf("⚠️ Link declarations: could not write the Topology of %s/%s: %v", namespace, pod, err)
				if firstErr == nil {
					firstErr = fmt.Errorf("could not declare the links of %s: %w", pod, err)
				}
				return
			}
			if changed {
				written = append(written, pod)
			}
		}(pod)
	}
	wg.Wait()
	sort.Strings(written)
	if len(written) > 0 {
		log.Printf("📏 Link declarations in %s: %d Topology(ies) written", namespace, len(written))
	}
	return written, firstErr
}

func runningGuests(namespace string) (map[string]bool, error) {
	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the pods of %s: %w", namespace, err)
	}
	out := map[string]bool{}
	for i := range pods.Items {
		if IsGuestVM(pods.Items[i].Labels) {
			out[pods.Items[i].Name] = true
		}
	}
	return out, nil
}

// declarationsOf is what each link end of a Topology should declare, by
// interface. removed holds the "iface cidr" pairs the history took off.
func declarationsOf(obj *unstructured.Unstructured, attrs map[string]LinkAttrs, target int, guest bool, removed map[string]bool) map[string]endDeclaration {
	pod := obj.GetName()
	out := map[string]endDeclaration{}
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		link, _ := raw.(map[string]interface{})
		intf, _ := link["local_intf"].(string)
		if intf == "" || FromCRDPeerPod(fmt.Sprint(link["peer_pod"])) == externalNodeName {
			continue
		}
		a := attrs[pod+"/"+intf]
		d := endDeclaration{MTU: target}
		if a.MTU > 0 {
			d.MTU = a.MTU
		}
		if !guest {
			for _, addr := range a.LocalAddrs {
				if !removed[intf+" "+addr] {
					d.Addresses = append(d.Addresses, addr)
				}
			}
		}
		out[intf] = d
	}
	return out
}

func hasExtraAddresses(want map[string]endDeclaration) bool {
	for _, d := range want {
		if len(d.Addresses) > 0 {
			return true
		}
	}
	return false
}

// declaresAlready says whether every end of the Topology declares what want
// holds for it.
func declaresAlready(obj *unstructured.Unstructured, want map[string]endDeclaration) bool {
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		link, _ := raw.(map[string]interface{})
		intf, _ := link["local_intf"].(string)
		d, ok := want[intf]
		if !ok {
			continue
		}
		if mtu, _ := linkUID(link["mtu"]); int(mtu) != d.MTU || !reflect.DeepEqual(stringsOf(link["addresses"]), d.Addresses) {
			return false
		}
	}
	return true
}

// writeDeclarations sets want on the Topology's link ends and says whether
// anything changed.
func writeDeclarations(obj *unstructured.Unstructured, want map[string]endDeclaration) bool {
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	changed := false
	for i, raw := range links {
		link, _ := raw.(map[string]interface{})
		intf, _ := link["local_intf"].(string)
		d, ok := want[intf]
		if !ok {
			continue
		}
		if mtu, _ := linkUID(link["mtu"]); int(mtu) != d.MTU {
			link["mtu"] = int64(d.MTU)
			changed = true
		}
		if have := stringsOf(link["addresses"]); !reflect.DeepEqual(have, d.Addresses) {
			if len(d.Addresses) == 0 {
				delete(link, "addresses")
			} else {
				addrs := make([]interface{}, len(d.Addresses))
				for j, a := range d.Addresses {
					addrs[j] = a
				}
				link["addresses"] = addrs
			}
			changed = true
		}
		links[i] = link
	}
	if changed {
		_ = unstructured.SetNestedSlice(obj.Object, links, "spec", "links")
	}
	return changed
}

// stringsOf reads a list of strings from an unstructured field, nil for none.
func stringsOf(v interface{}) []string {
	raw, _ := v.([]interface{})
	var out []string
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
