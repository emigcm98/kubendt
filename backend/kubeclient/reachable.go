package kubeclient

import (
	"context"
	"errors"
	"kubendt/applog"
	"net/http"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// What the health endpoint and the UI are told about the cluster.
const (
	ClusterOK           = "ok"
	ClusterNoKubeconfig = "no_kubeconfig"
	ClusterUnreachable  = "unreachable"
)

var (
	probeEvery   = 10 * time.Second
	probeTimeout = 5 * time.Second
	// One slow answer is not an outage: the state only turns after this many
	// probes in a row went unanswered.
	probesToTurn = 2

	reach struct {
		sync.RWMutex
		down    bool
		fails   int
		waiting bool
	}
)

// Probe asks the API server for its version, the cheapest call that proves
// it answers. A refusal of the credentials counts as an answer: what is told
// apart here is a cluster that is there from one that is not, and a 5xx is
// what a proxy or a load balancer in front says for an API that is down.
func Probe(ctx context.Context) error {
	cs := Clientset
	if cs == nil {
		return errors.New("no kubeconfig is loaded")
	}
	_, err := cs.Discovery().RESTClient().Get().AbsPath("/version").DoRaw(ctx)
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Code < http.StatusInternalServerError {
		return nil
	}
	return err
}

// CheckCluster probes once and takes the answer as the state at once, for
// the start and for whoever needs to know now.
func CheckCluster(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	err := Probe(ctx)
	reach.Lock()
	defer reach.Unlock()
	reach.down = err != nil
	reach.fails = 0
	if err != nil {
		reach.fails = probesToTurn
	}
	return err
}

func noteProbe(err error) {
	reach.Lock()
	defer reach.Unlock()
	if err == nil {
		if reach.down {
			applog.Infof("The cluster's API answers again")
		}
		reach.down, reach.fails = false, 0
		return
	}
	reach.fails++
	if !reach.down && reach.fails >= probesToTurn {
		reach.down = true
		applog.Warnf("The cluster's API does not answer: %v", err)
	}
}

// WatchCluster keeps the state current until the context ends.
func WatchCluster(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(probeEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !IsConfigured() {
				continue
			}
			probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
			err := Probe(probeCtx)
			cancel()
			if ctx.Err() == nil {
				noteProbe(err)
			}
		}
	}()
}

// ClusterState says whether there is a cluster and whether it answers.
func ClusterState() string {
	if !IsConfigured() {
		return ClusterNoKubeconfig
	}
	reach.RLock()
	defer reach.RUnlock()
	if reach.down {
		return ClusterUnreachable
	}
	return ClusterOK
}

// Waiting reports whether the backend started on a cluster whose API did not
// answer and has not yet done there what it needs before serving it (the
// system namespace, the accounts). It ends the first time the API answers.
func Waiting() bool {
	reach.RLock()
	defer reach.RUnlock()
	return reach.waiting
}

// SetWaiting marks the start's work on the cluster as pending or done.
func SetWaiting(waiting bool) {
	reach.Lock()
	reach.waiting = waiting
	reach.Unlock()
}

// A client pointed at another cluster starts from a clean reading.
func resetReach() {
	reach.Lock()
	reach.down, reach.fails = false, 0
	reach.Unlock()
}
