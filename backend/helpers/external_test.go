package helpers

import (
	"errors"
	"strings"
	"testing"

	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestExternalOffInANamespace(t *testing.T) {
	lab := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "lab", Labels: map[string]string{"kubendt/enabled": "true"}, Annotations: map[string]string{OwnerAnnotation: "alice"}}}
	cs := fakeStateClusterWith(t, nil, lab)
	forgetAccess("lab")
	t.Cleanup(func() { forgetAccess("lab") })

	inside := types.LinkSpec{Node: "r1", LocalIntf: "eth1", PeerNode: "r2", PeerIntf: "eth1"}
	uplink := types.LinkSpec{Node: "r1", LocalIntf: "eth3", PeerNode: "external", PeerIntf: "ens18"}
	reversed := types.LinkSpec{Node: "external", LocalIntf: "ens19", PeerNode: "r2-0", PeerIntf: "eth4"}
	all := []types.LinkSpec{inside, uplink, reversed}

	if err := CheckExternal("lab", all); err != nil {
		t.Errorf("a namespace that says nothing has it on: %v", err)
	}
	if err := SetExternal("lab", false); err != nil {
		t.Fatal(err)
	}
	err := CheckExternal("lab", all)
	if !errors.Is(err, ErrExternalRefused) || !strings.Contains(err.Error(), "r1:eth3, r2-0:eth4 link to it") {
		t.Errorf("off, both ways round: %v", err)
	}
	if err := CheckExternal("lab", all[:1]); err != nil {
		t.Errorf("a link between nodes is not one: %v", err)
	}
	if access, err := ReadNamespaceAccess("lab"); err != nil || access.External || access.Owner != "alice" {
		t.Errorf("the access reads %+v, %v", access, err)
	}
	// Who is in is written without touching it.
	if err := SetNamespaceGuests("lab", map[string]string{"bob": "editor"}); err != nil {
		t.Fatal(err)
	}
	if err := CheckExternal("lab", all); !errors.Is(err, ErrExternalRefused) {
		t.Errorf("after sharing it: %v", err)
	}
	if err := SetExternal("lab", true); err != nil {
		t.Fatal(err)
	}
	if err := CheckExternal("lab", all); err != nil {
		t.Errorf("on again: %v", err)
	}
	ns, _ := cs.CoreV1().Namespaces().Get(t.Context(), "lab", metav1.GetOptions{})
	if _, says := ns.Annotations[ExternalAnnotation]; says {
		t.Errorf("on again it says nothing: %v", ns.Annotations)
	}
	forgetAccess("gone")
	if err := CheckExternal("gone", all); err == nil || errors.Is(err, ErrExternalRefused) {
		t.Errorf("a namespace that cannot be read is an error of its own: %v", err)
	}
}

// What a new namespace starts with is written on it, so a later change of the
// setting leaves the ones there are.
func TestExternalOfANewNamespace(t *testing.T) {
	for value, on := range map[string]bool{"": true, "on": true, " On ": true, "off": false, "false": false} {
		t.Setenv(ExternalEnv, value)
		access := ParseNamespaceAccess(newNamespace("lab", NamespaceStart{Owner: "alice"}))
		if access.External != on || access.Owner != "alice" {
			t.Errorf("%q: %+v, want %v", value, access, on)
		}
	}
}
