package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kubendt/types"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// The drawings a node may be shown with, by name. The frontend holds the
// pictures under the same names; a node without one is drawn by its type, as
// every node was before nodes could name one.
type NodeIcon struct {
	Name  string `json:"name" example:"desktop"`
	Label string `json:"label" example:"Desktop PC"`
}

var nodeIcons = []NodeIcon{
	{Name: "server", Label: "Server"},
	{Name: "desktop", Label: "Desktop PC"},
	{Name: "laptop", Label: "Laptop"},
	{Name: "printer", Label: "Printer"},
	{Name: "router", Label: "Router"},
	{Name: "switch", Label: "Switch"},
	{Name: "l3-switch", Label: "Layer 3 switch"},
	{Name: "hub", Label: "Hub"},
	{Name: "firewall", Label: "Firewall"},
	{Name: "database", Label: "Database"},
	{Name: "access-point", Label: "Access point"},
	{Name: "wireless-segment", Label: "Wireless segment"},
	{Name: "gnb", Label: "gNodeB"},
	{Name: "ue", Label: "User equipment"},
	{Name: "unknown", Label: "Unknown device"},
}

// NodeIconAnnotation keeps the icon a node names on its StatefulSet, out of
// the pod template so changing it never recreates a pod.
const NodeIconAnnotation = "kubendt/icon"

// iconOfType is what a node that names no icon is drawn with.
var iconOfType = map[string]string{"host": "server", "router": "router", "switch": "switch"}

// NodeIcons lists the catalogue.
func NodeIcons() []NodeIcon { return slices.Clone(nodeIcons) }

// IconsOfTypes is the icon each node type is drawn with by default.
func IconsOfTypes() map[string]string {
	out := make(map[string]string, len(iconOfType))
	for t, icon := range iconOfType {
		out[t] = icon
	}
	return out
}

func iconKnown(name string) bool {
	return slices.ContainsFunc(nodeIcons, func(i NodeIcon) bool { return i.Name == name })
}

func validateNodeIcon(node types.NodeSpec) error {
	if node.Icon == "" || iconKnown(node.Icon) {
		return nil
	}
	names := make([]string, 0, len(nodeIcons))
	for _, i := range nodeIcons {
		names = append(names, i.Name)
	}
	return fmt.Errorf("node '%s': icon %q is not one of %s", node.Name, node.Icon, strings.Join(names, ", "))
}

// ErrNoSuchNode is a node the namespace does not have.
var ErrNoSuchNode = errors.New("no such node")

// ErrUnknownIcon is an icon the catalogue does not have.
var ErrUnknownIcon = errors.New("unknown icon")

// SetNodeIcon gives a node of a running lab another icon, or its type's
// again with "". It is the StatefulSet's own annotation, so no pod is
// touched and every replica of the node is drawn with it.
func SetNodeIcon(namespace, node, icon string) error {
	if err := validateNodeIcon(types.NodeSpec{Name: node, Icon: icon}); err != nil {
		return fmt.Errorf("%w: %s", ErrUnknownIcon, err.Error())
	}
	sts, err := statefulSets(namespace).Get(context.TODO(), node, metav1.GetOptions{})
	if apierrors.IsNotFound(err) || (err == nil && sts.Spec.Template.Labels["kubendt/driver"] == "") {
		return fmt.Errorf("%w: '%s' in %s", ErrNoSuchNode, node, namespace)
	}
	if err != nil {
		return err
	}
	var value interface{}
	if icon != "" {
		value = icon
	}
	patch, _ := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"annotations": map[string]interface{}{NodeIconAnnotation: value}}})
	_, err = statefulSets(namespace).Patch(context.TODO(), node, k8stypes.MergePatchType, patch, metav1.PatchOptions{})
	return err
}
