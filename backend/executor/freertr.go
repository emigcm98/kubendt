package executor

import (
	"fmt"
	"net/url"
	"strings"
)

// freeRtr executors. The router answers an HTTP API of its own, which the
// image's entrypoint opens on the pod's loopback: one GET carries
// configuration lines or one exec command, and the reply is text, with
// status 200 whatever happened.
const (
	FreeRtrConfigExecutorName = "freertr_config" // configuration, a row per line or block
	FreeRtrExecExecutorName   = "freertr_exec"   // one exec command, a show
)

// FreeRtrAPI is where the image's entrypoint puts the router's API.
const FreeRtrAPI = "http://127.0.0.1:8080/.api./"

// FreeRtrLineSep parts the lines of a configuration row, the line that
// enters a mode and the ones that go inside it: "interface ethernet1 /
// shutdown". A row is whole in itself, so rows run one by one or together.
const FreeRtrLineSep = " / "

// freertrRequestMax keeps a request well under what the router's HTTP server
// reads, somewhere above 40 kB.
const freertrRequestMax = 8000

var freertrGet = []string{"wget", "-q", "-T", "20", "-O", "-"}

// FreeRtrConfigExecutor sends configuration rows and reads the reply for the
// lines the router refused. Not batchable: the router applies a request line
// by line, the rest of it too when one is refused, so each action runs on
// its own and answers for itself.
type FreeRtrConfigExecutor struct{ KubectlBase }

// FreeRtrExecExecutor runs one exec command of the router's CLI, a show,
// and hands back what it printed.
// e.g.: kubectl exec <pod> -- wget -q -T 20 -O - http://127.0.0.1:8080/.api./exec/show+ipv4+route+v1
type FreeRtrExecExecutor struct{ KubectlBase }

// freertrConfigLines is the lines of the rows as the router takes them. A
// row that enters a mode leaves it at its end, and the next starts from the
// top. The API parts a request's lines at every slash, after decoding, so
// a line that has one cannot travel.
func freertrConfigLines(rows []string) ([]string, error) {
	var lines []string
	for _, row := range rows {
		parts := strings.Split(row, FreeRtrLineSep)
		for _, line := range parts {
			line = strings.TrimSpace(line)
			if line == "" {
				return nil, fmt.Errorf("empty line in freeRtr configuration row %q", row)
			}
			if strings.Contains(line, "/") {
				return nil, fmt.Errorf("freeRtr's API cannot carry a line with a slash: %q", line)
			}
			lines = append(lines, line)
		}
		if len(parts) > 1 {
			lines = append(lines, "exit")
		}
	}
	return lines, nil
}

func freertrPath(lines []string) string {
	escaped := make([]string, len(lines))
	for i, line := range lines {
		escaped[i] = url.QueryEscape(line)
	}
	return strings.Join(escaped, "/")
}

var dispatchAsFreeRtrConfig DispatchFunc = func(name string, command Command) ([]string, error) {
	if command.Kind != CommandKindArgs {
		return nil, fmt.Errorf("executor %q expects args commands, but got %q", name, command.Kind)
	}
	lines, err := freertrConfigLines(command.Args)
	if err != nil {
		return nil, err
	}
	return []string{FreeRtrAPI + "config/" + freertrPath(lines)}, nil
}

var dispatchAsFreeRtrExec DispatchFunc = func(name string, command Command) ([]string, error) {
	if command.Kind != CommandKindArgs {
		return nil, fmt.Errorf("executor %q expects args commands, but got %q", name, command.Kind)
	}
	return []string{FreeRtrAPI + "exec/" + url.QueryEscape(strings.Join(command.Args, " "))}, nil
}

// freertrRefusals reads the reply to a configuration request. The router
// echoes a line it took behind a "#", writes "bad:" before one its parser
// did not know and puts a "%" message under one it could not apply.
func freertrRefusals(reply string) error {
	var refused []string
	last := ""
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#"):
			last = strings.TrimSpace(line[1:])
		case strings.HasPrefix(line, "bad:"):
			refused = append(refused, fmt.Sprintf("%q is no command there", strings.TrimSpace(line[len("bad:"):])))
		case strings.HasPrefix(line, "%"):
			refused = append(refused, fmt.Sprintf("%q: %s", last, strings.TrimSpace(line[1:])))
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return fmt.Errorf("freeRtr refused %s", strings.Join(refused, "; "))
}

// freertrRequests groups rows into requests the router's server reads whole.
func freertrRequests(rows []string) [][]string {
	var requests [][]string
	size := 0
	for _, row := range rows {
		n := len(url.QueryEscape(row)) + len("/exit/")
		if len(requests) == 0 || size+n > freertrRequestMax {
			requests = append(requests, nil)
			size = 0
		}
		requests[len(requests)-1] = append(requests[len(requests)-1], row)
		size += n
	}
	return requests
}

func (e FreeRtrConfigExecutor) ExecCommandAndGet(podName, namespace string, command Command) (string, error) {
	if err := command.Validate(); err != nil {
		return "", fmt.Errorf("invalid command for executor %q: %w", e.Name(), err)
	}
	var replies []string
	for _, rows := range freertrRequests(command.Args) {
		request := NewArgsCommand(rows)
		request.Container = command.Container
		reply, err := e.KubectlBase.ExecCommandAndGet(podName, namespace, request)
		if err != nil {
			return "", err
		}
		if err := freertrRefusals(reply); err != nil {
			return "", err
		}
		replies = append(replies, strings.TrimSpace(reply))
	}
	return strings.Join(replies, "\n"), nil
}

func (e FreeRtrConfigExecutor) ExecCommand(podName, namespace string, command Command) error {
	_, err := e.ExecCommandAndGet(podName, namespace, command)
	return err
}

// An exec command the router does not take answers one line that starts
// with a "%".
func (e FreeRtrExecExecutor) ExecCommandAndGet(podName, namespace string, command Command) (string, error) {
	reply, err := e.KubectlBase.ExecCommandAndGet(podName, namespace, command)
	if err != nil {
		return "", err
	}
	reply = strings.ReplaceAll(reply, "\r", "")
	if first := strings.TrimSpace(reply); strings.HasPrefix(first, "%") {
		return "", fmt.Errorf("freeRtr: %s", strings.TrimSpace(strings.SplitN(first, "\n", 2)[0][1:]))
	}
	return reply, nil
}

func (e FreeRtrExecExecutor) ExecCommand(podName, namespace string, command Command) error {
	_, err := e.ExecCommandAndGet(podName, namespace, command)
	return err
}

func init() {
	MustRegister(FreeRtrConfigExecutor{KubectlBase: NewKubectlBase(FreeRtrConfigExecutorName, freertrGet, dispatchAsFreeRtrConfig)})
	MustRegister(FreeRtrExecExecutor{KubectlBase: NewKubectlBase(FreeRtrExecExecutorName, freertrGet, dispatchAsFreeRtrExec)})
}
