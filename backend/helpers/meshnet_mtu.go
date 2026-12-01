package helpers

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Where the daemons of KubeNDT Meshnet publish, one key per node, the largest
// MTU a link from that node to another carries without fragmenting: the MTU
// of the node's VXLAN source interface less the tunnel's own bytes.
const (
	MeshnetNamespace    = "meshnet"
	MeshnetMTUConfigMap = "meshnet-vxlan-mtu"
)

// parseNodeMTUs keeps the keys whose value is an MTU.
func parseNodeMTUs(data map[string]string) map[string]int {
	out := map[string]int{}
	for node, value := range data {
		if mtu, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && mtu >= MinLinkMTU && mtu <= MaxLinkMTU {
			out[node] = mtu
		}
	}
	return out
}

// NodeLinkMTUs reads what each node carries across nodes. It is information:
// a ConfigMap that is missing (the stock Meshnet, an older KubeNDT Meshnet),
// unreadable or slow gives nothing and never an error, since it is read in
// the middle of every deploy, modify and restart.
func NodeLinkMTUs(namespace string) map[string]int {
	if kubeclient.Clientset == nil {
		return nil
	}
	if namespace == "" {
		namespace = MeshnetNamespace
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cm, err := kubeclient.Clientset.CoreV1().ConfigMaps(namespace).Get(ctx, MeshnetMTUConfigMap, metav1.GetOptions{})
	if err != nil {
		return nil
	}
	return parseNodeMTUs(cm.Data)
}

// fragmentingLinks lists the links between two workers whose MTU is above
// what one of the two carries without fragmenting, once each.
func fragmentingLinks(ends []mtuEnd, eff int, carries map[string]int) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range ends {
		limit := carries[e.Worker]
		mtu := targetOf(e, eff)
		if !e.Cross || limit == 0 || mtu <= limit {
			continue
		}
		a, b := e.Pod+":"+e.Iface, e.Peer+":"+e.PeerIf
		if b < a {
			a, b = b, a
		}
		if key := a + " ↔ " + b; !seen[key] {
			seen[key] = true
			out = append(out, fmt.Sprintf("%s at %d (%s carries %d)", key, mtu, e.Worker, limit))
		}
	}
	sort.Strings(out)
	return out
}

// fragmentWarning is what an operation says of those links: they work, the
// nodes fragmenting what does not fit, slower and lost where fragments are
// dropped.
func fragmentWarning(ends []mtuEnd, eff int, carries map[string]int) []types.Warning {
	links := fragmentingLinks(ends, eff, carries)
	if len(links) == 0 {
		return nil
	}
	shown := links
	more := ""
	if len(shown) > 5 {
		shown, more = shown[:5], fmt.Sprintf(" and %d more", len(links)-5)
	}
	return []types.Warning{{Kind: "link_mtu_fragments", Detail: fmt.Sprintf("%d link(s) between workers carry more than their workers do without fragmenting: %s%s; lower %s or the link's own MTU", len(links), strings.Join(shown, ", "), more, LinkMTUEnv)}}
}

// PlatformMTUFragments says, for the cluster page, whether the platform MTU
// is above what a node that takes lab pods carries: the node and its value.
func PlatformMTUFragments(platform int, carries map[string]int, nodes []string) (node string, limit int) {
	for _, n := range nodes {
		if c := carries[n]; c > 0 && c < platform && (limit == 0 || c < limit) {
			node, limit = n, c
		}
	}
	return node, limit
}
