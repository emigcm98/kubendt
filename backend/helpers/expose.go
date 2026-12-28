package helpers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/settings"
	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// A port of a pod opened on the workers is a NodePort Service of the lab's
// namespace that selects that one replica, on a port the cluster picks. The
// Services are the state: nothing else remembers what is open.
const (
	// ExposeEnv says who may open a port. A NodePort has no login, so the
	// default keeps it to the platform's admins.
	ExposeEnv         = "KUBENDT_EXPOSE_PORTS"
	ExposeModeAdmin   = "admin"
	ExposeModeEditor  = "editor"
	ExposeModeOff     = "off"
	exposeModeDefault = ExposeModeAdmin

	// EnvQuotaExposedPorts caps the ports open in one namespace, whoever
	// opened them: the cluster's NodePort range is everybody's.
	EnvQuotaExposedPorts     = "KUBENDT_QUOTA_EXPOSED_PORTS"
	quotaExposedPortsDefault = 8

	// ExposeAnnotation keeps the ports a node declares on its StatefulSet,
	// for the replicas a scale adds and for the export.
	ExposeAnnotation = "kubendt/expose"

	exposedPodLabel = "kubendt/exposed-pod"
	podNameLabel    = "statefulset.kubernetes.io/pod-name"
)

func init() {
	settings.Register(settings.Setting{
		Key: ExposeEnv, Group: settings.GroupLabs, Label: "Exposed ports",
		Default: exposeModeDefault, Options: []string{ExposeModeAdmin, ExposeModeEditor, ExposeModeOff},
		Hint: "Who may open a node's port on the workers: admins, a namespace's editors too, or nobody. An open port has no login.",
		Check: func(v string) error {
			if _, ok := exposeModeWord(v); !ok {
				return fmt.Errorf("one of %s, %s or %s, or empty", ExposeModeAdmin, ExposeModeEditor, ExposeModeOff)
			}
			return nil
		},
	})
	settings.Register(settings.Setting{Key: EnvQuotaExposedPorts, Group: settings.GroupQuotas, Label: "Exposed ports in one namespace",
		Default: strconv.Itoa(quotaExposedPortsDefault), Check: checkQuota})
}

func exposeModeWord(raw string) (string, bool) {
	switch m := strings.ToLower(strings.TrimSpace(raw)); m {
	case "":
		return exposeModeDefault, true
	case ExposeModeAdmin, ExposeModeEditor, ExposeModeOff:
		return m, true
	}
	return "", false
}

// ExposeMode is who may open a port. A value that is none of the three
// counts as the default, the strictest one that still works.
func ExposeMode() string {
	if m, ok := exposeModeWord(settings.Value(ExposeEnv)); ok {
		return m
	}
	return exposeModeDefault
}

// ErrExposeRefused is what opening a port answers to an account the setting
// leaves out.
var ErrExposeRefused = errors.New("exposing ports is not allowed")

// MayExpose says whether an account that may edit the namespace may open a
// port in it, admin telling a platform admin apart.
func MayExpose(admin bool) error {
	switch ExposeMode() {
	case ExposeModeOff:
		return fmt.Errorf("%w: it is turned off on this platform (%s)", ErrExposeRefused, ExposeEnv)
	case ExposeModeAdmin:
		if !admin {
			return fmt.Errorf("%w: only an admin may open a port on the workers (%s)", ErrExposeRefused, ExposeEnv)
		}
	}
	return nil
}

func exposeProtocol(raw string) (string, bool) {
	switch p := strings.ToLower(strings.TrimSpace(raw)); p {
	case "", "tcp":
		return "tcp", true
	case "udp":
		return "udp", true
	}
	return "", false
}

