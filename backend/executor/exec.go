package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// CommandExecutor is the interface that all executor types must satisfy.
// Concrete implementations are built by embedding KubectlBase (see base.go)
// and registered via Register or MustRegister.

const DefaultExecutorName = "kubectl"

type CommandExecutor interface {
	Name() string
	ExecCommand(podName, namespace string, command Command) error
	ExecCommandAndGet(podName, namespace string, command Command) (string, error)
}

type driverExecutorNamer interface {
	ExecutorName() string
}

var (
	executorsMu sync.RWMutex
	executors   = map[string]CommandExecutor{}
)

func Register(executor CommandExecutor) error {
	if executor == nil {
		return fmt.Errorf("executor cannot be nil")
	}

	name := strings.TrimSpace(executor.Name())
	if name == "" {
		return fmt.Errorf("executor name cannot be empty")
	}

	executorsMu.Lock()
	defer executorsMu.Unlock()
	if _, exists := executors[name]; exists {
		return fmt.Errorf("executor %q already registered", name)
	}
	executors[name] = executor
	return nil
}

func MustRegister(executor CommandExecutor) {
	if err := Register(executor); err != nil {
		panic(err)
	}
}

func Get(name string) (CommandExecutor, error) {
	executorsMu.RLock()
	defer executorsMu.RUnlock()

	executor, ok := executors[name]
	if !ok {
		return nil, fmt.Errorf("executor %q not registered", name)
	}
	return executor, nil
}

func ResolveForDriver(driver any) (CommandExecutor, string, error) {
	if d, ok := driver.(driverExecutorNamer); ok {
		name := strings.TrimSpace(d.ExecutorName())
		if name != "" {
			executor, err := Get(name)
			if err != nil {
				return nil, "", err
			}
			return executor, name, nil
		}
	}

	executor, err := Get(DefaultExecutorName)
	if err != nil {
		return nil, "", err
	}
	return executor, DefaultExecutorName, nil
}

// execTimeout is the global kubectl-exec deadline. Override with the
// KUBECTL_EXEC_TIMEOUT_SECONDS environment variable when running against
// slow clusters.
//
// Sizing rationale: the SSH layer used by ssh_qemu already detects dead
// sessions on its own via ConnectTimeout(5) + ServerAliveInterval(3) ×
// ServerAliveCountMax(2) = 11s, so this deadline does NOT need to be a
// dead-session detector. Its job is to bound legitimately-long commands.
// VyOS batched commits (delete + set + commit covering many subsystems
// like interfaces, NAT, OSPF, DNS, firewall) routinely take 10-20s the
// first time after the guest boots, when configd caches are cold. 30s
// gives comfortable headroom for those without delaying real failures.
var execTimeout = func() time.Duration {
	if v := os.Getenv("KUBECTL_EXEC_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 30 * time.Second
}()

// Bounded is a context that ends at the exec deadline, for the execs outside
// the executors: a read, a probe, a copy. One that never answers would hold
// its request for good, and with it the lock of the namespace it works on.
func Bounded() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), execTimeout)
}

// TimedOut is the error of an exec the deadline ended, nil when err is
// another's or there is none.
func TimedOut(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != context.DeadlineExceeded {
		return nil
	}
	return fmt.Errorf("exec timeout after %s", execTimeout)
}

// execDeadlines are the executors allowed longer than the global deadline:
// a guest whose API takes seconds per command runs a batch of actions as
// one exec of many commands. The global one still applies when larger.
var execDeadlines = map[string]time.Duration{}

func SetExecDeadline(executorName string, d time.Duration) { execDeadlines[executorName] = d }

func execDeadlineFor(executorName string) time.Duration {
	if d, ok := execDeadlines[executorName]; ok && d > execTimeout {
		return d
	}
	return execTimeout
}

func execViaKubectl(podName, namespace, container string, prefix []string, command []string, executorName string) (string, error) {
	if len(command) == 0 {
		return "", fmt.Errorf("empty command for executor %q", executorName)
	}

	effectiveCommand := make([]string, 0, len(prefix)+len(command))
	effectiveCommand = append(effectiveCommand, prefix...)
	effectiveCommand = append(effectiveCommand, command...)

	cmdText := strings.Join(effectiveCommand, " ")
	startedAt := time.Now()

	deadline := execDeadlineFor(executorName)
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()

	req := kubeclient.Clientset.CoreV1().RESTClient().
		Post().
		Resource("pods").
		Name(podName).
		Namespace(namespace).
		SubResource("exec").
		VersionedParams(&v1.PodExecOptions{
			Container: container,
			Command:   effectiveCommand,
			Stdin:     false,
			Stdout:    true,
			Stderr:    true,
			TTY:       false,
		}, scheme.ParameterCodec)

	executor, err := kubeclient.NewExecutor("POST", req.URL())
	if err != nil {
		return "", fmt.Errorf("exec init error for executor %q: %w", executorName, err)
	}

	var outBuf, errBuf bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &outBuf,
		Stderr: &errBuf,
	})
	duration := time.Since(startedAt)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			applog.Warnf("Exec TIMEOUT executor='%s' pod='%s' ns='%s' after %s cmd=%q", executorName, podName, namespace, duration.Round(time.Millisecond), cmdText)
			return "", fmt.Errorf("exec timeout after %s", duration.Round(time.Millisecond))
		}
		combined := strings.TrimSpace(outBuf.String() + "\n" + errBuf.String())
		applog.Errorf("Exec failed executor='%s' pod='%s' ns='%s' took=%s cmd=%q err=%v", executorName, podName, namespace, duration.Round(time.Millisecond), cmdText, err)
		if prog := missingProgram(effectiveCommand, err, combined); prog != "" {
			detail := firstLine(combined)
			if detail == "" {
				detail = "executable file not found in PATH"
			}
			return "", fmt.Errorf("'%s' is not in the pod's image: add it to the image or install it from the node's commands (%s)", prog, detail)
		}
		return "", fmt.Errorf("exec error: %v | output: %s", err, combined)
	}

	// Surface execs that succeed but eat most of the deadline. Helps catch
	// gradual slowdowns (busy API server, slow guest after boot, growing
	// commit fanout) before they start tripping the timeout.
	if duration > (deadline*7)/10 {
		applog.Warnf("Slow exec executor='%s' pod='%s' ns='%s' took=%s (%.0f%% of %s deadline) cmd=%q",
			executorName, podName, namespace,
			duration.Round(time.Millisecond),
			float64(duration)/float64(deadline)*100,
			deadline,
			cmdText)
	}

	// applog.Infof("Exec ok executor='%s' pod='%s' ns='%s' took=%s cmd=%q", executorName, podName, namespace, duration.Round(time.Millisecond), cmdText)
	return outBuf.String(), nil
}

