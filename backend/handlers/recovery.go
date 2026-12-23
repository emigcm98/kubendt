package handlers

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/helpers"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8stypes "k8s.io/apimachinery/pkg/types"
)

// The recovery of pods Kubernetes recreates behind KubeNDT's back: a deleted
// pod, an eviction, a worker that went down. Such a pod comes back with its
// links and none of what the drivers applied. A pod KubeNDT leaves configured
// carries a stamp and a new pod has none, so every few seconds the lab pods
// of the cluster are read and a Ready one without a stamp gets what a Restart
// does once the old pod is gone. It is a sweep, not a watch: it follows a
// switch to another cluster by itself and misses nothing while it was away.

// RecoveryEnv turns the recovery off with off, false or 0.
const RecoveryEnv = "KUBENDT_RECOVERY"

// Variables so a test can shorten them.
var (
	recoverySweepEvery = 5 * time.Second
	// How long a pod has to have been seen Ready before it is recovered.
	recoverySettle = 3 * time.Second
	// A recovery that fails is tried again on a clean pod this many times.
	recoveryTries = 3
	// Namespaces recovered at a time, for a worker that takes many pods down.
	recoveryParallel = 3
	// Pods given the record of their interfaces in one sweep, each an exec.
	recoveryRecordsPerSweep = 10
	// How long a pod is left after a hint of a remade interface that the pod
	// itself did not bear out, and after one that was only reported.
	recoveryHintRest   = time.Minute
	recoveryReportRest = 10 * time.Minute
)

// RecoveryEnabled says whether this backend recovers pods on its own.
func RecoveryEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(RecoveryEnv))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

// What a sweep finds to do on a pod.
const (
	recoveryRecover   = "recover"   // Ready and without a stamp: recreated behind KubeNDT's back
	recoveryRecreate  = "recreate"  // left half way by whoever was on it
	recoveryRestarted = "restarted" // its container restarted in place since it was stamped
	recoveryRewired   = "rewired"   // one of its interfaces was made anew since it was stamped
)

// RecoveryInterfacesEnv says what is done about an interface made anew in a
// running pod, see helpers.RecoveryInterfacesMode.
const RecoveryInterfacesEnv = helpers.RecoveryInterfacesEnv

func recoveryInterfaces() string { return helpers.RecoveryInterfacesMode() }

type recoveryTask struct {
	Pod  string
	UID  k8stypes.UID
	Kind string
}

type recoveryWatcher struct {
	mu        sync.Mutex
	readySeen map[k8stypes.UID]time.Time // when a pod without a stamp was first seen Ready
	tries     map[string]int             // namespace/pod, recoveries that failed in a row
	notBefore map[string]time.Time       // namespace/pod, the wait before another try
	busy      map[string]bool            // namespaces with a recovery running
	recreated map[string][]time.Time     // namespace/pod, when it was recreated for a restarted container
	settled   map[k8stypes.UID]time.Time // until when a pod's interfaces are not looked at again
	recording bool                       // a round of interface records is being taken
	slots     chan struct{}
}

func newRecoveryWatcher() *recoveryWatcher {
	return &recoveryWatcher{
		readySeen: map[k8stypes.UID]time.Time{},
		tries:     map[string]int{},
		notBefore: map[string]time.Time{},
		busy:      map[string]bool{},
		recreated: map[string][]time.Time{},
		settled:   map[k8stypes.UID]time.Time{},
		slots:     make(chan struct{}, recoveryParallel),
	}
}

// StartRecoveryWatcher runs the sweep until ctx ends. It never blocks the
// start: with no cluster to read, a sweep is nothing.
func StartRecoveryWatcher(ctx context.Context) {
	if !RecoveryEnabled() {
		applog.Infof("Recovery of recreated pods is off (%s)", RecoveryEnv)
		return
	}
	w := newRecoveryWatcher()
	applog.Infof("Recovery of recreated pods is on, the lab pods are read every %s", recoverySweepEvery)
	go func() {
		t := time.NewTicker(recoverySweepEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				w.sweep(ctx)
			}
		}
	}()
}

func podIsReady(pod *v1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == v1.PodReady {
			return c.Status == v1.ConditionTrue
		}
	}
	return false
}