// NormalizeExpose checks a node's declared ports and fills in the protocol.
func NormalizeExpose(specs []types.ExposeSpec) ([]types.ExposeSpec, error) {
	out := make([]types.ExposeSpec, 0, len(specs))
	seen := map[string]bool{}
	for _, e := range specs {
		proto, ok := exposeProtocol(e.Protocol)
		if !ok {
			return nil, fmt.Errorf("expose: protocol %q is not tcp or udp", e.Protocol)
		}
		if e.Port < 1 || e.Port > 65535 {
			return nil, fmt.Errorf("expose: port %d is not between 1 and 65535", e.Port)
		}
		key := fmt.Sprintf("%d/%s", e.Port, proto)
		if seen[key] {
			return nil, fmt.Errorf("expose: port %s is listed twice", key)
		}
		seen[key] = true
		out = append(out, types.ExposeSpec{Port: e.Port, Protocol: proto})
	}
	return out, nil
}

// exposeAnnotationValue writes the declared ports as "80/tcp,53/udp".
func exposeAnnotationValue(specs []types.ExposeSpec) string {
	parts := make([]string, 0, len(specs))
	for _, e := range specs {
		proto, _ := exposeProtocol(e.Protocol)
		parts = append(parts, fmt.Sprintf("%d/%s", e.Port, proto))
	}
	return strings.Join(parts, ",")
}

// ExposeFromAnnotation reads the declared ports back.
func ExposeFromAnnotation(v string) []types.ExposeSpec {
	var out []types.ExposeSpec
	for _, part := range strings.Split(v, ",") {
		port, proto, _ := strings.Cut(strings.TrimSpace(part), "/")
		n, err := strconv.Atoi(port)
		p, ok := exposeProtocol(proto)
		if err != nil || !ok {
			continue
		}
		out = append(out, types.ExposeSpec{Port: n, Protocol: p})
	}
	return out
}

// DeclaredPorts counts the ports a set of nodes asks for, replicas included.
func DeclaredPorts(nodes []types.NodeSpec) int {
	n := 0
	for _, node := range nodes {
		n += replicasOf(node.Replicas) * len(node.Expose)
	}
	return n
}

var exposeServices = func(namespace string) corev1client.ServiceInterface {
	return kubeclient.Clientset.CoreV1().Services(namespace)
}

func exposeServiceName(pod string, port int, proto string) string {
	name := fmt.Sprintf("expose-%s-%d-%s", pod, port, proto)
	if len(name) <= 63 {
		return name
	}
	sum := sha1.Sum([]byte(name))
	return "expose-" + hex.EncodeToString(sum[:])[:20]
}

func exposedOf(svc *corev1.Service) (string, types.ExposedPort, bool) {
	pod := svc.Labels[exposedPodLabel]
	if pod == "" || len(svc.Spec.Ports) == 0 {
		return "", types.ExposedPort{}, false
	}
	p := svc.Spec.Ports[0]
	return pod, types.ExposedPort{Port: int(p.Port), Protocol: strings.ToLower(string(p.Protocol)), NodePort: int(p.NodePort)}, true
}

func listExposeServices(namespace string) ([]corev1.Service, error) {
	list, err := exposeServices(namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: exposedPodLabel})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

// ExposedPorts lists what is open in a namespace, by pod.
func ExposedPorts(namespace string) (map[string][]types.ExposedPort, error) {
	items, err := listExposeServices(namespace)
	if err != nil {
		return nil, fmt.Errorf("could not list the exposed ports of %s: %w", namespace, err)
	}
	out := map[string][]types.ExposedPort{}
	for i := range items {
		if pod, port, ok := exposedOf(&items[i]); ok {
			out[pod] = append(out[pod], port)
		}
	}
	for pod := range out {
		ports := out[pod]
		sort.Slice(ports, func(i, j int) bool {
			if ports[i].Port != ports[j].Port {
				return ports[i].Port < ports[j].Port
			}
			return ports[i].Protocol < ports[j].Protocol
		})
	}
	return out, nil
}

