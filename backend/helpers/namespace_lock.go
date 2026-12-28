package helpers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/utils/ptr"
)

// The operation lock of a namespace is a Lease in it: created to acquire,
// renewed while the operation runs, deleted to release, and taken over by
// whoever comes once it expires, so a backend that died mid-operation never
// leaves a namespace wedged and two backends can share a cluster.
const (
	LockLeaseName    = "kubendt-internal-lock"
	lockLeaseSeconds = int32(60)
	lockRenewEvery   = 20 * time.Second
	// lockMaxAge is how long a lease is renewed for. Nothing takes this
	// long: past it the operation is stuck, and its lease is left to expire
	// so the namespace is not held until the backend restarts.
	lockMaxAge              = 30 * time.Minute
	lockOperationAnnotation = "kubendt/operation"
	lockStartedAnnotation   = "kubendt/started-at"
)

type NamespaceOperationLock struct {
	Namespace     string `json:"namespace"`
	OperationType string `json:"operationType"`
	StartedAt     string `json:"startedAt"`
}

// leases is the client the lock goes through, a variable so the tests can
// hand it a fake clientset.
var leases = func(namespace string) coordinationclient.LeaseInterface {
	return kubeclient.Clientset.CoordinationV1().Leases(namespace)
}

// lockNow is the clock, a variable so the tests can age a lease.
var lockNow = time.Now

// lockHolder names this backend process on every Lease it holds.
var lockHolder = func() string {
	host, _ := os.Hostname()
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("kubendt-backend-%s-%s", host, hex.EncodeToString(b))
}()

var (
	renewMu  sync.Mutex
	renewers = map[string]chan struct{}{}
)

func leaseExpired(l *coordinationv1.Lease, now time.Time) bool {
	if l.Spec.RenewTime == nil || l.Spec.LeaseDurationSeconds == nil {
		return true
	}
	return l.Spec.RenewTime.Add(time.Duration(*l.Spec.LeaseDurationSeconds) * time.Second).Before(now)
}

func lockOf(l *coordinationv1.Lease) *NamespaceOperationLock {
	return &NamespaceOperationLock{
		Namespace:     l.Namespace,
		OperationType: l.Annotations[lockOperationAnnotation],
		StartedAt:     l.Annotations[lockStartedAnnotation],
	}
}

// AcquireNamespaceOperationLock takes the namespace's lock for an operation.
// When another operation holds it, the lock comes back with acquired false
// and the holder's operation and start time for the 409.
func AcquireNamespaceOperationLock(namespace, operationType string) (*NamespaceOperationLock, bool, error) {
	return acquireLease(namespace, LockLeaseName, "lock", operationType)
}

// acquireLease is the lock's mechanism for any Lease of the namespace: the
// operation lock, or the claim on one pod.
func acquireLease(namespace, name, kind, operationType string) (*NamespaceOperationLock, bool, error) {
	if operationType == "" {
		operationType = "unknown"
	}
	lease, taken, err := takeLease(newLease(namespace, name, kind, lockHolder, lockLeaseSeconds, map[string]string{lockOperationAnnotation: operationType}))
	if err != nil {
		return nil, false, err
	}
	if taken {
		startRenewer(namespace, name)
	}
	return lockOf(lease), taken, nil
}

// newLease is a Lease held from now on, for the seconds its holder may go
// without renewing it.
func newLease(namespace, name, kind, holder string, seconds int32, annotations map[string]string) *coordinationv1.Lease {
	now := lockNow().UTC()
	annotations[lockStartedAnnotation] = now.Format(time.RFC3339)
	return &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: internalLabels(kind), Annotations: annotations},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       ptr.To(holder),
			LeaseDurationSeconds: ptr.To(seconds),
			AcquireTime:          &metav1.MicroTime{Time: now},
			RenewTime:            &metav1.MicroTime{Time: now},
		},
	}
}

// takeLease creates a Lease, or takes over the one there when its holder let it
// expire. One in force comes back as it is, with taken false.
func takeLease(lease *coordinationv1.Lease) (held *coordinationv1.Lease, taken bool, err error) {
	ctx, namespace, name := context.TODO(), lease.Namespace, lease.Name
	created, err := leases(namespace).Create(ctx, lease, metav1.CreateOptions{})
	if err == nil {
		return created, true, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return nil, false, fmt.Errorf("could not acquire %s of %s: %w", name, namespace, err)
	}
	current, err := leases(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, false, fmt.Errorf("%s of %s is taken and could not be read: %w", name, namespace, err)
	}
	if !leaseExpired(current, lockNow().UTC()) {
		return current, false, nil
	}
	// Whoever held it is gone: the lease is ours to take, unless someone else
	// takes it in the same instant, which the resourceVersion tells.
	previous := ptr.Deref(current.Spec.HolderIdentity, "")
	current.Spec = lease.Spec
	current.Labels = lease.Labels
	current.Annotations = lease.Annotations
	ours, err := leases(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		if apierrors.IsConflict(err) {
			if again, getErr := leases(namespace).Get(ctx, name, metav1.GetOptions{}); getErr == nil {
				return again, false, nil
			}
		}
		return nil, false, fmt.Errorf("could not take over the expired %s of %s: %w", name, namespace, err)
	}
	applog.Infof("Took over the expired %s of '%s' (%s held it)", name, namespace, previous)
	return ours, true, nil
}

