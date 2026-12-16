package helpers

import (
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestValidToolboxName(t *testing.T) {
	for name, ok := range map[string]bool{
		"toolbox-0123abcdef": true,
		"capture-0123abcdef": true, // injected before the rename
		"toolbox-0123":       false,
		"debug-0123abcdef":   false,
		"toolbox-0123ABCDEF": false,
		"":                   false,
	} {
		if got := ValidToolboxName(name); got != ok {
			t.Errorf("ValidToolboxName(%q) = %v, want %v", name, got, ok)
		}
	}
	if n := newToolboxName(); !ValidToolboxName(n) {
		t.Errorf("minted name %q is not valid", n)
	}
}

func TestToolboxImage(t *testing.T) {
	t.Setenv("KUBENDT_TOOLBOX_IMAGE", "")
	t.Setenv("KUBENDT_CAPTURE_IMAGE", "")
	if got := ToolboxImage(); got != DefaultToolboxImage() {
		t.Errorf("default image %q, want %q", got, DefaultToolboxImage())
	}
	t.Setenv("KUBENDT_CAPTURE_IMAGE", "mirror/capture:1")
	if got := ToolboxImage(); got != "mirror/capture:1" {
		t.Errorf("old variable ignored, got %q", got)
	}
	t.Setenv("KUBENDT_TOOLBOX_IMAGE", "mirror/toolbox:1")
	if got := ToolboxImage(); got != "mirror/toolbox:1" {
		t.Errorf("new variable does not win, got %q", got)
	}
}

func TestToolboxPullPolicy(t *testing.T) {
	for image, want := range map[string]v1.PullPolicy{
		"ghcr.io/emigcm98/kubendt-toolbox:latest":        v1.PullAlways,
		"nicolaka/netshoot":                              v1.PullAlways,
		"ghcr.io/emigcm98/kubendt-toolbox:1.8.0":         v1.PullIfNotPresent,
		"localhost:5000/kubendt-toolbox:dev":             v1.PullIfNotPresent,
		"ghcr.io/emigcm98/kubendt-toolbox@sha256:abcdef": v1.PullIfNotPresent,
	} {
		if got := toolboxPullPolicy(image); got != want {
			t.Errorf("%s: %s, want %s", image, got, want)
		}
	}
}

func TestToolboxCommandFallsBackWithoutTini(t *testing.T) {
	cmd := toolboxCommand()
	if len(cmd) != 5 || cmd[0] != "sh" || cmd[1] != "-c" || cmd[4] != toolboxKeeper {
		t.Fatalf("shape: %v", cmd)
	}
	if !strings.Contains(cmd[2], `exec tini -- sh -c "$1"`) || !strings.HasSuffix(cmd[2], `; eval "$1"`) {
		t.Errorf("command: %s", cmd[2])
	}
}

// The toolbox has to outlive whatever was started in it, so its keeper never
// ends by itself, and ends at once when the pod goes.
func TestToolboxKeeperNeverEndsByItself(t *testing.T) {
	if !strings.Contains(toolboxKeeper, "while :; do") || !strings.HasPrefix(toolboxKeeper, "trap 'exit 0' TERM") {
		t.Errorf("keeper: %s", toolboxKeeper)
	}
}

func TestToolboxEpoch(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	now := created.Add(48 * time.Hour)
	running := func(started time.Time) v1.ContainerStatus {
		return v1.ContainerStatus{Name: "toolbox-0123abcdef", State: v1.ContainerState{Running: &v1.ContainerStateRunning{StartedAt: metav1.NewTime(started)}}}
	}
	ended := v1.ContainerStatus{Name: "toolbox-fedcba9876", State: v1.ContainerState{Terminated: &v1.ContainerStateTerminated{}}}
	second := created.Add(30 * time.Hour)
	for name, tc := range map[string]struct {
		statuses []v1.ContainerStatus
		want     time.Time
	}{
		"no toolbox at all":           {nil, now},
		"its only toolbox ended":      {[]v1.ContainerStatus{ended}, now},
		"a second one runs":           {[]v1.ContainerStatus{ended, running(second)}, second.Add(-toolboxClockSlack)},
		"the first one, with the pod": {[]v1.ContainerStatus{running(created.Add(10 * time.Second))}, created},
		"somebody else's container":   {[]v1.ContainerStatus{{Name: "debugger-1", State: v1.ContainerState{Running: &v1.ContainerStateRunning{StartedAt: metav1.NewTime(second)}}}}, now},
	} {
		pod := &v1.Pod{Status: v1.PodStatus{EphemeralContainerStatuses: tc.statuses}}
		if got := toolboxEpoch(pod, created, now); !got.Equal(tc.want) {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}
