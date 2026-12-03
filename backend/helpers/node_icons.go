package helpers

import (
	"fmt"
	"slices"
	"strings"

	"kubendt/types"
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