// recoveryTasks reads the pods of one namespace against their stamps. A pod
// without one is recovered once it has been Ready for a moment and its wait
// after a failed try is over. One left "applying" is for whoever holds its
// claim, and for a recreation when nobody does, which the worker checks.
// readySeen is kept up to date as it goes.
func recoveryTasks(namespace string, pods []*v1.Pod, now time.Time, readySeen map[k8stypes.UID]time.Time, notBefore map[string]time.Time, keeper func(*v1.Pod) bool, rewired func(*v1.Pod) bool) []recoveryTask {
	var tasks []recoveryTask
	for _, pod := range pods {
		if pod.DeletionTimestamp != nil || len(pod.Spec.Containers) == 0 {
			delete(readySeen, pod.UID)
			continue
		}
		state, restarts := helpers.StampOf(pod)
		kind := ""
		switch {
		case state == "":
			kind = recoveryRecover
		case state == helpers.PodStampApplied && restarts != helpers.MainRestarts(pod):
			kind = recoveryRestarted
		case state == helpers.PodStampApplied && rewired != nil && rewired(pod):
			kind = recoveryRewired
		case state == helpers.PodStampApplying:
			tasks = append(tasks, recoveryTask{Pod: pod.Name, UID: pod.UID, Kind: recoveryRecreate})
			continue
		}
		// A pod without a stamp has to have been Ready for a moment. One whose
		// container restarted is acted on as it is when its driver loses its
		// state, since it is recreated and there is no point in letting a VM
		// boot first; one that keeps it waits to be Ready, with nothing to do
		// meanwhile. All past the wait after a failed try.
		if kind == "" || (!podIsReady(pod) && (kind == recoveryRecover || kind == recoveryRewired || keeper(pod))) {
			delete(readySeen, pod.UID)
			continue
		}
		since, seen := readySeen[pod.UID]
		if !seen {
			readySeen[pod.UID] = now
			continue
		}
		if now.Sub(since) < recoverySettle || now.Before(notBefore[namespace+"/"+pod.Name]) {
			continue
		}
		tasks = append(tasks, recoveryTask{Pod: pod.Name, UID: pod.UID, Kind: kind})
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Pod < tasks[j].Pod })
	return tasks
}

// driverKeepsState says, from the pod's own labels, whether its driver keeps
// everything it is told in the pod's kernel.
func driverKeepsState(pod *v1.Pod) bool {
	driver, err := helpers.GetDriverForListedPod(pod)
	return err == nil && drivers_meta.KeepsStateOnRestart(driver)
}

// recoveryMeshnet is the Meshnet a recovery works with, and whether it can
// work now. An operation takes KubeNDT Meshnet's path only with every daemon
// ready, and a recovery mostly runs when one is not: a worker is down and its
// pods came back elsewhere. Falling to the stock passes then would undo what
// the daemon keeps, so on a cluster that runs KubeNDT Meshnet the daemon of
// the pod's own worker is what counts, and without it the recovery waits. On
// the stock Meshnet, whose passes read every pod, it waits for all of them.
func recoveryMeshnet(m MeshnetStatus, daemons map[string]string, node string, forcedStock bool) (MeshnetStatus, bool) {
	supported := m.Support == helpers.MeshnetSupported || m.Support == helpers.MeshnetDevelopment
	if forcedStock || m.Flavour != helpers.MeshnetFork || m.CRD != helpers.MeshnetCRDFork || !supported || len(m.Images) != 1 {
		m.Path = helpers.MeshnetPathStock
		return m, m.State == "ok"
	}
	m.Path = helpers.MeshnetPathFork
	return m, daemons[node] == "running"
}

