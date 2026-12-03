package helpers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// PodLinksAnnotation keeps, on a pod that carries its configuration, the
// kernel's index of each interface a link gave it, read in the pod itself,
// and which link that was: "eth1=12/3f9a1c,eth2=14/9f00aa". KubeNDT Meshnet
// makes an interface again when it is deleted inside a running pod, under the
// same name and with another index, and what the node carried on the old one
// (a bridge port, a route, a guest's NIC) is gone with it: another index for
// the same link is how that shows.
const PodLinksAnnotation = "kubendt/applied-links"

// PodRemakesAnnotation keeps, next to that record, how many times the daemon
// said it had made each interface again when its entry was written:
// "eth1=0,eth2=1". Apart from the record, so an older backend reads that as
// it always did.
const PodRemakesAnnotation = "kubendt/applied-remakes"

// RecoveryInterfacesEnv says what is done about an interface made anew in a
// running pod: off looks at nothing and keeps no record, report only says so,
// anything else has the pod recreated.
const RecoveryInterfacesEnv = "KUBENDT_RECOVERY_INTERFACES"

// RecoveryInterfacesMode is off as well when the stock passes are forced on
// KubeNDT Meshnet: they delete the neighbours' ends on every restart.
func RecoveryInterfacesMode() string {
	if os.Getenv("KUBENDT_MESHNET_PATH") == MeshnetPathStock {
		return "off"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(RecoveryInterfacesEnv))) {
	case "off", "false", "0":
		return "off"
	case "report":
		return "report"
	}
	return "on"
}

// LinkEnd is one interface of a record: the index it had in the pod and the
// link it was read under.
type LinkEnd struct {
	Index string
	Link  string
}

var (
	linkInterfaceName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	linkIndex         = regexp.MustCompile(`^[0-9]+$`)
)