// notFoundRe matches the shell's complaint about a missing command: BusyBox
// ("sh: iptables: not found"), dash ("sh: 1: iptables: not found") and bash
// ("bash: line 1: iptables: command not found").
var notFoundRe = regexp.MustCompile(`([^:\s]+): (?:command )?not found`)

// missingProgram names the program an exec could not find: the runtime says
// so when argv[0] is missing, the shell (exit 127) when a command inside
// `sh -c` is. Empty for any other failure.
func missingProgram(command []string, err error, output string) string {
	if strings.Contains(err.Error(), "executable file not found") && len(command) > 0 {
		return command[0]
	}
	if strings.Contains(err.Error(), "exit code 127") {
		if m := notFoundRe.FindStringSubmatch(output); m != nil {
			return m[1]
		}
	}
	return ""
}

// MissingProgram names the program a shell reported as not found in output
// ("sh: ip: not found"), "" when the output says nothing of the kind.
func MissingProgram(output string) string {
	if m := notFoundRe.FindStringSubmatch(output); m != nil {
		return m[1]
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func Exec(podName, namespace string, command []string) error {
	executor, err := Get(DefaultExecutorName)
	if err != nil {
		return err
	}
	return executor.ExecCommand(podName, namespace, NewArgsCommand(command))
}

// NetnsReadHook, set by the helpers package, runs a read wherever the pod
// has its netns tools, the pod itself or its toolbox. nil reads in the pod.
var NetnsReadHook func(namespace, pod string, command []string) ([]byte, error)

// ExecAndGetNetns is ExecAndGet for a command that needs a netns tool.
func ExecAndGetNetns(namespace, pod string, command []string) ([]byte, error) {
	if NetnsReadHook != nil {
		return NetnsReadHook(namespace, pod, command)
	}
	return ExecAndGet(namespace, pod, command)
}

func ExecAndGet(namespace, pod string, command []string) ([]byte, error) {
	req := kubeclient.Clientset.CoreV1().RESTClient().
		Post().
		Resource("pods").
		Name(pod).
		Namespace(namespace).
		SubResource("exec").
		VersionedParams(&v1.PodExecOptions{
			Command: command,
			Stdin:   false,
			Stdout:  true,
			Stderr:  true,
			TTY:     false,
		}, scheme.ParameterCodec)

	exec, err := kubeclient.NewExecutor("POST", req.URL())
	if err != nil {
		return nil, fmt.Errorf("exec init error: %w", err)
	}

	ctx, cancel := Bounded()
	defer cancel()
	var outBuf, errBuf bytes.Buffer
	if err := exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &outBuf,
		Stderr: &errBuf,
	}); err != nil {
		if late := TimedOut(ctx, err); late != nil {
			return nil, late
		}
		return nil, fmt.Errorf("exec error: %v\n%s", err, errBuf.String())
	}
	return outBuf.Bytes(), nil
}

func CopyToPod(pod, namespace, localPath, remotePath string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("cannot open local file %q: %w", localPath, err)
	}
	defer f.Close()

	// Stream the file into the pod via: sh -c "cat > <remotePath>"
	req := kubeclient.Clientset.CoreV1().RESTClient().
		Post().
		Resource("pods").
		Name(pod).
		Namespace(namespace).
		SubResource("exec").
		VersionedParams(&v1.PodExecOptions{
			Command: []string{"sh", "-c", fmt.Sprintf("cat > %q", remotePath)},
			Stdin:   true,
			Stdout:  false,
			Stderr:  true,
			TTY:     false,
		}, scheme.ParameterCodec)

	exec, err := kubeclient.NewExecutor("POST", req.URL())
	if err != nil {
		return fmt.Errorf("exec init error for cp: %w", err)
	}

	ctx, cancel := Bounded()
	defer cancel()
	var errBuf bytes.Buffer
	if err := exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:  io.NopCloser(f),
		Stderr: &errBuf,
	}); err != nil {
		if late := TimedOut(ctx, err); late != nil {
			return late
		}
		return fmt.Errorf("error copying to pod: %v\n%s", err, errBuf.String())
	}
	return nil
}