func (w *recoveryWatcher) sweep(ctx context.Context) {
	if kubeclient.Clientset == nil || kubeclient.ClusterState() != kubeclient.ClusterOK {
		return
	}
	// Both lists come from the API server's cache: cheap, and what is acted
	// on is read again first.
	cached := metav1.ListOptions{ResourceVersion: "0"}
	nsOpts, podOpts := cached, cached
	nsOpts.LabelSelector, podOpts.LabelSelector = "kubendt/enabled=true", "kubendt/driver"
	namespaces, err := kubeclient.Clientset.CoreV1().Namespaces().List(ctx, nsOpts)
	if err != nil {
		return
	}
	pods, err := kubeclient.Clientset.CoreV1().Pods(metav1.NamespaceAll).List(ctx, podOpts)
	if err != nil {
		return
	}
	byNamespace := map[string][]*v1.Pod{}
	live := map[k8stypes.UID]bool{}
	for i := range pods.Items {
		pod := &pods.Items[i]
		byNamespace[pod.Namespace] = append(byNamespace[pod.Namespace], pod)
		live[pod.UID] = true
	}

	now := time.Now()
	var unmarked, unrecorded []*v1.Pod
	defer func() {
		for _, pod := range unmarked {
			helpers.IdentifyPod(pod.Namespace, pod.Name).MarkSandbox(pod.UID)
		}
		w.record(unrecorded)
	}()
	// What the daemon says of each pod's interfaces, where it says anything:
	// the hint that one was made anew. Without it nothing is looked at.
	topologies := map[string]*unstructured.Unstructured{}
	if recoveryInterfaces() != "off" && kubeclient.DynamicClient != nil {
		if list, err := kubeclient.DynamicClient.Resource(helpers.TopologyGVR).Namespace(metav1.NamespaceAll).List(ctx, cached); err == nil {
			for i := range list.Items {
				topologies[list.Items[i].GetNamespace()+"/"+list.Items[i].GetName()] = &list.Items[i]
			}
		}
	}
	// Called with the watcher's lock held. A pod whose hint was looked into
	// is left for a while: asking the pod takes the namespace's lock, which
	// is not to be taken every sweep for a hint that stays.
	rewired := func(pod *v1.Pod) bool {
		record := pod.Annotations[helpers.PodLinksAnnotation]
		if record == "" || now.Before(w.settled[pod.UID]) {
			return false
		}
		return len(helpers.RemadeByStatus(record, topologies[pod.Namespace+"/"+pod.Name])) > 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for uid := range w.readySeen {
		if !live[uid] {
			delete(w.readySeen, uid)
		}
	}
	for uid := range w.settled {
		if !live[uid] {
			delete(w.settled, uid)
		}
	}
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		if ns.DeletionTimestamp != nil || w.busy[ns.Name] {
			continue
		}
		nsPods := byNamespace[ns.Name]
		if !helpers.RecoveryAdopted(ns) {
			w.busy[ns.Name] = true
			go w.adopt(ns.Name, nsPods)
			continue
		}
		// A pod that carries its configuration again starts from no failed tries.
		for _, pod := range nsPods {
			if state, restarts := helpers.StampOf(pod); state == helpers.PodStampApplied && restarts == helpers.MainRestarts(pod) {
				delete(w.tries, ns.Name+"/"+pod.Name)
				delete(w.notBefore, ns.Name+"/"+pod.Name)
				// One stamped before the stamp said which sandbox it was
				// written in gets that now, while the two still agree.
				if pod.Annotations[helpers.PodSandboxAnnotation] == "" && helpers.SandboxMarker(pod) != "" && pod.DeletionTimestamp == nil {
					unmarked = append(unmarked, pod)
				}
				// One stamped before the record of its interfaces existed, or
				// with an end the daemon had not made yet, gets what is missing
				// now, a few pods a sweep.
				if !w.recording && now.After(w.settled[pod.UID]) && helpers.RecordIncomplete(pod.Annotations[helpers.PodLinksAnnotation], pod.Annotations[helpers.PodRemakesAnnotation], topologies[pod.Namespace+"/"+pod.Name]) && podIsReady(pod) && pod.DeletionTimestamp == nil && len(unrecorded) < recoveryRecordsPerSweep {
					unrecorded = append(unrecorded, pod)
				}
			}
		}
		tasks := recoveryTasks(ns.Name, nsPods, now, w.readySeen, w.notBefore, driverKeepsState, rewired)
		if len(tasks) == 0 {
			continue
		}
		w.busy[ns.Name] = true
		go w.work(ctx, ns.Name, tasks)
	}
}

