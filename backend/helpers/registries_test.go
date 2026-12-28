package helpers

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func labOf(name, owner string, registries ...string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"kubendt/enabled": "true"},
		Annotations: map[string]string{OwnerAnnotation: owner, RegistriesAnnotation: strings.Join(registries, ",")}}}
}

// registryCluster is a cluster of three labs, one of alice's, one of bob's and
// one of an admin's, with these registries.
func registryCluster(t *testing.T, registries []Registry, more ...runtime.Object) *fake.Clientset {
	t.Helper()
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	objs := append([]runtime.Object{labOf("alices", "alice"), labOf("bobs", "bob", "team"), labOf("admins", "adm")}, more...)
	for _, r := range registries {
		objs = append(objs, r.secret())
	}
	cs := fakeStateClusterWith(t, nil, objs...)
	prev := usesAll
	usesAll = func(owner string) bool { return owner == "" || owner == "adm" }
	forget := func() {
		for _, ns := range []string{"alices", "bobs", "admins"} {
			forgetAccess(ns)
		}
	}
	forget()
	t.Cleanup(func() { usesAll = prev; forget() })
	return cs
}

func testRegistries() []Registry {
	return []Registry{
		{Name: "campus", Address: "reg.example.org", Username: "u", Password: "p", Users: []string{"alice"}},
		{Name: "team", Address: "reg.example.org/team", Username: "tu", Password: "tp"},
		{Name: "open", Address: "docker.io/acme", Username: "o", Password: "op", Everyone: true},
	}
}

func TestRegistryAddress(t *testing.T) {
	for given, want := range map[string]string{
		"https://Reg.Example.org/":   "reg.example.org",
		"reg.example.org/a/b/":       "reg.example.org/a/b",
		"reg.example.org/a/b/*":      "reg.example.org/a/b",
		"reg.example.org/a*":         "",
		"localhost:5000":             "localhost:5000",
		"registry-1.docker.io/acme":  "docker.io/acme",
		"10.0.0.4:5000/net":          "10.0.0.4:5000/net",
		"http://reg.example.org":     "",
		"registry":                   "",
		"":                           "",
		"reg.example.org/a:1":        "",
		"reg.example.org/a b":        "",
		"user:pw@reg.example.org":    "",
		"reg.example.org/../etc":     "",
		"reg.example.org/a?x=1":      "",
		"https://https://reg.org/xx": "",
	} {
		got, err := NormalizeRegistryAddress(given)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", given, got, err, want)
		}
	}
}

func TestRegistryFields(t *testing.T) {
	good := Registry{Name: "campus", Address: "https://reg.example.org/net", Username: " u ", Password: "p",
		Images: []string{"xrd-router:24.4.2-4", "reg.example.org/net/xrd-router:24.4.2-4", " ", "sub/exos@sha256:" + strings.Repeat("a", 64), "probe", "reg.example.org/net/sub/probe/", "probe:latest"}}
	if err := good.CheckFields(); err != nil {
		t.Fatal(err)
	}
	want := []string{"reg.example.org/net/xrd-router:24.4.2-4", "reg.example.org/net/sub/exos@sha256:" + strings.Repeat("a", 64), "reg.example.org/net/probe", "reg.example.org/net/sub/probe", "reg.example.org/net/probe:latest"}
	if !slices.Equal(good.Images, want) || good.Address != "reg.example.org/net" || good.Username != "u" {
		t.Errorf("%+v", good)
	}
	again := good
	again.Images = slices.Clone(good.Images)
	if err := again.CheckFields(); err != nil || !reflect.DeepEqual(again, good) {
		t.Errorf("what is kept passes and stays: %+v %v", again, err)
	}
	for name, change := range map[string]func(*Registry){
		"no name":                       func(r *Registry) { r.Name = "" },
		"a name with a dot":             func(r *Registry) { r.Name = "a.b" },
		"no password":                   func(r *Registry) { r.Password = "" },
		"a colon in the username":       func(r *Registry) { r.Username = "a:b" },
		"every image of a path":         func(r *Registry) { r.Images = []string{"sub/*"} },
		"an image name with a space":    func(r *Registry) { r.Images = []string{"xrd router:1"} },
		"an image name going up":        func(r *Registry) { r.Images = []string{"../x:1"} },
		"all of Docker Hub for a few":   func(r *Registry) { r.Address, r.Images = "docker.io", nil },
		"an image of another registry":  func(r *Registry) { r.Images = []string{"other.org/x:1"} },
		"an image with a strange tag":   func(r *Registry) { r.Images = []string{"x:a,b"} },
		"a digest that is not a digest": func(r *Registry) { r.Images = []string{"x@sha256:12"} },
	} {
		r := good
		change(&r)
		if err := r.CheckFields(); err == nil {
			t.Errorf("%s: accepted as %+v", name, r)
		}
	}
	acme := Registry{Name: "acme", Address: "docker.io/acme", Username: "u", Password: "p", Images: []string{"acme/x:1", "y:1", "docker.io/acme/x:1"}}
	if err := acme.CheckFields(); err != nil || !slices.Equal(acme.Images, []string{"docker.io/acme/x:1", "docker.io/acme/y:1"}) {
		t.Errorf("Docker Hub's short names: %v %v", acme.Images, err)
	}
	hub := Registry{Name: "hub", Address: "docker.io", Username: "u", Password: "p", Everyone: true}
	if err := hub.CheckFields(); err != nil {
		t.Errorf("Docker Hub for everyone: %v", err)
	}
}

