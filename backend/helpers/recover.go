package helpers

import (
	"time"

	"kubendt/applog"
	"kubendt/types"
)

// PodRecovery is what putting a recreated pod's configuration back did.
type PodRecovery struct {
	Timelines     map[string]*types.PodTimeline
	MTUPass       MTUPass
	Replay        DriverReplayStats
	Peers         PeerReplayStats
	WaitDur       time.Duration
	MTUDur        time.Duration
	ReplayDur     time.Duration
	PeerReplayDur time.Duration
}

// The stage a recovery stopped at.
const (
	RecoverStageWait   = "wait"
	RecoverStageMTU    = "mtu"
	RecoverStageReplay = "replay"
)

// RecoverError says where a recovery stopped and why.
type RecoverError struct {
	Stage string
	Err   error
}

func (e *RecoverError) Error() string { return e.Err.Error() }
func (e *RecoverError) Unwrap() error { return e.Err }

// RecoverPod puts back on a recreated pod what KubeNDT had applied to it, and
// on the stock Meshnet what its neighbours carried on the ends they share:
// it waits for the pod to be Ready, runs the link pass, replays the pod's
// history, which stamps the pod, and the neighbours' operations. It is what a
// Restart does once the old pod is gone, whoever made it go. since is when
// the caller's operation began, for the timeline.
func RecoverPod(namespace, podName string, forkPath bool, since time.Time) (PodRecovery, *RecoverError) {
	return recoverPod(namespace, podName, forkPath, since, false)
}

// RecoverPodKeepingHistory is RecoverPod for a recovery nobody asked for: a
// replay that fails leaves the history whole.
func RecoverPodKeepingHistory(namespace, podName string, forkPath bool, since time.Time) (PodRecovery, *RecoverError) {
	return recoverPod(namespace, podName, forkPath, since, true)
}

func recoverPod(namespace, podName string, forkPath bool, since time.Time, keep bool) (PodRecovery, *RecoverError) {
	var rec PodRecovery
	waitAt := time.Now()
	timelines, waitErr := WaitForPodsReadyTimeline(namespace, []string{podName}, since)
	rec.Timelines = timelines
	if waitErr != nil {
		// A replay against a node still coming up fails and prunes the very
		// history it should restore, so it waits for the next recovery. The
		// neighbours' ends were recreated with the pod whatever its state, so
		// they get their wiring back now, or a QEMU peer's links stay dead.
		applog.Warnf("Pod '%s' was not Ready in time, its configuration was not replayed: %v", podName, waitErr)
		if !forkPath {
			ReapplyPeerInterfaceState(namespace, []string{podName}, nil)
		}
		return rec, &RecoverError{Stage: RecoverStageWait, Err: waitErr}
	}
	rec.WaitDur = time.Since(waitAt)
	// From here the pod is being worked on, this pod and no other of its name.
	pod := IdentifyPod(namespace, podName)
	pod.Stamp(PodStampApplying)

	// The pod and the ends its neighbours face came back at the kernel's
	// defaults and with one address per end: the pass writes the platform
	// MTU and the declared extra addresses before the replay, so a replayed
	// route or address action finds them in place. With KubeNDT Meshnet the
	// daemon gave them from the declarations, and the pass does the guests.
	mtuAt := time.Now()
	mtuPass, mtuErr := LinkPass(namespace, nil, nil, forkPath)
	if mtuErr != nil {
		pod.Stamp(PodStampFailed)
		return rec, &RecoverError{Stage: RecoverStageMTU, Err: mtuErr}
	}
	rec.MTUPass, rec.MTUDur = mtuPass, time.Since(mtuAt)

	replayAt := time.Now()
	stats, replayErr := stampedReplay(namespace, podName, DeclaredEndsOnPath(namespace, forkPath)[podName], keep)
	rec.Replay = stats
	if replayErr != nil {
		return rec, &RecoverError{Stage: RecoverStageReplay, Err: replayErr}
	}
	rec.ReplayDur = time.Since(replayAt)

	// On the stock Meshnet the neighbours' interfaces facing this pod were
	// recreated too. Timed apart from the pod's own replay: it is the
	// neighbours' recovery cost.
	peerAt := time.Now()
	if !forkPath {
		rec.Peers = ReapplyPeerInterfaceState(namespace, []string{podName}, nil)
	}
	rec.PeerReplayDur = time.Since(peerAt)
	return rec, nil
}
