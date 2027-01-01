package helpers

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestConfigurationOffInANamespace(t *testing.T) {
	lab := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "lab", Labels: map[string]string{"kubendt/enabled": "true"}, Annotations: map[string]string{OwnerAnnotation: "alice"}}}
	cs := fakeStateClusterWith(t, nil, lab)
	forgetAccess("lab")
	t.Cleanup(func() { forgetAccess("lab") })

	of := func(pod string, kinds ...string) types.PodConfig {
		t := types.PodConfig{Pod: pod}
		for _, k := range kinds {
			t.Actions = append(t.Actions, types.ActionEntry{Type: k, Iface: "eth1"})
		}
		return t
	}
	tools := []types.PodConfig{of("r1", "link_down", "add_qdisc"), of("r2", "del_qdisc", "link_up")}
	mixed := []types.PodConfig{of("r1", "link_down", "set_ip"), of("r2", "custom", "set_ip")}

	if err := CheckConfiguration("lab", mixed); err != nil {
		t.Errorf("a namespace that says nothing has it on: %v", err)
	}
	if err := SetConfiguration("lab", false); err != nil {
		t.Fatal(err)
	}
	err := CheckConfiguration("lab", mixed)
	if !errors.Is(err, ErrConfigurationOff) || !strings.Contains(err.Error(), "set_ip and custom configure a node") {
		t.Errorf("off: %v", err)
	}
	if err := CheckConfiguration("lab", []types.PodConfig{of("r1", "ospf_enable")}); !errors.Is(err, ErrConfigurationOff) || !strings.Contains(err.Error(), "ospf_enable configures a node") {
		t.Errorf("one action: %v", err)
	}
	many := []types.PodConfig{of("r1", "set_ip", "add_route", "ospf_enable", "bgp_enable", "set_mtu")}
	if err := CheckConfiguration("lab", many); err == nil || !strings.Contains(err.Error(), "set_ip, add_route, ospf_enable and 2 more configure a node") {
		t.Errorf("a whole file is not read out: %v", err)
	}
	if err := CheckConfiguration("lab", tools); err != nil {
		t.Errorf("an interface's state and its shaping go on: %v", err)
	}
	if err := CheckConfiguration("lab", nil); err != nil {
		t.Errorf("a request of links alone: %v", err)
	}
	if access, err := ReadNamespaceAccess("lab"); err != nil || access.Configuration || !access.External || access.Owner != "alice" {
		t.Errorf("the access reads %+v, %v", access, err)
	}
	// Who is in and the external network are written without touching it.
	if err := SetNamespaceGuests("lab", map[string]string{"bob": "editor"}); err != nil {
		t.Fatal(err)
	}
	if err := SetExternal("lab", false); err != nil {
		t.Fatal(err)
	}
	if on, err := ConfigurationOn("lab"); err != nil || on {
		t.Errorf("after sharing it: %v %v", on, err)
	}
	if err := SetConfiguration("lab", true); err != nil {
		t.Fatal(err)
	}
	if err := CheckConfiguration("lab", mixed); err != nil {
		t.Errorf("on again: %v", err)
	}
	ns, _ := cs.CoreV1().Namespaces().Get(t.Context(), "lab", metav1.GetOptions{})
	if _, says := ns.Annotations[ConfigurationAnnotation]; says || ns.Annotations[ExternalAnnotation] != externalOff {
		t.Errorf("on again it says nothing, and the rest stays: %v", ns.Annotations)
	}
	forgetAccess("gone")
	if err := CheckConfiguration("gone", mixed); err == nil || errors.Is(err, ErrConfigurationOff) {
		t.Errorf("a namespace that cannot be read is an error of its own: %v", err)
	}
	if err := CheckConfiguration("gone", tools); err != nil {
		t.Errorf("what goes on anywhere asks nothing: %v", err)
	}
}

// What a namespace is made with is written on it from the start.
func TestANamespaceStartsAsAsked(t *testing.T) {
	t.Setenv(ExternalEnv, "")
	plain := newNamespace("lab", NamespaceStart{Owner: "alice"})
	for _, a := range []string{AccessAnnotation, ExternalAnnotation, ConfigurationAnnotation} {
		if _, says := plain.Annotations[a]; says {
			t.Errorf("with a name alone it says nothing of %s: %v", a, plain.Annotations)
		}
	}
	access := ParseNamespaceAccess(newNamespace("lab", NamespaceStart{Owner: "alice",
		Guests: map[string]string{"carol": "viewer", "bob": "editor"}, External: ptr.To(false), Configuration: ptr.To(false)}))
	if access.Owner != "alice" || access.Guests["bob"] != "editor" || access.Guests["carol"] != "viewer" || len(access.Guests) != 2 || access.External || access.Configuration {
		t.Errorf("made with guests and both off: %+v", access)
	}
	// Said on, it is on where the site starts them off.
	t.Setenv(ExternalEnv, "off")
	access = ParseNamespaceAccess(newNamespace("lab", NamespaceStart{External: ptr.To(true), Configuration: ptr.To(true)}))
	if !access.External || !access.Configuration {
		t.Errorf("said on: %+v", access)
	}
	if access = ParseNamespaceAccess(newNamespace("lab", NamespaceStart{})); access.External || !access.Configuration {
		t.Errorf("the site's word when nobody says: %+v", access)
	}
}

func TestTheRegistriesOfANamespace(t *testing.T) {
	registryCluster(t, testRegistries())
	for namespace, want := range map[string][]string{
		"alices": {"campus", "open"},
		"bobs":   {"open", "team"},
		"admins": {"campus", "open", "team"},
	} {
		access, err := ReadNamespaceAccess(namespace)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := NamespaceRegistries(access); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s may use %v, want %v (%v)", namespace, got, want, err)
		}
	}
}
