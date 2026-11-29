package auth

import (
	"errors"
	"testing"

	"kubendt/kubeclient"

	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"
)

// A start on a cluster that does not answer must not fall back on the
// environment's password, nor write anything, and must take the stored
// owner once the cluster is read.
func TestInitOnASilentClusterWritesNothingAndLetsNobodyIn(t *testing.T) {
	cs := fakeCluster(t, true)
	t.Setenv("KUBENDT_ADMIN_PASSWORD", "stored-password")
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(OwnerAccount, "stored-password"); !ok {
		t.Fatal("the owner's password was not stored by the first start")
	}

	// A later start, the API silent, the environment naming another password.
	homeSecrets = nil
	kubeclient.SetWaiting(true)
	t.Cleanup(func() { kubeclient.SetWaiting(false) })
	t.Setenv("KUBENDT_ADMIN_PASSWORD", "from-the-environment")
	cs.ClearActions()
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	if IsBound() {
		t.Fatal("bound to a cluster that has not answered")
	}
	for _, password := range []string{"stored-password", "from-the-environment"} {
		if _, ok := Authenticate(OwnerAccount, password); ok {
			t.Fatalf("signed in with %q while the accounts could not be read", password)
		}
	}
	if n := len(cs.Actions()); n != 0 {
		t.Fatalf("%d call(s) to a cluster that does not answer: %v", n, cs.Actions())
	}

	kubeclient.SetWaiting(false)
	if err := Bind(); err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(OwnerAccount, "stored-password"); !ok {
		t.Fatal("the stored owner does not sign in once bound")
	}
	if _, ok := Authenticate(OwnerAccount, "from-the-environment"); ok {
		t.Fatal("the environment's password replaced the stored one")
	}
}

func TestBindThatCannotReadKeepsNoStore(t *testing.T) {
	cs := fakeCluster(t, true)
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	homeSecrets = nil
	mu.Lock()
	bound = false
	mu.Unlock()
	cs.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("the API went away")
	})
	cs.ClearActions()
	if err := Bind(); err == nil {
		t.Fatal("a store that cannot be read was bound")
	}
	if IsBound() || homeSecrets != nil {
		t.Fatal("a failed bind left a store to write to")
	}
	for _, a := range cs.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("a failed bind wrote to the cluster: %v", a)
		}
	}
}
