package helpers

import (
	"context"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/utils/ptr"
)

// The lock against client-go's fake clientset, with the clock in hand.
func fakeLockStore(t *testing.T) *fake.Clientset {
	t.Helper()
	cs := fake.NewClientset()
	prevLeases, prevNow, prevHolder := leases, lockNow, lockHolder
	leases = func(ns string) coordinationclient.LeaseInterface { return cs.CoordinationV1().Leases(ns) }
	lockHolder = "backend-a"
	t.Cleanup(func() {
		leases, lockNow, lockHolder = prevLeases, prevNow, prevHolder
		stopRenewer("lab", LockLeaseName)
	})
	return cs
}

func TestOperationLockAcquireHoldRelease(t *testing.T) {
	cs := fakeLockStore(t)
	lock, acquired, err := AcquireNamespaceOperationLock("lab", "deploy-network")
	if err != nil || !acquired || lock.OperationType != "deploy-network" || lock.StartedAt == "" {
		t.Fatalf("first acquire: %+v %v %v", lock, acquired, err)
	}
	held, acquired, err := AcquireNamespaceOperationLock("lab", "modify-network")
	if err != nil || acquired || held.OperationType != "deploy-network" {
		t.Fatalf("a held lock must come back with the holder's operation: %+v %v %v", held, acquired, err)
	}
	if got, _ := GetNamespaceOperationLock("lab"); got == nil || got.OperationType != "deploy-network" {
		t.Fatalf("the lock in force should read back, got %+v", got)
	}
	l, _ := cs.CoordinationV1().Leases("lab").Get(context.TODO(), LockLeaseName, metav1.GetOptions{})
	if l.Labels["kubendt/kind"] != "lock" || ptr.Deref(l.Spec.HolderIdentity, "") != "backend-a" {
		t.Errorf("the lease should carry the kind and the holder, got %v %v", l.Labels, l.Spec.HolderIdentity)
	}
	if err := ReleaseNamespaceOperationLock("lab"); err != nil {
		t.Fatal(err)
	}
	if got, _ := GetNamespaceOperationLock("lab"); got != nil {
		t.Fatalf("released, there should be no lock, got %+v", got)
	}
	if _, acquired, err := AcquireNamespaceOperationLock("lab", "clear-topology"); err != nil || !acquired {
		t.Fatalf("after a release the lock is free again: %v %v", acquired, err)
	}
	if err := ReleaseNamespaceOperationLock("other"); err != nil {
		t.Errorf("releasing a lock that is not there is fine, got %v", err)
	}
}

func TestOperationLockExpiresAndIsTakenOver(t *testing.T) {
	cs := fakeLockStore(t)
	old := time.Now().Add(-5 * time.Minute)
	stale := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: LockLeaseName, Namespace: "lab", Annotations: map[string]string{lockOperationAnnotation: "deploy-network", lockStartedAnnotation: old.Format(time.RFC3339)}},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       ptr.To("backend-b"),
			LeaseDurationSeconds: ptr.To(lockLeaseSeconds),
			AcquireTime:          &metav1.MicroTime{Time: old},
			RenewTime:            &metav1.MicroTime{Time: old},
		},
	}
	if _, err := cs.CoordinationV1().Leases("lab").Create(context.TODO(), stale, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := GetNamespaceOperationLock("lab"); got != nil {
		t.Fatalf("an expired lease is no lock, got %+v", got)
	}
	lock, acquired, err := AcquireNamespaceOperationLock("lab", "modify-network")
	if err != nil || !acquired || lock.OperationType != "modify-network" {
		t.Fatalf("the expired lease should be taken over: %+v %v %v", lock, acquired, err)
	}
	l, _ := cs.CoordinationV1().Leases("lab").Get(context.TODO(), LockLeaseName, metav1.GetOptions{})
	if ptr.Deref(l.Spec.HolderIdentity, "") != "backend-a" {
		t.Errorf("the taker should hold it now, got %v", l.Spec.HolderIdentity)
	}
}