func (w *recoveryWatcher) done(namespace string) {
	w.mu.Lock()
	delete(w.busy, namespace)
	w.mu.Unlock()
}

// adopt takes the pods of a namespace seen for the first time as configured:
// a lab from before the stamp, whose pods cannot be told from recreated ones.
// Never during an operation, whose pods are stamped by it.
func (w *recoveryWatcher) adopt(namespace string, pods []*v1.Pod) {
	defer w.done(namespace)
	if lock, err := helpers.GetNamespaceOperationLock(namespace); err != nil || lock != nil {
		return
	}
	names := make([]string, 0, len(pods))
	for _, pod := range pods {
		names = append(names, pod.Name)
	}
	helpers.StampApplied(namespace, names)
	if err := helpers.MarkRecoveryAdopted(namespace); err != nil {
		applog.Warnf("Recovery: could not mark %s as adopted: %v", namespace, err)
		return
	}
	applog.Infof("Recovery: took the %d pod(s) of %s as they are, from now on a pod recreated there is recovered", len(names), namespace)
}

// work does the tasks of one namespace, one at a time, under the namespace's
// lock so it never runs inside a deploy, a modify or a clear, and each under
// its pod's claim so it never meets a Restart nor another backend.
func (w *recoveryWatcher) work(ctx context.Context, namespace string, tasks []recoveryTask) {
	defer w.done(namespace)
	w.slots <- struct{}{}
	defer func() { <-w.slots }()

	// The sweep read a cache, and an operation stamps its pods before it lets
	// go of the lock. So the lock is seen free first and the pods read after:
	// one stamped by then takes no lock or claim of ours, which would refuse
	// whatever comes right after that operation.
	if lock, err := helpers.GetNamespaceOperationLock(namespace); err != nil || lock != nil {
		return
	}
	claims, err := helpers.PodClaims(namespace)
	if err != nil {
		return
	}
	var free []recoveryTask
	for _, t := range tasks {
		if claims[t.Pod] == nil && t.stands(livePod(namespace, t.Pod)) {
			free = append(free, t)
		}
	}
	if len(free) == 0 {
		return
	}
	if _, acquired, err := helpers.AcquireNamespaceOperationLock(namespace, "recovery"); err != nil || !acquired {
		return
	}
	defer func() {
		if err := helpers.ReleaseNamespaceOperationLock(namespace); err != nil {
			applog.Warnf("Recovery: could not release the lock of %s: %v", namespace, err)
		}
	}()
	meshnet, daemons := fullMeshnetStatus(ctx)
	for _, t := range free {
		if ctx.Err() != nil {
			return
		}
		w.workOne(namespace, t, meshnet, daemons)
	}
}

// stands says whether a task still holds for the pod as it is now.
func (t recoveryTask) stands(pod *v1.Pod) bool {
	if pod == nil || pod.UID != t.UID || pod.DeletionTimestamp != nil {
		return false
	}
	switch state, restarts := helpers.StampOf(pod); state {
	case "":
		return podIsReady(pod)
	case helpers.PodStampApplied:
		return t.Kind == recoveryRewired || restarts != helpers.MainRestarts(pod)
	default:
		return state == helpers.PodStampApplying
	}
}

// livePod reads a pod from the API server, nil when it cannot.
func livePod(namespace, name string) *v1.Pod {
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), name, metav1.GetOptions{})
	if err != nil {
		return nil
	}
	return pod
}

