package executor

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// Cisco XRd executors.
const (
	XRCLIExecutorName   = "xr_cli"   // a command of the router's CLI, a read
	XRApplyExecutorName = "xr_apply" // configuration lines, one commit
)

// XRCLIExecutor runs one command of the router's own CLI, which takes it as
// a single argument: kubectl exec <pod> -- /pkg/bin/xr_cli "show version".
type XRCLIExecutor struct{ KubectlBase }

// CommandKind: xr_cli takes the whole command as one argument.
func (XRCLIExecutor) CommandKind() CommandKind { return CommandKindLine }

// The CLI prints the command between dashes before its answer.
func (e XRCLIExecutor) ExecCommandAndGet(podName, namespace string, command Command) (string, error) {
	reply, err := e.KubectlBase.ExecCommandAndGet(podName, namespace, command)
	if err != nil {
		return "", err
	}
	reply = strings.ReplaceAll(reply, "\r", "")
	first, rest, _ := strings.Cut(strings.TrimLeft(reply, "\n"), "\n")
	if strings.HasPrefix(first, "---") && strings.HasSuffix(strings.TrimSpace(first), "---") {
		reply = rest
	}
	return reply, nil
}

func (e XRCLIExecutor) ExecCommand(podName, namespace string, command Command) error {
	_, err := e.ExecCommandAndGet(podName, namespace, command)
	return err
}

// XRApplyExecutor commits configuration through the image's own helper. The
// CLI takes no configuration mode on its standard input, the helper does:
// a file of lines, one commit.
type XRApplyExecutor struct{ KubectlBase }

// xrConfigFile is what the helper is given: each row from the top of the
// configuration, a row being one line written whole ("interface X shutdown")
// or a block as the router shows it.
func xrConfigFile(rows []string) string {
	var b strings.Builder
	for _, row := range rows {
		b.WriteString(strings.TrimRight(row, "\n"))
		b.WriteString("\nroot\n")
	}
	return b.String()
}

// The file travels encoded, so no line has to survive a shell's quoting.
var dispatchAsXRApply DispatchFunc = func(name string, command Command) ([]string, error) {
	if command.Kind != CommandKindArgs {
		return nil, fmt.Errorf("executor %q expects args commands, but got %q", name, command.Kind)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(xrConfigFile(command.Args)))
	script := "f=$(mktemp) && echo " + encoded + " | base64 -d > $f && source /pkg/bin/ztp_helper.sh >/dev/null 2>&1 && xrapply $f; rc=$?; rm -f $f; exit $rc"
	return []string{script}, nil
}

// xrRefusal reads what the helper printed when a commit failed. The router
// shows the lines it did not take, nested as it keeps them, under a banner
// of "!!" lines, and after a line that parsed its reason on a "!!%" one.
// The lines it did take are committed all the same. Nil when the output is
// no refusal of the router's.
func xrRefusal(output string) error {
	var shown, failed, why []string
	var path []string
	banner := false
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.Contains(line, "errors cannot be displayed"):
			return fmt.Errorf("XRd refused part of the commit and could not show which lines")
		case line == "" || line == "!" || line == "end" || strings.HasPrefix(line, "command terminated"):
		case strings.HasPrefix(line, "!!%"):
			if len(path) > 0 {
				failed = appendNew(failed, strings.Join(path, " "))
			}
			why = appendNew(why, strings.TrimSpace(line[3:]))
		case strings.HasPrefix(line, "!!"):
			banner = true
		default:
			depth := len(raw) - len(strings.TrimLeft(raw, " "))
			if depth > len(path) {
				depth = len(path)
			}
			path = append(path[:depth:depth], line)
			shown = append(shown, strings.Join(path, " "))
		}
	}
	// With reasons, the lines they follow; without, every line shown.
	refused := failed
	if len(refused) == 0 {
		refused = shown
	}
	if !banner || len(refused) == 0 {
		return nil
	}
	msg := fmt.Sprintf("XRd did not take %q", strings.Join(refused, "; "))
	if len(why) > 0 {
		msg += ": " + strings.Join(why, "; ")
	}
	return fmt.Errorf("%s", msg)
}

func appendNew(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func (e XRApplyExecutor) ExecCommandAndGet(podName, namespace string, command Command) (string, error) {
	reply, err := e.KubectlBase.ExecCommandAndGet(podName, namespace, command)
	if err == nil {
		return reply, nil
	}
	if _, output, found := strings.Cut(err.Error(), "| output:"); found {
		if refusal := xrRefusal(output); refusal != nil {
			return "", refusal
		}
	}
	return "", err
}

func (e XRApplyExecutor) ExecCommand(podName, namespace string, command Command) error {
	_, err := e.ExecCommandAndGet(podName, namespace, command)
	return err
}

func init() {
	MustRegister(XRCLIExecutor{KubectlBase: NewKubectlBase(XRCLIExecutorName, []string{"/pkg/bin/xr_cli"}, DispatchAsSingleArg)})
	MustRegister(XRApplyExecutor{KubectlBase: NewKubectlBase(XRApplyExecutorName, []string{"bash", "-c"}, dispatchAsXRApply)})

	BatchableExecutors[XRApplyExecutorName] = true
}
