package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"kubendt/applog"
	"kubendt/executor"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

type TerminalSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// Once its browser has gone a shell gets shellCloseGrace to end by itself,
// and what it was running shellInterruptPause to take the Ctrl-C before
// exit is typed, shellExits times.
const (
	shellCloseGrace     = 2 * time.Second
	shellInterruptPause = 300 * time.Millisecond
	shellExits          = 4
)

type WSMessage struct {
	Type string        `json:"type"` // "input" o "resize"
	Data string        `json:"data"` // Para input
	Size *TerminalSize `json:"size"` // Para resize
}

func InteractiveShellWebSocket(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	mode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("mode", "auto")))
	pod, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	podObj, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), pod, metav1.GetOptions{})
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pod not found"})
		return
	}

	// The shells this node offers, from its runtime and its driver. auto is
	// the serial console when there is one, the pod shell otherwise.
	shells := helpers.PodShells(podObj)
	shell := helpers.DefaultShell(shells)
	if mode != "auto" {
		var ok bool
		if shell, ok = helpers.FindShell(shells, mode); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("shell mode %q is not available on this node", mode)})
			return
		}
	}
	mode = shell.Mode
	useAttach := shell.Mode == "serial"

	containerName := ""
	if len(podObj.Spec.Containers) > 0 {
		containerName = podObj.Spec.Containers[0].Name
	}
	// Where the exec runs: the API's default container unless the shell is
	// the toolbox's, named further down once it is known to run.
	execContainer := ""

	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		applog.Errorf("Error WebSocket upgrade: %v", err)
		return
	}

	defer ws.Close()
	defer trackStream()()

	// A declared shell has its command; the pod shell probes for bash.
	shellToUse := "sh"
	var shellCmd []string
	if len(shell.Command) > 0 {
		shellCmd = shell.Command
	} else if !useAttach {
		checkReq := kubeclient.Clientset.CoreV1().RESTClient().
			Post().
			Resource("pods").
			Name(pod).
			Namespace(namespace).
			SubResource("exec").
			VersionedParams(&v1.PodExecOptions{
				Command: []string{"which", "bash"},
				Stdin:   false,
				Stdout:  true,
				Stderr:  true,
				TTY:     false,
			}, scheme.ParameterCodec)

		checkExec, err := kubeclient.NewExecutor("POST", checkReq.URL())
		if err == nil {
			checkOut := &strings.Builder{}
			checkCtx, checkDone := executor.Bounded()
			checkErr := checkExec.StreamWithContext(checkCtx, remotecommand.StreamOptions{
				Stdout: checkOut,
				Stderr: checkOut,
			})
			checkDone()
			if checkErr == nil && strings.Contains(checkOut.String(), "bash") {
				shellToUse = "bash"
			}
		}

		if shellToUse == "bash" {
			shellCmd = []string{"bash", "-i"}
		} else {
			shellCmd = []string{"sh", "-i"}
		}
	}

	stdoutReader, stdoutWriter := io.Pipe()
	stdinReader, stdinWriter := io.Pipe()
	defer stdinWriter.Close()

	// The stream lives as long as the shell. Kubernetes does not end what an
	// exec started when its client goes, so a browser that leaves has the
	// shell asked to exit, and the stream cancelled if it stays.
	streamCtx, stopStream := context.WithCancel(context.Background())
	defer stopStream()
	go keepAlive(ws, streamCtx.Done())

	// Channel to handle resize changes
	sizeChan := make(chan remotecommand.TerminalSize, 10)
	sizes := &sizeQueue{ch: sizeChan, done: streamCtx.Done()}

	runExecStream := func(command []string) error {
		req := kubeclient.Clientset.CoreV1().RESTClient().
			Post().
			Resource("pods").
			Name(pod).
			Namespace(namespace).
			SubResource("exec").
			VersionedParams(&v1.PodExecOptions{
				Container: execContainer,
				Command:   command,
				Stdin:     true,
				Stdout:    true,
				Stderr:    true,
				TTY:       true,
			}, scheme.ParameterCodec)

		exec, err := kubeclient.NewExecutor("POST", req.URL())
		if err != nil {
			return err
		}

		return exec.StreamWithContext(streamCtx, remotecommand.StreamOptions{
			Stdin:             stdinReader,
			Stdout:            stdoutWriter,
			Stderr:            stdoutWriter,
			Tty:               true,
			TerminalSizeQueue: sizes,
		})
	}

	runAttachStream := func() error {
		req := kubeclient.Clientset.CoreV1().RESTClient().
			Post().
			Resource("pods").
			Name(pod).
			Namespace(namespace).
			SubResource("attach").
			VersionedParams(&v1.PodAttachOptions{
				Container: containerName,
				Stdin:     true,
				Stdout:    true,
				Stderr:    true,
				TTY:       true,
			}, scheme.ParameterCodec)

		exec, err := kubeclient.NewExecutor("POST", req.URL())
		if err != nil {
			return err
		}

		return exec.StreamWithContext(streamCtx, remotecommand.StreamOptions{
			Stdin:             stdinReader,
			Stdout:            stdoutWriter,
			Stderr:            stdoutWriter,
			Tty:               true,
			TerminalSizeQueue: sizes,
		})
	}

	// Channel to signal when client sends first size
	firstSizeReceivedChan := make(chan bool, 1)
	var firstSizeReceived bool
	// Set once the browser has gone: however the shell ends after that is
	// the end of a closed window.
	var clientGone atomic.Bool

	// Receive data from user
	go func() {
		for {
			_, data, err := ws.ReadMessage()
			if err != nil {
				// Distinguish a clean client close (Normal/GoingAway/NoStatus,
				// also our own 1000 sent from the frontend) from a real broken
				// connection. Only the latter is interesting in the logs.
				left := websocket.IsCloseError(err,
					websocket.CloseNormalClosure,
					websocket.CloseGoingAway,
					websocket.CloseNoStatusReceived)
				if left {
					applog.Debugf("Shell closed by client (pod=%s, mode=%s)", pod, mode)
				} else if websocket.IsUnexpectedCloseError(err,
					websocket.CloseNormalClosure,
					websocket.CloseGoingAway,
					websocket.CloseNoStatusReceived,
					websocket.CloseAbnormalClosure) {
					applog.Warnf("Unexpected error reading WebSocket: %v", err)
				}
				clientGone.Store(true)
				time.AfterFunc(shellCloseGrace, stopStream)
				if useAttach {
					// The serial console gets one exit, and its closed stdin
					// is what ends the attach.
					_, _ = stdinWriter.Write([]byte("exit\n"))
					stdinWriter.Close()
					return
				}
				// What a person does before leaving: Ctrl-C for what runs, then
				// exit, more than once for a console inside a mode of its own
				// (vtysh in configure) or a shell opened from the shell. A
				// socket that only dropped (a proxy's idle timeout) is nobody
				// leaving, so what runs is left alone and Ctrl-U just clears a
				// line left half typed, never run with exit glued to it.
				// Closing a shell's stdin would only strand what it runs, so
				// a shell that still does not end is cancelled a moment later.
				first := byte(0x15)
				if left {
					first = 0x03
				}
				_, _ = stdinWriter.Write([]byte{first})
				time.Sleep(shellInterruptPause)
				_, _ = stdinWriter.Write([]byte(shell.Leave + strings.Repeat("exit\n", shellExits)))
				return
			}

			// Intentar parsear como mensaje estructurado JSON
			var msg WSMessage
			if err := json.Unmarshal(data, &msg); err == nil {
				// Es un mensaje JSON estructurado
				if msg.Type == "resize" && msg.Size != nil {
					// Mark first size as received
					if !firstSizeReceived {
						firstSizeReceived = true
						firstSizeReceivedChan <- true
					}
					// Send to resize channel
					select {
					case sizeChan <- remotecommand.TerminalSize{
						Width:  msg.Size.Cols,
						Height: msg.Size.Rows,
					}:
					default:
						// Vaciar el canal y enviar el nuevo
						select {
						case <-sizeChan:
						default:
						}
						sizeChan <- remotecommand.TerminalSize{
							Width:  msg.Size.Cols,
							Height: msg.Size.Rows,
						}
					}
					continue
				} else if msg.Type == "input" {
					// Escribir el input
					if _, err := stdinWriter.Write([]byte(msg.Data)); err != nil {
						return
					}
					continue
				}
			}

			// Si no es JSON o el parse falla, tratarlo como input raw (compatibilidad)
			if _, err := stdinWriter.Write(data); err != nil {
				return
			}
		}
	}()

	// Send data from pod to user. Once the browser has gone, what the shell
	// still says is dropped, so its last lines never wait on this pipe.
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		buf := make([]byte, 1024)
		for {
			n, err := stdoutReader.Read(buf)
			if err != nil {
				return
			}
			if err := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); err != nil {
				_, _ = io.Copy(io.Discard, stdoutReader)
				return
			}
		}
	}()
	defer stdoutWriter.Close()

	// The first toolbox of a pod may have to pull its image, so the terminal
	// says what it waits for.
	if shell.Toolbox {
		execContainer, _, err = helpers.EnsureToolbox(namespace, pod, func() {
			_, _ = io.WriteString(stdoutWriter, "Starting the toolbox...\r\n")
		})
		if err != nil {
			applog.Errorf("Toolbox shell (pod=%s): %v", pod, err)
			_, _ = io.WriteString(stdoutWriter, "The toolbox did not start: "+err.Error()+"\r\n")
			stdoutWriter.Close()
			<-forwarded
			return
		}
	}

	// WAIT for client to send first size BEFORE starting stream
	select {
	case <-firstSizeReceivedChan:
	case <-time.After(3 * time.Second):
	}
	if useAttach {
		err = runAttachStream()
	} else {
		err = runExecStream(shellCmd)
	}
	if err != nil {
		// A closed window ends its shell with whatever code the last command
		// left, or with the cancel. None of that is an error worth the log.
		msg := err.Error()
		if clientGone.Load() || streamCtx.Err() != nil ||
			strings.Contains(msg, "command terminated with exit code 127") ||
			strings.Contains(msg, "command terminated with exit code 130") ||
			strings.Contains(msg, "command terminated with exit code 129") {
			applog.Debugf("Interactive shell closed (client disconnect): %s", msg)
		} else {
			applog.Errorf("Error in interactive stream: %v", err)
			applog.Debugf("exec.Stream finished with error: %v", err)
		}
	}
}

// sizeQueue is the stream's remotecommand.TerminalSizeQueue. It ends with
// the stream, so nothing is left waiting for a resize that never comes.
type sizeQueue struct {
	ch   chan remotecommand.TerminalSize
	done <-chan struct{}
}

func (s *sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case size := <-s.ch:
		return &size
	case <-s.done:
		return nil
	}
}