func TestOperationLockLeavesAnotherHolderAlone(t *testing.T) {
	cs := fakeLockStore(t)
	now := time.Now()
	theirs := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: LockLeaseName, Namespace: "lab", Annotations: map[string]string{lockOperationAnnotation: "deploy-network"}},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       ptr.To("backend-b"),
			LeaseDurationSeconds: ptr.To(lockLeaseSeconds),
			RenewTime:            &metav1.MicroTime{Time: now},
		},
	}
	if _, err := cs.CoordinationV1().Leases("lab").Create(context.TODO(), theirs, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseNamespaceOperationLock("lab"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoordinationV1().Leases("lab").Get(context.TODO(), LockLeaseName, metav1.GetOptions{}); err != nil {
		t.Fatalf("another backend's lease must survive our release: %v", err)
	}
	if !renewLease("lab", LockLeaseName) {
		t.Log("a renewal finding another holder stops, as it should")
	} else {
		t.Error("renewing a lease another backend holds should stop the renewer")
	}
}

// A pod's claim is a Lease of its own: it does not get in the way of the
// namespace's lock nor of another pod's claim, and it is refused while held.
func TestPodClaim(t *testing.T) {
	fakeLockStore(t)
	if _, ok, err := AcquirePodClaim("lab", "r-0", "restart"); err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	held, ok, err := AcquirePodClaim("lab", "r-0", "recovery")
	if err != nil || ok || held.OperationType != "restart" {
		t.Fatalf("second claim on the same pod: %v %v %+v", ok, err, held)
	}
	if _, ok, err := AcquirePodClaim("lab", "r-1", "restart"); err != nil || !ok {
		t.Errorf("claim on another pod: %v %v", ok, err)
	}
	if _, ok, err := AcquireNamespaceOperationLock("lab", "modify-network"); err != nil || !ok {
		t.Errorf("the namespace lock next to claims: %v %v", ok, err)
	}
	if c, err := PodClaim("lab", "r-0"); err != nil || c == nil || c.OperationType != "restart" {
		t.Errorf("claim in force: %+v %v", c, err)
	}
	if err := ReleasePodClaim("lab", "r-0"); err != nil {
		t.Fatal(err)
	}
	if c, err := PodClaim("lab", "r-0"); err != nil || c != nil {
		t.Errorf("claim after its release: %+v %v", c, err)
	}
	if _, ok, err := AcquirePodClaim("lab", "r-0", "recovery"); err != nil || !ok {
		t.Errorf("claim after the release: %v %v", ok, err)
	}
	// Clearing the topology takes the claims with it and leaves the lock.
	DropPodClaims("lab")
	if c, err := PodClaim("lab", "r-1"); err != nil || c != nil {
		t.Errorf("claim after the clear: %+v %v", c, err)
	}
	if l, err := GetNamespaceOperationLock("lab"); err != nil || l == nil {
		t.Errorf("the lock after the clear: %+v %v", l, err)
	}
	_ = ReleaseNamespaceOperationLock("lab")
}

// An operation that never ends would renew its lock for ever and hold the
// namespace until the backend restarts. Past the ceiling the lease is left
// to expire, and whoever comes next takes it.
func TestALockHeldTooLongStopsBeingRenewed(t *testing.T) {
	cs := fakeLockStore(t)
	now := time.Now()
	lockNow = func() time.Time { return now }
	if _, acquired, err := AcquireNamespaceOperationLock("lab", "deploy-network"); err != nil || !acquired {
		t.Fatalf("acquire: %v %v", acquired, err)
	}
	now = now.Add(10 * time.Minute)
	if !renewLease("lab", LockLeaseName) {
		t.Fatal("a lock ten minutes old is still renewed")
	}
	renewedAt := now
	now = now.Add(lockMaxAge)
	if renewLease("lab", LockLeaseName) {
		t.Fatal("past the ceiling the lock should not be renewed")
	}
	l, _ := cs.CoordinationV1().Leases("lab").Get(context.TODO(), LockLeaseName, metav1.GetOptions{})
	if !l.Spec.RenewTime.Time.Equal(renewedAt.UTC()) {
		t.Errorf("the lease should keep its last renewal, got %s", l.Spec.RenewTime)
	}
	if got, _ := GetNamespaceOperationLock("lab"); got != nil {
		t.Errorf("left alone, the lease is no lock a minute later, got %+v", got)
	}
	lock, acquired, err := AcquireNamespaceOperationLock("lab", "modify-network")
	if err != nil || !acquired || lock.OperationType != "modify-network" {
		t.Fatalf("the next operation should take it: %+v %v %v", lock, acquired, err)
	}
}
