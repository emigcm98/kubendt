package helpers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
)

// Someone editing a lab holds a Lease of its namespace too, apart from the
// operation's: it is of a person and lasts as long as their browser keeps it.
const (
	EditLeaseName = "kubendt-internal-edit"
	// EditLeaseSeconds is how long an edit goes on without a word of its
	// browser, which slows the timers of a hidden tab to one a minute.
	EditLeaseSeconds   = int32(180)
	editedByAnnotation = "kubendt/edited-by"
)

// EditLock is the edit of a lab in course. By is empty when nobody signs in.
type EditLock struct {
	By        string
	StartedAt string
	// ID is known to who opened the edit alone, and its requests carry it.
	ID string
}

func editOf(l *coordinationv1.Lease) *EditLock {
	return &EditLock{By: l.Annotations[editedByAnnotation], StartedAt: l.Annotations[lockStartedAnnotation], ID: ptr.Deref(l.Spec.HolderIdentity, "")}
}

// OpenEdit starts an edit of the lab for an account. With another in course it
// comes back as it is, with opened false.
func OpenEdit(namespace, by string) (edit *EditLock, opened bool, err error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, false, err
	}
	lease, taken, err := takeLease(newLease(namespace, EditLeaseName, "edit", hex.EncodeToString(id), EditLeaseSeconds, map[string]string{editedByAnnotation: by}))
	if err != nil {
		return nil, false, err
	}
	return editOf(lease), taken, nil
}

// CurrentEdit is the edit in course of a lab, nil when there is none.
func CurrentEdit(namespace string) (*EditLock, error) {
	lease, err := leases(namespace).Get(context.TODO(), EditLeaseName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read who edits %s: %w", namespace, err)
	}
	if leaseExpired(lease, lockNow().UTC()) {
		return nil, nil
	}
	return editOf(lease), nil
}

// KeepEdit renews an edit, false when it is over: it lapsed, though nobody took
// the lab since, or someone ended it.
func KeepEdit(namespace, id string) (kept bool, err error) {
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		kept = false
		lease, err := leases(namespace).Get(context.TODO(), EditLeaseName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		now := lockNow().UTC()
		if err != nil || editOf(lease).ID != id || leaseExpired(lease, now) {
			return err
		}
		lease.Spec.RenewTime = &metav1.MicroTime{Time: now}
		if _, err := leases(namespace).Update(context.TODO(), lease, metav1.UpdateOptions{}); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		kept = true
		return nil
	})
	return kept, err
}

// EndEdit ends the edit with that id, and no other. It says whether it was
// still in course.
func EndEdit(namespace, id string) (ended bool, err error) {
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		ended = false
		lease, err := leases(namespace).Get(context.TODO(), EditLeaseName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) || (err == nil && editOf(lease).ID != id) {
			return nil
		}
		if err != nil {
			return err
		}
		// The very one that was read: it may have been taken over since.
		opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &lease.UID, ResourceVersion: &lease.ResourceVersion}}
		if err := leases(namespace).Delete(context.TODO(), EditLeaseName, opts); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		ended = !leaseExpired(lease, lockNow().UTC())
		return nil
	})
	return ended, err
}
