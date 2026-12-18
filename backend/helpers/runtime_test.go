package helpers

import "testing"

func TestRuntimeOf(t *testing.T) {
	for name, c := range map[string]struct {
		labels map[string]string
		want   string
	}{
		"runtime label":       {map[string]string{"kubendt/runtime": "qemu"}, RuntimeLabelQEMU},
		"container label":     {map[string]string{"kubendt/runtime": "k8s-linux"}, RuntimeLabelContainer},
		"legacy qemu label":   {map[string]string{"kubendt/qemu": "true"}, RuntimeLabelQEMU},
		"legacy false":        {map[string]string{"kubendt/qemu": "false"}, RuntimeLabelContainer},
		"no labels":           {map[string]string{}, RuntimeLabelContainer},
		"runtime wins legacy": {map[string]string{"kubendt/runtime": "k8s-linux", "kubendt/qemu": "true"}, RuntimeLabelContainer},
	} {
		if got := RuntimeOf(c.labels); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	if !IsGuestVM(map[string]string{"kubendt/runtime": "qemu"}) || IsGuestVM(nil) {
		t.Errorf("IsGuestVM follows RuntimeOf")
	}
	if RuntimeLabelValue(true) != "qemu" || RuntimeLabelValue(false) != "k8s-linux" {
		t.Errorf("label values")
	}
}

// A container that declares a dataplane of its own is a guest and not a VM,
// and a VM is a guest with no label saying so.
func TestIsGuest(t *testing.T) {
	for name, c := range map[string]struct {
		labels    map[string]string
		guest, vm bool
	}{
		"a VM":                       {map[string]string{"kubendt/runtime": "qemu"}, true, true},
		"a VM of before the label":   {map[string]string{"kubendt/qemu": "true"}, true, true},
		"a container with its own":   {map[string]string{"kubendt/runtime": "k8s-linux", DataplaneLabel: DataplaneGuest}, true, false},
		"a plain container":          {map[string]string{"kubendt/runtime": "k8s-linux"}, false, false},
		"another value of the label": {map[string]string{DataplaneLabel: "kernel"}, false, false},
		"no labels":                  {nil, false, false},
	} {
		if IsGuest(c.labels) != c.guest || IsGuestVM(c.labels) != c.vm {
			t.Errorf("%s: guest %v, VM %v", name, IsGuest(c.labels), IsGuestVM(c.labels))
		}
	}
}