func TestImageBelongsToTheLongestAddress(t *testing.T) {
	registries := testRegistries()
	for image, want := range map[string]string{
		"reg.example.org/x:1":        "campus",
		"reg.example.org/team/x:1":   "team",
		"reg.example.org/teams/x:1":  "campus",
		"REG.example.org/team/x:1":   "team",
		"reg.example.org.evil.com/x": "",
		"acme/x:1":                   "open",
		"docker.io/acme/x@sha256:aa": "open",
		"alpine:3.24.2":              "",
		"localhost/xrd-router:1":     "",
	} {
		got := ""
		if r := registryFor(image, registries); r != nil {
			got = r.Name
		}
		if got != want {
			t.Errorf("%s is of %q, want %q", image, got, want)
		}
	}
}

func pullsOf(t *testing.T, namespace string, before []types.NodeSpec, nodes ...types.NodeSpec) ([]string, []string, error) {
	t.Helper()
	refs := make([]*types.NodeSpec, len(nodes))
	for i := range nodes {
		refs[i] = &nodes[i]
	}
	needed, err := ResolvePulls(namespace, refs, before)
	var secrets, names []string
	for _, n := range nodes {
		secrets = append(secrets, n.PullSecret)
	}
	for _, r := range needed {
		names = append(names, r.Name)
	}
	return secrets, names, err
}