func (w *recoveryWatcher) workOne(namespace string, t recoveryTask, cluster MeshnetStatus, daemons map[string]string) {
	// The tasks before this one took their time: asked again, a claim for
	// nothing would refuse a configure.
	if !t.stands(livePod(namespace, t.Pod)) {
		return
	}
	if _, claimed, err := helpers.AcquirePodClaim(namespace, t.Pod, "recovery"); err != nil || !claimed {
		return
	}
	defer func() {
		if err := helpers.ReleasePodClaim(namespace, t.Pod); err != nil {
			applog.Warnf("Recovery: could not release the claim on %s/%s: %v", namespace, t.Pod, err)
		}
	}()
	// And once more under the claim, a Restart may have held it meanwhile.
	pod := livePod(namespace, t.Pod)
	if !t.stands(pod) {
		return
	}
	id := helpers.IdentifyPod(namespace, t.Pod)
	if id == nil || id.UID != t.UID {
		return
	}
	meshnet, ready := recoveryMeshnet(cluster, daemons, pod.Spec.NodeName, os.Getenv("KUBENDT_MESHNET_PATH") == helpers.MeshnetPathStock)
	if !ready {
		w.mu.Lock()
		said := w.notBefore["held/"+namespace+"/"+t.Pod]
		if time.Now().After(said) {
			w.notBefore["held/"+namespace+"/"+t.Pod] = time.Now().Add(time.Minute)
			applog.Infof("Recovery: %s/%s waits for Meshnet (%s, %s on %s)", namespace, t.Pod, cluster.State, daemons[pod.Spec.NodeName], pod.Spec.NodeName)
		}
		w.mu.Unlock()
		return
	}
	forkPath := meshnet.Path == helpers.MeshnetPathFork
	state, stampedAt := helpers.StampOf(pod)
	switch {
	case state == helpers.PodStampApplied && stampedAt != helpers.MainRestarts(pod):
		w.restartedInPlace(namespace, pod, id, meshnet)
	case state == helpers.PodStampApplied && t.Kind == recoveryRewired:
		w.rewired(namespace, pod, id, meshnet)
	case state == helpers.PodStampApplying:
		// Whoever was putting its configuration back is gone, with part of it
		// applied. A replay on top could double what appends, so the pod is
		// made anew and recovered from nothing.
		applog.Infof("Recovery: %s/%s was left half configured, recreating it", namespace, t.Pod)
		helpers.RecordPodEvent(id, v1.EventTypeNormal, "RecoveryRestarted", "KubeNDT recreates the pod: its configuration was left half applied")
		if err := helpers.RestartPod(namespace, t.Pod, forkPath); err != nil {
			applog.Warnf("Recovery: could not recreate %s/%s: %v", namespace, t.Pod, err)
		}
	case state == "" && podIsReady(pod):
		w.recoverPod(namespace, id, meshnet)
	}
}

func (w *recoveryWatcher) recoverPod(namespace string, id *helpers.StampedPod, meshnet MeshnetStatus) {
	key := namespace + "/" + id.Name
	forkPath := meshnet.Path == helpers.MeshnetPathFork
	applog.Infof("Recovery: %s was recreated behind KubeNDT's back, putting its configuration back", key)
	if _, err := placeShaping(namespace, meshnet, map[string]bool{id.Name: true}); err != nil {
		applog.Warnf("Recovery: %v", err)
	}
	startedAt := time.Now()
	rec, recErr := helpers.RecoverPodKeepingHistory(namespace, id.Name, forkPath, startedAt)
	if recErr == nil {
		w.mu.Lock()
		delete(w.tries, key)
		delete(w.notBefore, key)
		w.mu.Unlock()
		id.SetRecoveryError("")
		msg := fmt.Sprintf("KubeNDT put the pod's configuration back after it was recreated: %d operation(s) replayed", rec.Replay.Replayed)
		helpers.RecordPodEvent(id, v1.EventTypeNormal, "Recovered", msg)
		applog.Infof("Recovery: %s recovered in %s (%d operation(s) replayed)", key, time.Since(startedAt).Round(time.Millisecond), rec.Replay.Replayed)
		return
	}

	w.mu.Lock()
	w.tries[key]++
	tries := w.tries[key]
	wait := time.Duration(tries*tries) * 10 * time.Second
	w.notBefore[key] = time.Now().Add(wait)
	w.mu.Unlock()
	if recErr.Stage == helpers.RecoverStageWait {
		// Not Ready after all: nothing was applied, the next sweeps take it up.
		return
	}
	if tries >= recoveryTries {
		id.Stamp(helpers.PodStampFailed)
		id.SetRecoveryError(recErr.Error())
		helpers.RecordPodEvent(id, v1.EventTypeWarning, "RecoveryFailed",
			fmt.Sprintf("KubeNDT could not put the pod's configuration back after %d tries, restart it to try again: %v", tries, recErr.Err))
		applog.Errorf("Recovery: gave up on %s after %d tries: %v", key, tries, recErr.Err)
		return
	}
	// Part of the history is on the pod now. The next try starts from a new
	// pod, after a wait that grows.
	applog.Warnf("Recovery: %s failed (try %d of %d), recreating it for another in %s: %v", key, tries, recoveryTries, wait, recErr.Err)
	if err := helpers.RestartPod(namespace, id.Name, forkPath); err != nil {
		applog.Warnf("Recovery: could not recreate %s: %v", key, err)
	}
}