// CheckExposeQuota says whether a namespace may hold extra more open ports.
func CheckExposeQuota(namespace string, extra int) error {
	limit := quotaExposedPortsDefault
	if raw := strings.TrimSpace(settings.Value(EnvQuotaExposedPorts)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			limit = n
		}
	}
	if limit == 0 || extra <= 0 {
		return nil
	}
	items, err := listExposeServices(namespace)
	if err != nil {
		return fmt.Errorf("could not count the exposed ports of %s: %w", namespace, err)
	}
	if len(items)+extra > limit {
		return fmt.Errorf("%w: %s would have %d exposed ports of %d", ErrQuotaExceeded, namespace, len(items)+extra, limit)
	}
	return nil
}

// ExposePort opens a port of a pod, or answers the one already open.
func ExposePort(namespace, pod string, port int, protocol string) (types.ExposedPort, error) {
	proto, ok := exposeProtocol(protocol)
	if !ok {
		return types.ExposedPort{}, fmt.Errorf("protocol %q is not tcp or udp", protocol)
	}
	if port < 1 || port > 65535 {
		return types.ExposedPort{}, fmt.Errorf("port %d is not between 1 and 65535", port)
	}
	name := exposeServiceName(pod, port, proto)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{exposedPodLabel: pod}},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeNodePort,
			Selector: map[string]string{podNameLabel: pod},
			Ports: []corev1.ServicePort{{
				Port: int32(port), TargetPort: intstr.FromInt32(int32(port)), Protocol: corev1.Protocol(strings.ToUpper(proto)),
			}},
		},
	}
	made, err := exposeServices(namespace).Create(context.TODO(), svc, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		made, err = exposeServices(namespace).Get(context.TODO(), name, metav1.GetOptions{})
	}
	if err != nil {
		return types.ExposedPort{}, fmt.Errorf("could not expose port %d/%s of %s: %w", port, proto, pod, err)
	}
	_, out, _ := exposedOf(made)
	return out, nil
}

// UnexposePort closes a port of a pod. One that is not open is no error.
func UnexposePort(namespace, pod string, port int, protocol string) error {
	proto, ok := exposeProtocol(protocol)
	if !ok {
		return fmt.Errorf("protocol %q is not tcp or udp", protocol)
	}
	err := exposeServices(namespace).Delete(context.TODO(), exposeServiceName(pod, port, proto), metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("could not close port %d/%s of %s: %w", port, proto, pod, err)
	}
	return nil
}

// ExposeDeclared opens, on the pods given, the ports their nodes declare.
// It goes on after a failure and answers the first one.
func ExposeDeclared(namespace string, nodes []types.NodeSpec, pods []string) error {
	declared := map[string][]types.ExposeSpec{}
	for _, n := range nodes {
		if len(n.Expose) > 0 {
			declared[n.Name] = n.Expose
		}
	}
	if len(declared) == 0 {
		return nil
	}
	var first error
	for _, pod := range pods {
		base, _, ok := SplitIndexedPodName(pod)
		if !ok {
			continue
		}
		for _, e := range declared[base] {
			if _, err := ExposePort(namespace, pod, e.Port, e.Protocol); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// PruneExposedPorts closes the ports of pods the namespace no longer
// declares, after a node or a replica went. keep nil closes every one.
func PruneExposedPorts(namespace string, keep []types.NodeSpec) {
	items, err := listExposeServices(namespace)
	if err != nil {
		applog.Warnf("Could not list the exposed ports of %s: %v", namespace, err)
		return
	}
	replicas := map[string]int{}
	for _, n := range keep {
		replicas[n.Name] = replicasOf(n.Replicas)
	}
	for i := range items {
		base, idx, ok := SplitIndexedPodName(items[i].Labels[exposedPodLabel])
		if ok && idx < replicas[base] {
			continue
		}
		if err := exposeServices(namespace).Delete(context.TODO(), items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			applog.Warnf("Could not close the exposed port %s of %s: %v", items[i].Name, namespace, err)
		}
	}
}
