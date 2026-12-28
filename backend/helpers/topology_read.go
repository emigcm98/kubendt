package helpers

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// DeclaredAnnotation names, on a node's StatefulSet, which of the fields the
// platform fills in when a topology leaves them out were given by it. A node
// read back leaves out the rest: a driver's start command taken for the
// node's own would stay in every export, whatever a later version starts.
const DeclaredAnnotation = "kubendt/declared"

// declaredFields is the annotation's value for a node about to be deployed.
func declaredFields(node types.NodeSpec) string {
	var fields []string
	for _, f := range []struct {
		name  string
		given bool
	}{
		{"commands", len(node.Commands) > 0},
		{"readiness", len(node.Readiness) > 0},
		{"devices", len(node.Devices) > 0},
		{"privileged", node.Privileged},
		{"shellMode", strings.EqualFold(strings.TrimSpace(node.ShellMode), nodeShellMode(node))},
	} {
		if f.given {
			fields = append(fields, f.name)
		}
	}
	return strings.Join(fields, ",")
}

// ReadTopology is the topology of a namespace as it would be deployed again:
// what its nodes and links declare, not what the platform added to them.
func ReadTopology(namespace string) (types.DeployRequest, error) {
	nodes, err := readNodes(namespace)
	if err != nil {
		return types.DeployRequest{}, err
	}
	links, err := readLinks(namespace, nodes)
	if err != nil {
		return types.DeployRequest{}, err
	}
	return types.DeployRequest{Nodes: nodes, Links: links, Placement: NamespacePlacement(namespace)}, nil
}

