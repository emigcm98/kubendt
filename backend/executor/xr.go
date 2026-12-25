package executor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Cisco XRd executors.
const (
	XRCLIExecutorName   = "xr_cli"   // a command of the router's CLI, a read
	XRApplyExecutorName = "xr_apply" // configuration lines, one commit over gNMI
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

// XRApplyExecutor commits configuration through the router's gNMI service,
// which the node image's kubendt-apply reaches from inside the pod: the rows
// as lines of the router's CLI, one commit that takes all of them or none.
type XRApplyExecutor struct{ KubectlBase }

// xrConfigFile is what the commit is given: each row from the top of the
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

// The lines travel encoded, so none has to survive a shell's quoting.
var dispatchAsXRApply DispatchFunc = func(name string, command Command) ([]string, error) {
	if command.Kind != CommandKindArgs {
		return nil, fmt.Errorf("executor %q expects args commands, but got %q", name, command.Kind)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(xrConfigFile(command.Args)))
	return []string{"echo " + encoded + " | base64 -d | /usr/local/bin/kubendt-apply"}, nil
}

var xrGNMIErrorRe = regexp.MustCompile(`(?s)desc = (\{.*\})`)

// xrGNMIErrors is what the router said in a failed gNMI call, a message per
// error; nil when the output carries none.
func xrGNMIErrors(output string) []string {
	m := xrGNMIErrorRe.FindStringSubmatch(output)
	if m == nil {
		return nil
	}
	var reply struct {
		Errors struct {
			Error []struct {
				Message string `json:"error-message"`
			} `json:"error"`
		} `json:"cisco-grpc:errors"`
	}
	if err := json.Unmarshal([]byte(m[1]), &reply); err != nil {
		return nil
	}
	var out []string
	for _, e := range reply.Errors.Error {
		if msg := strings.TrimSpace(e.Message); msg != "" {
			out = append(out, msg)
		}
	}
	return out
}

// xrRefusal reads why a commit failed. A line the router cannot read comes
// back under a banner of "!!" lines, with the line itself. One it reads and
// then rejects comes as its reason alone. Either way nothing of the commit
// is kept. Nil when the output is no refusal of the router's.
func xrRefusal(output string) error {
	messages := xrGNMIErrors(output)
	if len(messages) == 0 {
		return nil
	}
	var refused, why []string
	for _, msg := range messages {
		banner := false
		for _, raw := range strings.Split(msg, "\n") {
			line := strings.TrimSpace(raw)
			switch {
			case line == "" || line == "!" || line == "end":
			case strings.HasPrefix(line, "!!%"):
				why = appendNew(why, strings.TrimSpace(line[3:]))
			case strings.HasPrefix(line, "!!"):
				banner = true
			case banner:
				refused = appendNew(refused, line)
			default:
				why = appendNew(why, line)
			}
		}
	}
	switch {
	case len(refused) > 0 && len(why) > 0:
		return fmt.Errorf("XRd did not take %q: %s", strings.Join(refused, "; "), strings.Join(why, "; "))
	case len(refused) > 0:
		return fmt.Errorf("XRd did not take %q", strings.Join(refused, "; "))
	default:
		return fmt.Errorf("XRd refused the commit: %s", strings.Join(why, "; "))
	}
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
