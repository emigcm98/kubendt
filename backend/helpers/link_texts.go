package helpers

import (
	"encoding/json"
	"strconv"

	"kubendt/applog"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// What a topology calls a link, and the network an uplink leads to, are kept
// on the Topology of each end as a JSON object by the link's uid.
const (
	linkNamesAnnotation    = "kubendt/linknames"
	uplinkLabelsAnnotation = "kubendt/linklabels"
	// One label for all the uplinks of a pod, as v1.22 and before wrote it.
	// Read still, for a lab they deployed.
	podUplinkLabelAnnotation = "kubendt/peerlabel"
)

// linkTexts reads one of the two annotations. One that does not parse counts
// as empty.
func linkTexts(obj *unstructured.Unstructured, annotation string) map[string]string {
	texts := map[string]string{}
	raw := obj.GetAnnotations()[annotation]
	if raw == "" {
		return texts
	}
	if err := json.Unmarshal([]byte(raw), &texts); err != nil {
		applog.Warnf("Could not parse %s on the Topology %s, taken as empty: %v", annotation, obj.GetName(), err)
		return map[string]string{}
	}
	return texts
}

// setLinkTexts writes one of the two annotations, or takes it away when there
// is nothing to keep.
func setLinkTexts(obj *unstructured.Unstructured, annotation string, texts map[string]string) {
	annotations := obj.GetAnnotations()
	if len(texts) == 0 {
		if _, ok := annotations[annotation]; ok {
			delete(annotations, annotation)
			obj.SetAnnotations(annotations)
		}
		return
	}
	if annotations == nil {
		annotations = map[string]string{}
	}
	raw, _ := json.Marshal(texts)
	annotations[annotation] = string(raw)
	obj.SetAnnotations(annotations)
}

// addLinkTexts merges texts, by uid, into one of the two annotations.
func addLinkTexts(obj *unstructured.Unstructured, annotation string, texts map[string]string) {
	if len(texts) == 0 {
		return
	}
	all := linkTexts(obj, annotation)
	for uid, text := range texts {
		all[uid] = text
	}
	setLinkTexts(obj, annotation, all)
}

// dropStaleLinkTexts forgets the texts of links the Topology no longer has, so
// a link made again under the same uid does not take the old one's name.
func dropStaleLinkTexts(obj *unstructured.Unstructured) {
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	uids := make(map[string]bool, len(links))
	for _, item := range links {
		if link, ok := item.(map[string]interface{}); ok {
			if uid, ok := readLinkUIDValue(link["uid"]); ok {
				uids[strconv.Itoa(uid)] = true
			}
		}
	}
	for _, annotation := range []string{linkNamesAnnotation, uplinkLabelsAnnotation} {
		texts := linkTexts(obj, annotation)
		before := len(texts)
		for uid := range texts {
			if !uids[uid] {
				delete(texts, uid)
			}
		}
		if len(texts) != before {
			setLinkTexts(obj, annotation, texts)
		}
	}
}

// uplinkLabel is the label of one of a pod's links to the external network.
func uplinkLabel(obj *unstructured.Unstructured, labels map[string]string, uid int) string {
	if label := labels[strconv.Itoa(uid)]; label != "" {
		return label
	}
	return obj.GetAnnotations()[podUplinkLabelAnnotation]
}