// readNodes is GetExistingNodes with each node's environment and mounts, whose
// objects are listed once for all of them.
func readNodes(namespace string) ([]types.NodeSpec, error) {
	ctx := context.TODO()
	list, err := nodeStatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the StatefulSets: %w", err)
	}

	env := map[string]map[string]string{}
	configMapPath, secretPath := map[string]string{}, map[string]string{}
	if cms, err := stateConfigMaps(namespace).List(ctx, metav1.ListOptions{}); err != nil {
		applog.Warnf("Could not list ConfigMaps in namespace %s: %v", namespace, err)
	} else {
		for i := range cms.Items {
			env[cms.Items[i].Name] = cms.Items[i].Data
			configMapPath[cms.Items[i].Name] = cms.Items[i].Annotations[MountFilePathAnnotation]
		}
	}
	if secrets, err := stateSecrets(namespace).List(ctx, metav1.ListOptions{}); err != nil {
		applog.Warnf("Could not list Secrets in namespace %s: %v", namespace, err)
	} else {
		for i := range secrets.Items {
			secretPath[secrets.Items[i].Name] = secrets.Items[i].Annotations[MountFilePathAnnotation]
		}
	}
	files := BuildMountedFileIndex(namespace)

	var nodes []types.NodeSpec
	for i := range list.Items {
		sts := &list.Items[i]
		node := nodeOfStatefulSet(sts)
		if spec := sts.Spec.Template.Spec; len(spec.Containers) > 0 {
			for _, from := range spec.Containers[0].EnvFrom {
				if from.ConfigMapRef == nil {
					continue
				}
				data, ok := env[from.ConfigMapRef.Name]
				if !ok {
					applog.Warnf("The ConfigMap %s of node %s is not in namespace %s", from.ConfigMapRef.Name, node.Name, namespace)
				}
				for k, v := range data {
					if node.Env == nil {
						node.Env = map[string]string{}
					}
					node.Env[k] = v
				}
			}
			node.Mounts = mountsOf(namespace, spec, configMapPath, secretPath, files)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// nodeOfStatefulSet is a node as its topology declared it, but for its
// environment and its mounts, which live in objects of their own.
func nodeOfStatefulSet(sts *appsv1.StatefulSet) types.NodeSpec {
	labels, spec := sts.Spec.Template.Labels, sts.Spec.Template.Spec
	node := types.NodeSpec{
		Name:           labels["app"],
		Type:           labels["kubendt/type"],
		Driver:         labels["kubendt/driver"],
		Icon:           sts.Annotations[NodeIconAnnotation],
		Expose:         ExposeFromAnnotation(sts.Annotations[ExposeAnnotation]),
		Qemu:           IsGuestVM(labels),
		GuestDataplane: labels[DataplaneLabel] == DataplaneGuest,
		Replicas:       1,
		NodeSelector:   spec.NodeSelector,
		NodeName:       spec.NodeName,
	}
	if node.Name == "" {
		node.Name = sts.Name
	}
	if sts.Spec.Replicas != nil {
		node.Replicas = int(*sts.Spec.Replicas)
	}
	if len(spec.ImagePullSecrets) > 0 {
		node.PullSecret = spec.ImagePullSecrets[0].Name
	}
	if g := spec.TerminationGracePeriodSeconds; g != nil && *g != types.DefaultTerminationGracePeriodSeconds {
		node.TerminationGracePeriodSeconds = *g
	}
	if len(spec.Containers) == 0 {
		return node
	}
	container := spec.Containers[0]
	node.Image = container.Image

	// A StatefulSet from before the annotation says nothing: what equals the
	// driver's is taken for the driver's.
	recorded, known := sts.Annotations[DeclaredAnnotation]
	fields := strings.Split(recorded, ",")
	declared := func(field string, guess bool) bool {
		if known {
			return slices.Contains(fields, field)
		}
		return guess
	}
	driver := resolveDriverForProbe(node.Driver)

	var start, probe []string
	if p, ok := driver.(drivers_meta.StartupCommandsProvider); ok {
		start = p.StartupCommands()
	}
	if declared("commands", !slices.Equal(container.Command, start)) {
		node.Commands = container.Command
	}
	if p, ok := driver.(drivers_meta.ReadinessProbeProvider); ok {
		probe = p.ReadinessProbeCommands().Command
	}
	if r := container.ReadinessProbe; r != nil && r.Exec != nil && declared("readiness", !slices.Equal(r.Exec.Command, probe)) {
		node.Readiness = r.Exec.Command
	}
	devices := devicesOf(spec)
	if declared("devices", true) {
		for _, path := range devices {
			if !slices.Contains(DriverDevices(node.Driver), path) {
				node.Devices = append(node.Devices, types.DeviceSpec{Path: path})
			}
		}
	}
	if sc := container.SecurityContext; sc != nil && sc.Privileged != nil && *sc.Privileged {
		node.Privileged = declared("privileged", !runsPrivileged(node, len(devices)))
	}
	if mode := labels["kubendt/shell-mode"]; declared("shellMode", mode == "serial" && nodeShellMode(node) != mode) {
		node.ShellMode = mode
	}
	return node
}

// devicesOf is the devices of the worker a node's container has, the ones its
// topology lists and the ones its driver does.
func devicesOf(spec v1.PodSpec) []string {
	paths := map[string]string{}
	for _, volume := range spec.Volumes {
		if volume.HostPath != nil {
			paths[volume.Name] = volume.HostPath.Path
		}
	}
	var out []string
	for _, mount := range spec.Containers[0].VolumeMounts {
		if path, ok := paths[mount.Name]; ok {
			out = append(out, path)
		}
	}
	return out
}

// mountsOf is the files of the namespace a node's container mounts. A file in
// a Secret is told as sensitive, one no longer in the file manager as missing.
func mountsOf(namespace string, spec v1.PodSpec, configMapPath, secretPath, files map[string]string) []types.MountSpec {
	volumes := map[string]v1.Volume{}
	for _, volume := range spec.Volumes {
		volumes[volume.Name] = volume
	}
	var mounts []types.MountSpec
	for _, mount := range spec.Containers[0].VolumeMounts {
		volume := volumes[mount.Name]
		var object, path string
		switch {
		// The interface counts of a VM are the platform's, not a file.
		case volume.ConfigMap != nil && volume.ConfigMap.Name != IfaceCountsConfigMapName:
			object, path = volume.ConfigMap.Name, configMapPath[volume.ConfigMap.Name]
		case volume.Secret != nil:
			object, path = volume.Secret.SecretName, secretPath[volume.Secret.SecretName]
		default:
			continue
		}
		key := mount.SubPath
		if key == "" {
			key = object
		}
		file, exists := mountedFile(namespace, path, key, files)
		mounts = append(mounts, types.MountSpec{File: file, MountTo: mount.MountPath, Sensitive: volume.Secret != nil, Missing: !exists})
	}
	return mounts
}

// mountedFile is the path in the file manager of a mounted file and whether it
// is still there. The object that carries it records the path, right even once
// the file is gone. One from before that annotation is found by its data key.
func mountedFile(namespace, recorded, key string, files map[string]string) (string, bool) {
	if recorded != "" {
		exists, _ := NamespaceFileExists(namespace, recorded)
		return recorded, exists
	}
	if path, ok := files[key]; ok {
		return path, true
	}
	return key, false
}

// readLinks is the links of a namespace's Topologies, each told once. Both
// ends of a link carry its uid, and two pods may have several links.
func readLinks(namespace string, nodes []types.NodeSpec) ([]types.LinkSpec, error) {
	list, err := stateTopologies(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the Topologies: %w", err)
	}
	attrs, err := LoadLinkAttributes(namespace)
	if err != nil {
		applog.Warnf("Could not load the link attributes of namespace %s: %v", namespace, err)
	}
	replicas := make(map[string]int, len(nodes))
	for _, n := range nodes {
		replicas[n.Name] = n.Replicas
	}

	names, seen := linkNamesIn(list.Items), map[int]bool{}
	var links []types.LinkSpec
	for i := range list.Items {
		topology := &list.Items[i]
		pod := topology.GetName()
		labels := linkTexts(topology, uplinkLabelsAnnotation)
		entries, _, _ := unstructured.NestedSlice(topology.Object, "spec", "links")
		for _, item := range entries {
			entry, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			uid, ok := readLinkUIDValue(entry["uid"])
			if !ok || seen[uid] {
				continue
			}
			seen[uid] = true

			text := func(key string) string { s, _ := entry[key].(string); return s }
			peer := fromCRDPeerPod(text("peer_pod"))
			link := types.LinkSpec{
				Node: ConvertToNodeNameIfSingleReplica(pod, replicas), LocalIntf: text("local_intf"), LocalIP: types.OneAddr(text("local_ip")),
				PeerNode: peer, PeerIntf: text("peer_intf"), PeerIP: types.OneAddr(text("peer_ip")),
				UID: &uid, Name: names[uid],
			}
			if peer == externalNodeName {
				link.PeerLabel = uplinkLabel(topology, labels, uid)
			} else {
				link.PeerNode = ConvertToNodeNameIfSingleReplica(peer, replicas)
			}
			FillLinkAttributes(&link, pod, peer, attrs)
			links = append(links, link)
		}
	}
	return links, nil
}