// FormatLinkRecord writes a record, sorted by interface.
func FormatLinkRecord(ends map[string]LinkEnd) string {
	parts := make([]string, 0, len(ends))
	for iface, end := range ends {
		parts = append(parts, iface+"="+end.Index+"/"+end.Link)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// ParseLinkRecord reads a record back; what does not parse is left out.
func ParseLinkRecord(record string) map[string]LinkEnd {
	out := map[string]LinkEnd{}
	for _, part := range strings.Split(record, ",") {
		iface, rest, ok := strings.Cut(strings.TrimSpace(part), "=")
		index, link, _ := strings.Cut(rest, "/")
		if ok && iface != "" && linkIndex.MatchString(index) {
			out[iface] = LinkEnd{Index: index, Link: link}
		}
	}
	return out
}

// FormatRemakes writes the counts, sorted by interface.
func FormatRemakes(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for iface, n := range counts {
		parts = append(parts, iface+"="+strconv.Itoa(n))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// ParseRemakes reads the counts back; what does not parse is left out.
func ParseRemakes(text string) map[string]int {
	out := map[string]int{}
	for _, part := range strings.Split(text, ",") {
		iface, count, ok := strings.Cut(strings.TrimSpace(part), "=")
		if n, err := strconv.Atoi(count); ok && iface != "" && err == nil && n >= 0 {
			out[iface] = n
		}
	}
	return out
}

// linkSignatures names the link a Topology declares on each interface: which
// link, towards whom. Another signature on the same interface means KubeNDT
// changed the link, and the interface is new for that, not made anew.
func linkSignatures(topology *unstructured.Unstructured) map[string]string {
	out := map[string]string{}
	if topology == nil {
		return out
	}
	links, _, _ := unstructured.NestedSlice(topology.Object, "spec", "links")
	for _, l := range links {
		link, _ := l.(map[string]interface{})
		iface, _ := link["local_intf"].(string)
		if iface == "" {
			continue
		}
		sum := sha256.Sum256([]byte(fmt.Sprintf("%v|%v|%v", link["uid"], link["peer_pod"], link["peer_intf"])))
		out[iface] = hex.EncodeToString(sum[:3])
	}
	return out
}

// statusIndexes is what the daemon says of a pod's link ends, interface to
// index, for the rows that carry one. The stock Meshnet keeps no such rows.
func statusIndexes(topology *unstructured.Unstructured) map[string]string {
	out := map[string]string{}
	if topology == nil {
		return out
	}
	rows, _, _ := unstructured.NestedSlice(topology.Object, "status", "links")
	for _, r := range rows {
		row, _ := r.(map[string]interface{})
		iface, _ := row["local_intf"].(string)
		if iface == "" || row["ifindex"] == nil {
			continue
		}
		out[iface] = fmt.Sprint(row["ifindex"])
	}
	return out
}

// statusRemakes is how many times the daemon says it made each of those ends
// again. A daemon that does not count says none, which reads as never.
func statusRemakes(topology *unstructured.Unstructured) map[string]int {
	out := map[string]int{}
	if topology == nil {
		return out
	}
	rows, _, _ := unstructured.NestedSlice(topology.Object, "status", "links")
	for _, r := range rows {
		row, _ := r.(map[string]interface{})
		iface, _ := row["local_intf"].(string)
		if iface == "" || row["ifindex"] == nil {
			continue
		}
		n, _ := strconv.Atoi(fmt.Sprint(row["remakes"]))
		out[iface] = n
	}
	return out
}

// ReportsInterfaces says whether the daemon reports the index of any of the
// pod's interfaces, so a record of them has something to be read against.
func ReportsInterfaces(topology *unstructured.Unstructured) bool {
	return len(statusIndexes(topology)) > 0
}

// RemadeByStatus lists the recorded interfaces whose status row carries
// another index. A hint, not a verdict: a Topology outlives its pod, so its
// rows may speak of the pod before, and only the pod's own kernel settles it.
func RemadeByStatus(record string, topology *unstructured.Unstructured) []string {
	recorded, said := ParseLinkRecord(record), statusIndexes(topology)
	var remade []string
	for iface, end := range recorded {
		if now, ok := said[iface]; ok && now != end.Index {
			remade = append(remade, iface)
		}
	}
	sort.Strings(remade)
	return remade
}

// RecordIncomplete says whether the daemon reports the index of a declared
// interface the record does not have yet: a pod from before the record
// existed, or an end whose row had failed when the record was taken. A row
// that outlived its link is not one to record. So is an interface recorded
// under the row's index whose count is missing or not the row's.
func RecordIncomplete(record, counts string, topology *unstructured.Unstructured) bool {
	recorded, counted, declared := ParseLinkRecord(record), ParseRemakes(counts), linkSignatures(topology)
	remakes := statusRemakes(topology)
	for iface, index := range statusIndexes(topology) {
		if _, ok := declared[iface]; !ok {
			continue
		}
		end, ok := recorded[iface]
		if !ok {
			return true
		}
		if n, has := counted[iface]; end.Index == index && (!has || n != remakes[iface]) {
			return true
		}
	}
	return false
}

// remadeByCount lists the recorded interfaces the daemon made again since:
// another index in the row, under the same link, and a count above the
// recorded one. A count raised under the same index was before the record.
func remadeByCount(recorded map[string]LinkEnd, counted map[string]int, topology *unstructured.Unstructured) []string {
	said, remakes, links := statusIndexes(topology), statusRemakes(topology), linkSignatures(topology)
	var remade []string
	for iface, end := range recorded {
		index, there := said[iface]
		n, has := counted[iface]
		if there && index != end.Index && end.Link != "" && links[iface] == end.Link && has && remakes[iface] > n {
			remade = append(remade, iface)
		}
	}
	sort.Strings(remade)
	return remade
}

// reportedOnly keeps the interfaces read in the pod whose row carries an
// index. One without it is not the daemon's yet (a failed row, or the stock
// Meshnet's wiring still to be replaced), and the daemon may make it anew.
func reportedOnly(now, said map[string]string) map[string]string {
	out := map[string]string{}
	for iface, index := range now {
		if _, ok := said[iface]; ok {
			out[iface] = index
		}
	}
	return out
}

// remadeEnds lists the recorded interfaces that have another index in the pod
// under the link they were recorded with. One that is gone is not listed, a
// link being removed looks so.
func remadeEnds(recorded map[string]LinkEnd, now, links map[string]string) []string {
	var remade []string
	for iface, end := range recorded {
		if index, there := now[iface]; there && index != end.Index && end.Link != "" && links[iface] == end.Link {
			remade = append(remade, iface)
		}
	}
	sort.Strings(remade)
	return remade
}

// mergeEnds is the record to keep: each declared interface as it is in the
// pod now. An interface made anew that nobody dealt with yet keeps its old
// entry, so taking the record again does not hide it, unless it is one of
// accept, whose new index is KubeNDT's own doing.
func mergeEnds(recorded map[string]LinkEnd, now, links map[string]string, accept map[string]bool) map[string]LinkEnd {
	out := map[string]LinkEnd{}
	for iface, link := range links {
		index, there := now[iface]
		old, had := recorded[iface]
		pending := had && old.Link == link && !accept[iface] && (!there || old.Index != index)
		switch {
		case pending:
			out[iface] = old
		case there:
			out[iface] = LinkEnd{Index: index, Link: link}
		}
	}
	return out
}

// countsOf is the count to keep with each entry of a record: the row's for
// an entry that is the interface the pod has now, and its own for one kept
// as it was, so a making nobody dealt with stays above it.
func countsOf(ends map[string]LinkEnd, now map[string]string, remakes, counted map[string]int) map[string]int {
	out := map[string]int{}
	for iface, end := range ends {
		if end.Index == now[iface] {
			out[iface] = remakes[iface]
		} else if n, ok := counted[iface]; ok {
			out[iface] = n
		}
	}
	return out
}

// ReadInterfaceIndexes reads in the pod the index of each named interface.
// One that is not there is left out.
func ReadInterfaceIndexes(namespace, pod string, ifaces []string) (map[string]string, error) {
	names := make([]string, 0, len(ifaces))
	for _, iface := range ifaces {
		if linkInterfaceName.MatchString(iface) {
			names = append(names, iface)
		}
	}
	out := map[string]string{}
	if len(names) == 0 {
		return out, nil
	}
	script := "for i in " + strings.Join(names, " ") + "; do [ -r /sys/class/net/$i/ifindex ] && echo \"$i=$(cat /sys/class/net/$i/ifindex)\"; done; true"
	// Bounded: it runs from the recovery's sweep, which a pod that does not
	// answer must not hold.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var stdout bytes.Buffer
	if err := ExecStreamIntoContainer(ctx, namespace, pod, "", []string{"sh", "-c", script}, &stdout); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, line := range strings.Fields(stdout.String()) {
		if iface, index, ok := strings.Cut(line, "="); ok && linkIndex.MatchString(index) {
			out[iface] = index
		}
	}
	return out, nil
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RemadeInPod lists the interfaces of the record that are others in the pod
// now under the same link, which is the verdict: the interface is not the
// one KubeNDT configured. The daemon's count settles it where it rose, and
// the pod is asked only for the rest.
func RemadeInPod(namespace, pod, record, counts string) ([]string, error) {
	if kubeclient.DynamicClient == nil {
		return nil, fmt.Errorf("no cluster client")
	}
	topology, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).Get(context.TODO(), pod, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	recorded := ParseLinkRecord(record)
	if remade := remadeByCount(recorded, ParseRemakes(counts), topology); len(remade) > 0 {
		return remade, nil
	}
	ifaces := make([]string, 0, len(recorded))
	for iface := range recorded {
		ifaces = append(ifaces, iface)
	}
	now, err := ReadInterfaceIndexes(namespace, pod, ifaces)
	if err != nil {
		return nil, err
	}
	return remadeEnds(recorded, now, linkSignatures(topology)), nil
}

// writeLinks takes the pod's record again and says whether it stands as it
// should. fresh is for a pod just configured: everything as it is now.
// Otherwise the record is merged, see mergeEnds. No record is kept where the
// daemon reports no index to read one against, as the stock Meshnet. Each
// entry written anew takes the row's count of remakes, one kept keeps its own.
func (p *StampedPod) writeLinks(fresh bool, accept map[string]bool) bool {
	if p == nil || kubeclient.Clientset == nil || kubeclient.DynamicClient == nil || RecoveryInterfacesMode() == "off" {
		return false
	}
	topology, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(p.Namespace).Get(context.TODO(), p.Name, metav1.GetOptions{})
	if err != nil {
		return false
	}
	pod, err := kubeclient.Clientset.CoreV1().Pods(p.Namespace).Get(context.TODO(), p.Name, metav1.GetOptions{})
	if err != nil || pod.UID != p.UID {
		return false
	}
	had, hadCounts := pod.Annotations[PodLinksAnnotation], pod.Annotations[PodRemakesAnnotation]
	links := linkSignatures(topology)
	record, counts := "", ""
	if len(links) > 0 {
		if !ReportsInterfaces(topology) {
			return false
		}
		now, err := ReadInterfaceIndexes(p.Namespace, p.Name, keysOf(links))
		if err != nil {
			return false
		}
		recorded, counted := map[string]LinkEnd{}, map[string]int{}
		if !fresh {
			recorded, counted = ParseLinkRecord(had), ParseRemakes(hadCounts)
		}
		now = reportedOnly(now, statusIndexes(topology))
		ends := mergeEnds(recorded, now, links, accept)
		record, counts = FormatLinkRecord(ends), FormatRemakes(countsOf(ends, now, statusRemakes(topology), counted))
		if record == "" && had == "" {
			// Links declared and none of their interfaces in the pod yet.
			return false
		}
	}
	if record == had && counts == hadCounts {
		return true
	}
	value := func(s string) interface{} {
		if s == "" {
			return nil
		}
		return s
	}
	patch, _ := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"uid": string(p.UID), "annotations": map[string]interface{}{PodLinksAnnotation: value(record), PodRemakesAnnotation: value(counts)}},
	})
	if _, err := kubeclient.Clientset.CoreV1().Pods(p.Namespace).Patch(context.TODO(), p.Name, k8stypes.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		applog.Warnf("Could not record the interfaces of %s/%s: %v", p.Namespace, p.Name, err)
		return false
	}
	return true
}

// RecordLinks writes the record of a pod that was just configured.
func (p *StampedPod) RecordLinks() bool { return p.writeLinks(true, nil) }

// RefreshLinks takes the record again on a pod that kept running: for one
// whose links changed, one stamped before the record existed, and one whose
// interfaces in accept KubeNDT itself had made again.
func (p *StampedPod) RefreshLinks(accept map[string]bool) bool { return p.writeLinks(false, accept) }

// RefreshLinksOf refreshes the record of the pods that carry an applied
// stamp, each with the interfaces whose new index is KubeNDT's own doing.
func RefreshLinksOf(namespace string, pods map[string]map[string]bool) {
	if kubeclient.Clientset == nil || RecoveryInterfacesMode() == "off" {
		return
	}
	for name, accept := range pods {
		id := IdentifyPod(namespace, name)
		if id == nil {
			continue
		}
		pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), name, metav1.GetOptions{})
		if err != nil || pod.UID != id.UID {
			continue
		}
		if state, _ := StampOf(pod); state == PodStampApplied {
			id.RefreshLinks(accept)
		}
	}
}