// ReleaseNamespaceOperationLock drops the lock when this backend holds it. A
// lease another backend took over after ours expired is theirs and stays.
func ReleaseNamespaceOperationLock(namespace string) error {
	return releaseLease(namespace, LockLeaseName)
}

func releaseLease(namespace, name string) error {
	stopRenewer(namespace, name)
	ctx := context.TODO()
	current, err := leases(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not read %s of %s: %w", name, namespace, err)
	}
	if ptr.Deref(current.Spec.HolderIdentity, "") != lockHolder {
		applog.Infof("%s of '%s' is held by %s now, left alone", name, namespace, ptr.Deref(current.Spec.HolderIdentity, ""))
		return nil
	}
	opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &current.UID}}
	if err := leases(namespace).Delete(ctx, name, opts); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("could not release %s of %s: %w", name, namespace, err)
	}
	return nil
}

// HeldOperationLock is a lock in force in any namespace of the cluster, nil
// when none is, so a switch to another cluster waits for every operation.
func HeldOperationLock() (*NamespaceOperationLock, error) {
	list, err := leases(metav1.NamespaceAll).List(context.TODO(), metav1.ListOptions{FieldSelector: "metadata.name=" + LockLeaseName})
	if err != nil {
		return nil, fmt.Errorf("could not read the operation locks: %w", err)
	}
	now := lockNow().UTC()
	for i := range list.Items {
		l := &list.Items[i]
		if l.Name == LockLeaseName && !leaseExpired(l, now) {
			return lockOf(l), nil
		}
	}
	return nil, nil
}

// GetNamespaceOperationLock is the lock in force, nil when there is none or
// the one there expired.
func GetNamespaceOperationLock(namespace string) (*NamespaceOperationLock, error) {
	return leaseInForce(namespace, LockLeaseName)
}

func leaseInForce(namespace, name string) (*NamespaceOperationLock, error) {
	current, err := leases(namespace).Get(context.TODO(), name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read %s of %s: %w", name, namespace, err)
	}
	if leaseExpired(current, lockNow().UTC()) {
		return nil, nil
	}
	return lockOf(current), nil
}

// startRenewer keeps the lease fresh while the operation runs; a renewal
// that finds another holder stops, the lease is not ours any more.
func startRenewer(namespace, name string) {
	stop := make(chan struct{})
	key := namespace + "/" + name
	renewMu.Lock()
	if prev, ok := renewers[key]; ok {
		close(prev)
	}
	renewers[key] = stop
	renewMu.Unlock()
	go func() {
		t := time.NewTicker(lockRenewEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if !renewLease(namespace, name) {
					return
				}
			}
		}
	}()
}

func renewLease(namespace, name string) bool {
	ctx := context.TODO()
	current, err := leases(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		applog.Warnf("Could not renew %s of '%s': %v", name, namespace, err)
		return !apierrors.IsNotFound(err)
	}
	if ptr.Deref(current.Spec.HolderIdentity, "") != lockHolder {
		return false
	}
	if since := current.Spec.AcquireTime; since != nil && lockNow().Sub(since.Time) > lockMaxAge {
		applog.Errorf("%s of '%s' has been held for over %s by '%s', which looks stuck: it is no longer renewed and expires in a minute", name, namespace, lockMaxAge, current.Annotations[lockOperationAnnotation])
		return false
	}
	current.Spec.RenewTime = &metav1.MicroTime{Time: lockNow().UTC()}
	if _, err := leases(namespace).Update(ctx, current, metav1.UpdateOptions{}); err != nil {
		applog.Warnf("Could not renew %s of '%s': %v", name, namespace, err)
	}
	return true
}

func stopRenewer(namespace, name string) {
	key := namespace + "/" + name
	renewMu.Lock()
	defer renewMu.Unlock()
	if stop, ok := renewers[key]; ok {
		close(stop)
		delete(renewers, key)
	}
}

// A pod's claim is the same kind of Lease, one per pod: whoever is putting
// the pod's configuration back holds it, a Restart or the recovery of a pod
// Kubernetes recreated, so the two never work on one pod and neither do two
// backends. It expires like the lock when its holder dies.
const podClaimPrefix = "kubendt-internal-recovery-"

// AcquirePodClaim claims a pod for an operation. With the claim taken it
// comes back with acquired false and the holder's operation.
func AcquirePodClaim(namespace, pod, operationType string) (*NamespaceOperationLock, bool, error) {
	return acquireLease(namespace, podClaimPrefix+pod, "claim", operationType)
}

// ReleasePodClaim drops the claim when this backend holds it.
func ReleasePodClaim(namespace, pod string) error {
	return releaseLease(namespace, podClaimPrefix+pod)
}

// PodClaim is the claim in force on a pod, nil when there is none.
func PodClaim(namespace, pod string) (*NamespaceOperationLock, error) {
	return leaseInForce(namespace, podClaimPrefix+pod)
}

// DropPodClaims removes the claims of a namespace whose topology is cleared:
// the pods are gone, and one a dead backend left would only sit there expired.
func DropPodClaims(namespace string) {
	list, err := leases(namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/kind=claim"})
	if err != nil {
		applog.Warnf("Could not list the pod claims of '%s': %v", namespace, err)
		return
	}
	for i := range list.Items {
		name := list.Items[i].Name
		stopRenewer(namespace, name)
		if err := leases(namespace).Delete(context.TODO(), name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			applog.Warnf("Could not delete the pod claim %s/%s: %v", namespace, name, err)
		}
	}
}
