package handlers

import (
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"kubendt/helpers"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	recoveryRecover  = "recover"  // Ready and without a stamp: recreated behind KubeNDT's back
	recoveryRecreate = "recreate" // left half way by whoever was on it
)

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
	slots     chan struct{}
}

func newRecoveryWatcher() *recoveryWatcher {
	return &recoveryWatcher{
		readySeen: map[k8stypes.UID]time.Time{},
		tries:     map[string]int{},
		notBefore: map[string]time.Time{},
		busy:      map[string]bool{},
		slots:     make(chan struct{}, recoveryParallel),
	}
}

// StartRecoveryWatcher runs the sweep until ctx ends. It never blocks the
// start: with no cluster to read, a sweep is nothing.
func StartRecoveryWatcher(ctx context.Context) {
	if !RecoveryEnabled() {
		log.Printf("ℹ️ Recovery of recreated pods is off (%s)", RecoveryEnv)
		return
	}
	w := newRecoveryWatcher()
	log.Printf("ℹ️ Recovery of recreated pods is on, the lab pods are read every %s", recoverySweepEvery)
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
func recoveryTasks(namespace string, pods []*v1.Pod, now time.Time, readySeen map[k8stypes.UID]time.Time, notBefore map[string]time.Time) []recoveryTask {
	var tasks []recoveryTask
	for _, pod := range pods {
		if pod.DeletionTimestamp != nil || len(pod.Spec.Containers) == 0 {
			delete(readySeen, pod.UID)
			continue
		}
		state, _ := helpers.StampOf(pod)
		switch state {
		case "":
			if !podIsReady(pod) {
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
			tasks = append(tasks, recoveryTask{Pod: pod.Name, UID: pod.UID, Kind: recoveryRecover})
		case helpers.PodStampApplying:
			tasks = append(tasks, recoveryTask{Pod: pod.Name, UID: pod.UID, Kind: recoveryRecreate})
		default:
			delete(readySeen, pod.UID)
		}
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Pod < tasks[j].Pod })
	return tasks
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
	if !kubeclient.IsConfigured() || kubeclient.Clientset == nil {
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
	w.mu.Lock()
	defer w.mu.Unlock()
	for uid := range w.readySeen {
		if !live[uid] {
			delete(w.readySeen, uid)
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
			if state, _ := helpers.StampOf(pod); state == helpers.PodStampApplied {
				delete(w.tries, ns.Name+"/"+pod.Name)
				delete(w.notBefore, ns.Name+"/"+pod.Name)
			}
		}
		tasks := recoveryTasks(ns.Name, nsPods, now, w.readySeen, w.notBefore)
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
		log.Printf("⚠️ Recovery: could not mark %s as adopted: %v", namespace, err)
		return
	}
	log.Printf("ℹ️ Recovery: took the %d pod(s) of %s as they are, from now on a pod recreated there is recovered", len(names), namespace)
}

// work does the tasks of one namespace, one at a time, under the namespace's
// lock so it never runs inside a deploy, a modify or a clear, and each under
// its pod's claim so it never meets a Restart nor another backend.
func (w *recoveryWatcher) work(ctx context.Context, namespace string, tasks []recoveryTask) {
	defer w.done(namespace)
	w.slots <- struct{}{}
	defer func() { <-w.slots }()

	claims, err := helpers.PodClaims(namespace)
	if err != nil {
		return
	}
	var free []recoveryTask
	for _, t := range tasks {
		if claims[t.Pod] == nil {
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
			log.Printf("⚠️ Recovery: could not release the lock of %s: %v", namespace, err)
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

func (w *recoveryWatcher) workOne(namespace string, t recoveryTask, cluster MeshnetStatus, daemons map[string]string) {
	if _, claimed, err := helpers.AcquirePodClaim(namespace, t.Pod, "recovery"); err != nil || !claimed {
		return
	}
	defer func() {
		if err := helpers.ReleasePodClaim(namespace, t.Pod); err != nil {
			log.Printf("⚠️ Recovery: could not release the claim on %s/%s: %v", namespace, t.Pod, err)
		}
	}()
	// The sweep read a cache: the pod as it is now decides.
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), t.Pod, metav1.GetOptions{})
	if err != nil || pod.UID != t.UID || pod.DeletionTimestamp != nil {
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
			log.Printf("⏳ Recovery: %s/%s waits for Meshnet (%s, %s on %s)", namespace, t.Pod, cluster.State, daemons[pod.Spec.NodeName], pod.Spec.NodeName)
		}
		w.mu.Unlock()
		return
	}
	forkPath := meshnet.Path == helpers.MeshnetPathFork
	state, _ := helpers.StampOf(pod)
	switch {
	case state == helpers.PodStampApplying:
		// Whoever was putting its configuration back is gone, with part of it
		// applied. A replay on top could double what appends, so the pod is
		// made anew and recovered from nothing.
		log.Printf("♻️ Recovery: %s/%s was left half configured, recreating it", namespace, t.Pod)
		helpers.RecordPodEvent(id, v1.EventTypeNormal, "RecoveryRestarted", "KubeNDT recreates the pod: its configuration was left half applied")
		if err := helpers.RestartPod(namespace, t.Pod, forkPath); err != nil {
			log.Printf("⚠️ Recovery: could not recreate %s/%s: %v", namespace, t.Pod, err)
		}
	case state == "" && podIsReady(pod):
		w.recoverPod(namespace, id, meshnet)
	}
}

func (w *recoveryWatcher) recoverPod(namespace string, id *helpers.StampedPod, meshnet MeshnetStatus) {
	key := namespace + "/" + id.Name
	forkPath := meshnet.Path == helpers.MeshnetPathFork
	log.Printf("♻️ Recovery: %s was recreated behind KubeNDT's back, putting its configuration back", key)
	if _, err := placeShaping(namespace, meshnet, map[string]bool{id.Name: true}); err != nil {
		log.Printf("⚠️ Recovery: %v", err)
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
		log.Printf("✅ Recovery: %s recovered in %s (%d operation(s) replayed)", key, time.Since(startedAt).Round(time.Millisecond), rec.Replay.Replayed)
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
		log.Printf("❌ Recovery: gave up on %s after %d tries: %v", key, tries, recErr.Err)
		return
	}
	// Part of the history is on the pod now. The next try starts from a new
	// pod, after a wait that grows.
	log.Printf("⚠️ Recovery: %s failed (try %d of %d), recreating it for another in %s: %v", key, tries, recoveryTries, wait, recErr.Err)
	if err := helpers.RestartPod(namespace, id.Name, forkPath); err != nil {
		log.Printf("⚠️ Recovery: could not recreate %s: %v", key, err)
	}
}