func TestWhoMayPullWhat(t *testing.T) {
	registryCluster(t, testRegistries())
	campus, team := types.NodeSpec{Name: "a", Image: "reg.example.org/x:1"}, types.NodeSpec{Name: "b", Image: "reg.example.org/team/x:1"}
	plain, open := types.NodeSpec{Name: "c", Image: "alpine:3.24.2"}, types.NodeSpec{Name: "d", Image: "acme/x:1"}

	for name, tc := range map[string]struct {
		namespace string
		nodes     []types.NodeSpec
		refused   bool
		secrets   []string
		needed    []string
	}{
		"its owner is among the accounts":       {"alices", []types.NodeSpec{campus, plain, campus}, false, []string{"kubendt-registry-campus", "", "kubendt-registry-campus"}, []string{"campus"}},
		"the namespace was given it":            {"bobs", []types.NodeSpec{team, open}, false, []string{"kubendt-registry-team", "kubendt-registry-open"}, []string{"team", "open"}},
		"a part of a registry is not the whole": {"bobs", []types.NodeSpec{campus}, true, nil, nil},
		"nor the whole a part":                  {"alices", []types.NodeSpec{team}, true, nil, nil},
		"an admin's namespace uses all":         {"admins", []types.NodeSpec{campus, team}, false, []string{"kubendt-registry-campus", "kubendt-registry-team"}, []string{"campus", "team"}},
	} {
		secrets, needed, err := pullsOf(t, tc.namespace, nil, tc.nodes...)
		if tc.refused {
			if !errors.Is(err, ErrRegistryRefused) || !strings.Contains(err.Error(), tc.nodes[0].Image) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || !slices.Equal(secrets, tc.secrets) || !slices.Equal(needed, tc.needed) {
			t.Errorf("%s: %v %v %v", name, secrets, needed, err)
		}
	}
}

// A node that runs an image goes on with it when its access was taken away or
// its registry deleted, and may not move to another image of it.
func TestAnUpdatedNodeKeepsWhatItRuns(t *testing.T) {
	registryCluster(t, testRegistries())
	before := []types.NodeSpec{{Name: "a", Image: "reg.example.org/x:1", PullSecret: "kubendt-registry-campus"}, {Name: "g", Image: "gone.example.org/x:1", PullSecret: "kubendt-registry-gone"}}

	secrets, needed, err := pullsOf(t, "bobs", before, types.NodeSpec{Name: "a", Image: "reg.example.org/x:1", Icon: "firewall"}, types.NodeSpec{Name: "g", Image: "gone.example.org/x:1"})
	if err != nil || !slices.Equal(secrets, []string{"kubendt-registry-campus", "kubendt-registry-gone"}) || len(needed) != 0 {
		t.Errorf("kept: %v %v %v", secrets, needed, err)
	}
	if _, _, err := pullsOf(t, "bobs", before, types.NodeSpec{Name: "a", Image: "reg.example.org/x:2"}); !errors.Is(err, ErrRegistryRefused) {
		t.Errorf("another image of it: %v", err)
	}
	if _, _, err := pullsOf(t, "bobs", before, types.NodeSpec{Name: "new", Image: "reg.example.org/x:1"}); !errors.Is(err, ErrRegistryRefused) {
		t.Errorf("another node with it: %v", err)
	}
	secrets, _, err = pullsOf(t, "bobs", before, types.NodeSpec{Name: "a", Image: "alpine:3.24.2"})
	if err != nil || secrets[0] != "" {
		t.Errorf("a public image needs none: %v %v", secrets, err)
	}
}

func dockerConfig(t *testing.T, cs *fake.Clientset, namespace, name string) string {
	t.Helper()
	s, err := cs.CoreV1().Secrets(namespace).Get(context.TODO(), name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	if s.Type != corev1.SecretTypeDockerConfigJson {
		t.Errorf("%s/%s is a %s", namespace, name, s.Type)
	}
	return string(s.Data[corev1.DockerConfigJsonKey])
}

func pulling(namespace, name, secret string) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}, Spec: appsv1.StatefulSetSpec{Replicas: ptr.To(int32(1)),
		Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{ImagePullSecrets: []corev1.LocalObjectReference{{Name: secret}}}}}}
}

func TestPullSecretsComeAndGo(t *testing.T) {
	registries := testRegistries()
	cs := registryCluster(t, registries, pulling("alices", "a", "kubendt-registry-campus"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "mine", Namespace: "alices"}, Type: corev1.SecretTypeDockerConfigJson})
	for range 2 {
		if err := GivePullSecrets("alices", registries); err != nil {
			t.Fatal(err)
		}
	}
	want := `{"auths":{"reg.example.org/team":{"auth":"dHU6dHA=","password":"tp","username":"tu"}}}`
	if got := dockerConfig(t, cs, "alices", "kubendt-registry-team"); got != want {
		t.Errorf("the credential: %s", got)
	}
	DropUnusedPullSecrets("alices")
	list, _ := cs.CoreV1().Secrets("alices").List(context.TODO(), metav1.ListOptions{})
	var left []string
	for _, s := range list.Items {
		left = append(left, s.Name)
	}
	slices.Sort(left)
	if !slices.Equal(left, []string{"kubendt-registry-campus", "mine"}) {
		t.Errorf("left in the lab: %v", left)
	}
}

