package helpers

import (
	"errors"
	"reflect"
	"testing"

	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

func withExposeServices(t *testing.T) {
	t.Helper()
	cs := fake.NewClientset()
	prev := exposeServices
	exposeServices = func(namespace string) corev1client.ServiceInterface { return cs.CoreV1().Services(namespace) }
	t.Cleanup(func() { exposeServices = prev })
}

func TestExposeMode(t *testing.T) {
	for raw, want := range map[string]string{"": ExposeModeAdmin, "admin": ExposeModeAdmin, " Editor ": ExposeModeEditor, "off": ExposeModeOff, "anyone": ExposeModeAdmin} {
		t.Setenv(ExposeEnv, raw)
		if got := ExposeMode(); got != want {
			t.Errorf("%q: got %s, want %s", raw, got, want)
		}
	}
	for _, c := range []struct {
		mode    string
		admin   bool
		refused bool
	}{
		{"", true, false}, {"", false, true},
		{"editor", false, false}, {"editor", true, false},
		{"off", true, true}, {"off", false, true},
	} {
		t.Setenv(ExposeEnv, c.mode)
		err := MayExpose(c.admin)
		if (err != nil) != c.refused || (err != nil && !errors.Is(err, ErrExposeRefused)) {
			t.Errorf("mode %q, admin %v: %v", c.mode, c.admin, err)
		}
	}
}

func TestNormalizeExpose(t *testing.T) {
	got, err := NormalizeExpose([]types.ExposeSpec{{Port: 80}, {Port: 53, Protocol: "UDP"}, {Port: 53, Protocol: "tcp"}})
	want := []types.ExposeSpec{{Port: 80, Protocol: "tcp"}, {Port: 53, Protocol: "udp"}, {Port: 53, Protocol: "tcp"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	for name, bad := range map[string][]types.ExposeSpec{
		"port 0":           {{Port: 0}},
		"a port too high":  {{Port: 65536}},
		"another protocol": {{Port: 80, Protocol: "sctp"}},
		"a port twice":     {{Port: 80}, {Port: 80, Protocol: "tcp"}},
	} {
		if _, err := NormalizeExpose(bad); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	// What the StatefulSet keeps reads back as it was declared.
	if back := ExposeFromAnnotation(exposeAnnotationValue(want)); !reflect.DeepEqual(back, want) {
		t.Errorf("the annotation reads back as %v", back)
	}
	if n := DeclaredPorts([]types.NodeSpec{{Name: "a", Replicas: 3, Expose: want[:2]}, {Name: "b", Expose: want[:1]}, {Name: "c"}}); n != 7 {
		t.Errorf("declared ports: %d", n)
	}
}

func TestExposePorts(t *testing.T) {
	withExposeServices(t)
	first, err := ExposePort("lab", "web-0", 80, "")
	if err != nil || first.Port != 80 || first.Protocol != "tcp" {
		t.Fatalf("expose: %+v, %v", first, err)
	}
	svc, err := exposeServices("lab").Get(t.Context(), "expose-web-0-80-tcp", metav1.GetOptions{})
	if err != nil || svc.Spec.Type != corev1.ServiceTypeNodePort || svc.Spec.Selector[podNameLabel] != "web-0" || svc.Spec.Ports[0].NodePort != 0 || svc.Spec.Ports[0].TargetPort.IntValue() != 80 {
		t.Fatalf("the Service selects the one replica and names no node port: %+v, %v", svc, err)
	}
	if _, err := ExposePort("lab", "web-0", 80, "tcp"); err != nil {
		t.Errorf("opening it again: %v", err)
	}
	if _, err := ExposePort("lab", "web-0", 53, "udp"); err != nil {
		t.Errorf("udp: %v", err)
	}
	if _, err := ExposePort("lab", "web-1", 80, "tcp"); err != nil {
		t.Errorf("another replica: %v", err)
	}
	got, err := ExposedPorts("lab")
	if err != nil || len(got) != 2 || len(got["web-0"]) != 2 || got["web-0"][0].Port != 53 || got["web-0"][1].Port != 80 || len(got["web-1"]) != 1 {
		t.Errorf("listing by pod, in port order: %v, %v", got, err)
	}

	t.Setenv(EnvQuotaExposedPorts, "4")
	if err := CheckExposeQuota("lab", 1); err != nil {
		t.Errorf("the fourth fits: %v", err)
	}
	if err := CheckExposeQuota("lab", 2); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("the fifth does not: %v", err)
	}
	t.Setenv(EnvQuotaExposedPorts, "0")
	if err := CheckExposeQuota("lab", 50); err != nil {
		t.Errorf("0 is no limit: %v", err)
	}
	t.Setenv(EnvQuotaExposedPorts, "")
	if err := CheckExposeQuota("lab", quotaExposedPortsDefault-2); !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("unset, the default applies: %v", err)
	}

	// A replica that went takes its ports, a node that stays keeps them.
	PruneExposedPorts("lab", []types.NodeSpec{{Name: "web", Replicas: 1}})
	if got, _ := ExposedPorts("lab"); len(got) != 1 || len(got["web-0"]) != 2 {
		t.Errorf("after the scale down: %v", got)
	}
	if err := UnexposePort("lab", "web-0", 53, "udp"); err != nil {
		t.Errorf("close: %v", err)
	}
	if err := UnexposePort("lab", "web-0", 53, "udp"); err != nil {
		t.Errorf("closing what is not open: %v", err)
	}
	PruneExposedPorts("lab", nil)
	if got, _ := ExposedPorts("lab"); len(got) != 0 {
		t.Errorf("after the clear: %v", got)
	}
}

func TestExposeDeclared(t *testing.T) {
	withExposeServices(t)
	nodes := []types.NodeSpec{
		{Name: "web", Replicas: 2, Expose: []types.ExposeSpec{{Port: 80, Protocol: "tcp"}, {Port: 443, Protocol: "tcp"}}},
		{Name: "host", Replicas: 1},
	}
	if err := ExposeDeclared("lab", nodes, []string{"web-1", "host-0"}); err != nil {
		t.Fatal(err)
	}
	got, _ := ExposedPorts("lab")
	if len(got) != 1 || len(got["web-1"]) != 2 {
		t.Errorf("only the pods named get their node's ports: %v", got)
	}
}

func TestExposeServiceName(t *testing.T) {
	if got := exposeServiceName("web-0", 80, "tcp"); got != "expose-web-0-80-tcp" {
		t.Errorf("got %s", got)
	}
	long := exposeServiceName("a-node-with-a-name-as-long-as-a-statefulset-allows-it-to-be-0", 65535, "udp")
	if len(long) > 63 || long == exposeServiceName("a-node-with-a-name-as-long-as-a-statefulset-allows-it-to-be-1", 65535, "udp") {
		t.Errorf("a long pod name still gives a name of its own that fits: %s", long)
	}
}