// How many times a pod is recreated for a container that restarted in place,
// and over how long, before it is left alone: a process that keeps dying is
// not put right by one pod after another.
var (
	recoveryRestartLimit  = 3
	recoveryRestartWindow = 10 * time.Minute
)

// actionsLeavingProcess are the actions whose effect is, or may be, a process
// in the node's container rather than state in the pod's kernel: the NAT64
// translator, and a custom command, which could be anything.
var actionsLeavingProcess = map[string]bool{"nat64_enable": true, "custom": true}

// keepsItsState says whether a node whose container restarted in place still
// carries its configuration: its driver keeps all of it in the pod's kernel,
// which outlasts the container, and nothing in its history started a process.
func keepsItsState(driver any, ops []helpers.PersistedDriverOperation) bool {
	if !drivers_meta.KeepsStateOnRestart(driver) {
		return false
	}
	for _, op := range ops {
		kind := op.ActionType
		if kind == "" {
			kind = op.Action.Type
		}
		if actionsLeavingProcess[kind] {
			return false
		}
	}
	return true
}

// recentRecreations keeps the recreations inside the window and says whether
// one more is allowed.
func recentRecreations(times []time.Time, now time.Time) ([]time.Time, bool) {
	kept := times[:0:0]
	for _, t := range times {
		if now.Sub(t) < recoveryRestartWindow {
			kept = append(kept, t)
		}
	}
	return kept, len(kept) < recoveryRestartLimit
}

// record gives the pods their interface record, apart from the sweep: each
// is an exec, and a pod that does not answer must not hold the sweep. One
// that yields no record is left for a while.
func (w *recoveryWatcher) record(pods []*v1.Pod) {
	if len(pods) == 0 {
		return
	}
	w.mu.Lock()
	if w.recording {
		w.mu.Unlock()
		return
	}
	w.recording = true
	w.mu.Unlock()
	go func() {
		for _, pod := range pods {
			// One that has its record now is looked at like any other, at
			// once: a rest here would hide an interface made anew meanwhile.
			if id := helpers.IdentifyPod(pod.Namespace, pod.Name); id == nil || id.UID != pod.UID || !id.RefreshLinks(nil) {
				w.settle(pod.UID, recoveryReportRest)
			}
		}
		w.mu.Lock()
		w.recording = false
		w.mu.Unlock()
	}()
}

// settle leaves a pod's interfaces alone for a while: asking the pod takes
// the namespace's lock and an exec, not to be spent every sweep on a hint
// that stays.
func (w *recoveryWatcher) settle(uid k8stypes.UID, d time.Duration) {
	w.mu.Lock()
	w.settled[uid] = time.Now().Add(d)
	w.mu.Unlock()
}

// rewired acts on a pod whose daemon reports another interface than the one
// it was stamped on. The daemon's count of remakes decides where it rose
// since the stamp, and the pod's own kernel otherwise: a Topology outlives
// its pod, so its rows may still speak of the pod before, and an interface
// that is new because KubeNDT changed its link is the one to keep. One made anew
// carries nothing of what the node had on it, from its history or from its
// own start, and as for a container that lost its state the pod is
// recreated, never replayed on.
func (w *recoveryWatcher) rewired(namespace string, pod *v1.Pod, id *helpers.StampedPod, meshnet MeshnetStatus) {
	key := namespace + "/" + id.Name
	if meshnet.Path != helpers.MeshnetPathFork {
		w.settle(pod.UID, recoveryReportRest)
		return
	}
	remade, err := helpers.RemadeInPod(namespace, id.Name, pod.Annotations[helpers.PodLinksAnnotation], pod.Annotations[helpers.PodRemakesAnnotation])
	if err != nil || len(remade) == 0 {
		// The pod did not answer, or the rows spoke of another pod or of a
		// link changed since: the record is brought up to date.
		if err == nil {
			id.RefreshLinks(nil)
		}
		w.settle(pod.UID, recoveryHintRest)
		return
	}
	lost := "its interface " + strings.Join(remade, ", ") + " was made anew and what it carried on it went with it"
	if recoveryInterfaces() == "report" {
		applog.Infof("Recovery: %s, %s; it would be recreated, %s=report only says so", key, lost, RecoveryInterfacesEnv)
		w.settle(pod.UID, recoveryReportRest)
		return
	}
	w.recreate(namespace, id, meshnet, "it had an interface made anew", lost, "its interfaces keep being made anew")
}