func TestANewTokenReachesTheLabs(t *testing.T) {
	registries := testRegistries()
	cs := registryCluster(t, registries)
	for _, ns := range []string{"alices", "admins"} {
		if err := GivePullSecrets(ns, registries[:1]); err != nil {
			t.Fatal(err)
		}
	}
	was, err := GetRegistry("campus")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := was.With(types.UpdateRegistryRequest{Username: ptr.To("other")}); err == nil {
		t.Error("another username with the old password")
	}
	r, err := was.With(types.UpdateRegistryRequest{Username: ptr.To("u"), Password: ptr.To("p2"), Users: &[]string{}, Namespaces: &[]string{"bobs"}})
	if err != nil || r.Address != was.Address || r.Username != "u" {
		t.Fatalf("%+v %v", r, err)
	}
	if err := SaveRegistry(r); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"alices", "admins"} {
		if got := dockerConfig(t, cs, ns, "kubendt-registry-campus"); !strings.Contains(got, `"password":"p2"`) {
			t.Errorf("%s has %s", ns, got)
		}
	}
	if got := dockerConfig(t, cs, "bobs", "kubendt-registry-campus"); got != "" {
		t.Errorf("a namespace that may use it holds it only once a node does: %s", got)
	}
	// The access moved from alice to bob's namespace, which kept its other one.
	if _, _, err := pullsOf(t, "alices", nil, types.NodeSpec{Name: "a", Image: "reg.example.org/x:1"}); !errors.Is(err, ErrRegistryRefused) {
		t.Errorf("alice lost it: %v", err)
	}
	if _, _, err := pullsOf(t, "bobs", nil, types.NodeSpec{Name: "a", Image: "reg.example.org/x:1"}, types.NodeSpec{Name: "b", Image: "reg.example.org/team/x:1"}); err != nil {
		t.Errorf("bob's namespace has both: %v", err)
	}
	shown, err := ShowRegistries()
	if err != nil || !slices.Equal(shown[0].UsedBy, []string{"admins", "alices"}) || !slices.Equal(shown[0].Namespaces, []string{"bobs"}) {
		t.Errorf("shown: %+v %v", shown, err)
	}
}

func TestRegistriesAreMadeAndForgotten(t *testing.T) {
	cs := registryCluster(t, testRegistries())
	fresh := Registry{Name: "new", Address: "new.example.org", Username: "u", Password: "p", Images: []string{"new.example.org/x:1", "new.example.org/y:2"}, Users: []string{"alice", "bob"}, Namespaces: []string{"bobs"}}
	for name, r := range map[string]Registry{"name": {Name: "campus", Address: "z.example.org"}, "address": {Name: "z", Address: "docker.io/acme"}} {
		if err := RegistryTaken(r); !errors.Is(err, ErrRegistryExists) {
			t.Errorf("the same %s: %v", name, err)
		}
	}
	if err := RegistryTaken(fresh); err != nil {
		t.Fatal(err)
	}
	if err := CreateRegistry(fresh); err != nil {
		t.Fatal(err)
	}
	if got, err := GetRegistry("new"); err != nil || !reflect.DeepEqual(got, fresh) {
		t.Errorf("read back: %+v %v", got, err)
	}
	if err := RemoveAccountFromRegistries("alice"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"campus", "new"} {
		if r, _ := GetRegistry(name); slices.Contains(r.Users, "alice") {
			t.Errorf("alice is still in %s", name)
		}
	}
	if err := GivePullSecrets("bobs", []Registry{fresh}); err != nil {
		t.Fatal(err)
	}
	labs, err := DeleteRegistry("new")
	if err != nil || !slices.Equal(labs, []string{"bobs"}) {
		t.Errorf("deleted: %v %v", labs, err)
	}
	ns, _ := cs.CoreV1().Namespaces().Get(context.TODO(), "bobs", metav1.GetOptions{})
	if ns.Annotations[RegistriesAnnotation] != "team" {
		t.Errorf("bob's namespace is left with %q", ns.Annotations[RegistriesAnnotation])
	}
	if dockerConfig(t, cs, "bobs", "kubendt-registry-new") == "" {
		t.Error("the lab that ran it lost its credential")
	}
	if err := RegistryTaken(fresh); !errors.Is(err, ErrRegistryExists) || !strings.Contains(err.Error(), "bobs") {
		t.Errorf("its name while a lab holds it: %v", err)
	}
	if _, err := DeleteRegistry("new"); !errors.Is(err, ErrRegistryNotFound) {
		t.Errorf("twice: %v", err)
	}
	if _, err := GetRegistry("new"); !errors.Is(err, ErrRegistryNotFound) {
		t.Errorf("gone: %v", err)
	}
}

