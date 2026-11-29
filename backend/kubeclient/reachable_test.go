package kubeclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// clientFor points the package's clientset at a test server for one test.
func clientFor(t *testing.T, url string) {
	t.Helper()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: url})
	if err != nil {
		t.Fatal(err)
	}
	prev := Clientset
	Clientset = cs
	resetReach()
	t.Cleanup(func() {
		Clientset = prev
		resetReach()
		SetWaiting(false)
	})
}

func TestProbeTellsAClusterThatIsThereFromOneThatIsNot(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusUnauthorized {
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Unauthorized","code":401}`))
			return
		}
		if status != http.StatusOK {
			_, _ = w.Write([]byte(`<html>502 Bad Gateway</html>`))
			return
		}
		_, _ = w.Write([]byte(`{"gitVersion":"v1.33.0"}`))
	}))
	clientFor(t, srv.URL)

	if err := Probe(context.Background()); err != nil {
		t.Fatalf("an answering API: %v", err)
	}
	status = http.StatusUnauthorized
	if err := Probe(context.Background()); err != nil {
		t.Fatalf("an API that refuses the credentials still answers: %v", err)
	}
	status = http.StatusBadGateway
	if err := Probe(context.Background()); err == nil {
		t.Fatal("a proxy's 502 for a dead API passed for a cluster that answers")
	}
	srv.Close()
	if err := Probe(context.Background()); err == nil {
		t.Fatal("nobody on the port passed for a cluster that answers")
	}
}

func TestClusterStateTurnsAfterProbesInARow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	clientFor(t, srv.URL)

	if got := ClusterState(); got != ClusterOK {
		t.Fatalf("a fresh client reads %q", got)
	}
	gone := errors.New("no answer")
	for i := 1; i < probesToTurn; i++ {
		noteProbe(gone)
		if got := ClusterState(); got != ClusterOK {
			t.Fatalf("turned after %d failed probe(s), one slow answer is not an outage", i)
		}
	}
	noteProbe(gone)
	if got := ClusterState(); got != ClusterUnreachable {
		t.Fatalf("after %d failed probes in a row: %q", probesToTurn, got)
	}
	noteProbe(nil)
	if got := ClusterState(); got != ClusterOK {
		t.Fatalf("one answer brings it back, got %q", got)
	}
	// A failed probe between answers does not add up.
	noteProbe(gone)
	noteProbe(nil)
	noteProbe(gone)
	if got := ClusterState(); got != ClusterOK {
		t.Fatalf("failures that were not in a row turned it: %q", got)
	}
}

func TestCheckClusterTakesItsAnswerAtOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	clientFor(t, srv.URL)

	if err := CheckCluster(context.Background()); err != nil || ClusterState() != ClusterOK {
		t.Fatalf("an answering API: %v, %q", err, ClusterState())
	}
	srv.Close()
	if err := CheckCluster(context.Background()); err == nil || ClusterState() != ClusterUnreachable {
		t.Fatalf("a silent API at start: %v, %q", err, ClusterState())
	}
}

func TestNoClientIsNoKubeconfig(t *testing.T) {
	prev := Clientset
	Clientset = nil
	defer func() { Clientset = prev }()
	if got := ClusterState(); got != ClusterNoKubeconfig {
		t.Fatalf("got %q", got)
	}
}