// restartedInPlace is for a pod whose main container restarted since it was
// stamped. The pod and its network namespace are the same, so what lives in
// the kernel is still there and a node that keeps everything there is only
// stamped again. For the rest the process took its configuration with it, and
// the pod is made anew to be recovered from nothing: a replay on this one
// would run on top of what the kernel kept.
func (w *recoveryWatcher) restartedInPlace(namespace string, pod *v1.Pod, id *helpers.StampedPod, meshnet MeshnetStatus) {
	key := namespace + "/" + id.Name
	driver, err := helpers.GetDriverForListedPod(pod)
	if err != nil {
		return
	}
	history, err := helpers.OpenPodHistory(namespace, id.Name)
	if err != nil {
		// Not known whether it lost anything: the next sweep asks again.
		applog.Warnf("Recovery: could not read the history of %s: %v", key, err)
		return
	}
	// The kernel kept its state only if the pod is in the sandbox it was
	// stamped in: one made anew, after its worker rebooted, is the same pod
	// with an empty network namespace.
	sameSandbox := helpers.SameSandbox(pod)
	if sameSandbox && keepsItsState(driver, history.Operations()) {
		// Stamped once the container runs again, not while it is still down.
		if podIsReady(pod) {
			applog.Infof("Recovery: the container of %s restarted in place, its configuration lives in the pod's kernel and is still there", key)
			id.Restamp()
		}
		return
	}
	lost := "its container restarted and lost its configuration"
	if !sameSandbox {
		lost = "its sandbox was made anew and its configuration went with it"
	}
	w.recreate(namespace, id, meshnet, "it restarted", lost, "its container keeps restarting")
}

// recreate has the pod made anew for what it lost, unless it has been
// recreated too often of late: then it is left failed, for whoever fixes
// what keeps taking its state.
func (w *recoveryWatcher) recreate(namespace string, id *helpers.StampedPod, meshnet MeshnetStatus, what, lost, keeps string) {
	key := namespace + "/" + id.Name
	w.mu.Lock()
	times, allowed := recentRecreations(w.recreated[key], time.Now())
	if allowed {
		times = append(times, time.Now())
	}
	w.recreated[key] = times
	w.mu.Unlock()
	if !allowed {
		why := fmt.Sprintf("%s: the pod was recreated %d times in %s and %s again", keeps, recoveryRestartLimit, recoveryRestartWindow, what)
		id.Stamp(helpers.PodStampFailed)
		id.SetRecoveryError(why)
		helpers.RecordPodEvent(id, v1.EventTypeWarning, "RecoveryFailed", "KubeNDT stops recreating the pod, "+why+"; its logs say why, restart it once that is fixed")
		applog.Errorf("Recovery: gave up on %s, %s", key, why)
		// The failed stamp is what stops it from here on; the count starts
		// again for whoever restarts the pod.
		w.mu.Lock()
		delete(w.recreated, key)
		w.mu.Unlock()
		return
	}
	applog.Infof("Recovery: %s: %s, recreating the pod", key, lost)
	helpers.RecordPodEvent(id, v1.EventTypeNormal, "RecoveryRestarted", "KubeNDT recreates the pod: "+lost)
	if err := helpers.RestartPod(namespace, id.Name, meshnet.Path == helpers.MeshnetPathFork); err != nil {
		applog.Warnf("Recovery: could not recreate %s: %v", key, err)
	}
}