// The pull Secret of a node is on its pods and is read back, and is no part of
// its topology.
func TestAPodNamesItsPullSecret(t *testing.T) {
	registryCluster(t, nil)
	readLab(t, fake.NewClientset(), nil)
	node := types.NodeSpec{Name: "r1", Image: "reg.example.org/x:1", Type: "host", Driver: "HostDriver", Replicas: 1, PullSecret: "kubendt-registry-campus"}
	sts := networkStatefulSet("lab", "r1-env", node, nil, nil)
	if refs := sts.Spec.Template.Spec.ImagePullSecrets; len(refs) != 1 || refs[0].Name != node.PullSecret {
		t.Errorf("on the pod: %v", refs)
	}
	if got := nodeOfStatefulSet(sts); got.PullSecret != node.PullSecret {
		t.Errorf("read back: %+v", got)
	}
	other := node
	other.PullSecret = ""
	if changed := changedFields("lab", node, other); len(changed) != 0 {
		t.Errorf("it is no change of the node: %v", changed)
	}
	if refs := networkStatefulSet("lab", "r1-env", other, nil, nil).Spec.Template.Spec.ImagePullSecrets; len(refs) != 0 {
		t.Errorf("a public image names none: %v", refs)
	}
}

func TestImagesTellTheirDrivers(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	known := imagesOfDrivers()
	own, old, mirror, none := coverImage(known, "reg.example.org/xrd-router:24.4.2-4"), coverImage(known, "reg.example.org/xrd-router:9"), coverImage(known, "reg.example.org/frr:10.7.1"), coverImage(known, "reg.example.org/mystery:1")
	if !slices.Equal(own.Drivers, []string{"XRDRouterDriver"}) || len(own.Tried) != 0 {
		t.Errorf("the driver's own: %+v", own)
	}
	if len(old.Drivers) != 0 || len(old.Tried) != 1 || old.Tried[0].Driver != "XRDRouterDriver" || !strings.HasPrefix(old.Tried[0].Image, "localhost/xrd-router:24") {
		t.Errorf("another version: %+v", old)
	}
	if len(mirror.Drivers) != 0 || len(mirror.Tried) == 0 || !strings.HasPrefix(mirror.Tried[0].Image, "quay.io/") {
		t.Errorf("another's image under its name: %+v", mirror)
	}
	if len(none.Drivers) != 0 || len(none.Tried) != 0 || none.Drivers == nil || none.Tried == nil {
		t.Errorf("no driver's: %+v", none)
	}
}

func TestTheImagesOfANamespace(t *testing.T) {
	at, _ := aRegistry(t, true, map[string][]string{"xrd-router": {"24.4.2-4", "9"}, "probe": {"1", "2"}, "team/xrd-router": {"24.4.2-4"}})
	registries := testRegistries()[:2]
	for i := range registries {
		registries[i].Username, registries[i].Password = "u", "p"
	}
	registries[0].Address, registries[0].Images = at, []string{at + "/probe:1", at + "/gone", at + "/gone:1", at + "/team/xrd-router:24.4.2-4"}
	registries[1].Address = at + "/team"
	registryCluster(t, registries)

	of := func(namespace string) (out []string) {
		images, err := NamespaceImages(namespace)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range images {
			out = append(out, i.Registry+" "+strings.TrimPrefix(i.Image, at+"/"))
		}
		return out
	}
	// An image a longer address takes is not offered as the shorter one's, nor
	// one that is not there.
	if got, want := of("alices"), []string{"campus xrd-router:24.4.2-4", "campus xrd-router:9", "campus probe:1"}; !slices.Equal(got, want) {
		t.Errorf("alice's: %v, want %v", got, want)
	}
	if got, want := of("bobs"), []string{"team team/xrd-router:24.4.2-4"}; !slices.Equal(got, want) {
		t.Errorf("bob's: %v, want %v", got, want)
	}
	if got := of("admins"); len(got) != 4 {
		t.Errorf("an admin's: %v", got)
	}
}
