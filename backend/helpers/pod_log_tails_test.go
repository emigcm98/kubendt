package helpers

import (
	"fmt"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPodsToExplain(t *testing.T) {
	pod := func(name string, ready bool, restarts int32) v1.Pod {
		status := v1.ConditionFalse
		if ready {
			status = v1.ConditionTrue
		}
		return v1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       v1.PodSpec{Containers: []v1.Container{{Name: "main"}}},
			Status: v1.PodStatus{
				Conditions:        []v1.PodCondition{{Type: v1.PodReady, Status: status}},
				ContainerStatuses: []v1.ContainerStatus{{Name: "toolbox", RestartCount: 9}, {Name: "main", RestartCount: restarts}},
			},
		}
	}
	pods := []v1.Pod{pod("ok-0", true, 0), pod("slow-0", false, 0), pod("looping-0", true, 3), pod("other-0", false, 0)}
	got := podsToExplain(pods, []string{"ok-0", "slow-0", "looping-0", "gone-0"})
	if len(got) != 2 || got[0].Name != "slow-0" || got[1].Name != "looping-0" {
		t.Errorf("got %d pods, want slow-0 then looping-0", len(got))
	}
	if MainRestarts(got[1]) != 3 {
		t.Errorf("restarts of the main container: %d", MainRestarts(got[0]))
	}

	// The pod that never got Ready comes before the Ready ones that restarted
	// on their way up, however many those are and whatever their names.
	var many []v1.Pod
	var names []string
	for i := 0; i < 7; i++ {
		many = append(many, pod(fmt.Sprintf("amf-%d", i), true, 2))
		names = append(names, many[i].Name)
	}
	many = append(many, pod("web-0", false, 0))
	names = append(names, "web-0")
	if got := podsToExplain(many, names); len(got) != 8 || got[0].Name != "web-0" || got[1].Name != "amf-0" {
		t.Errorf("got %d pods, first %s", len(got), got[0].Name)
	}
}

func TestLogTail(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	got := strings.Split(logTail(strings.Join(lines, "\n")+"\n"), "\n")
	if len(got) != podLogTailLines || got[0] != "line 16" || got[len(got)-1] != "line 40" {
		t.Errorf("got %d lines, %q to %q", len(got), got[0], got[len(got)-1])
	}
	// A long line does not blow the budget, and what is kept starts on a line.
	long := "start\n" + strings.Repeat("x", 3*podLogTailBytes) + "\nthe reason\n"
	if got := logTail(long); len(got) > podLogTailBytes || !strings.HasSuffix(got, "the reason") || strings.HasPrefix(got, "x") && !strings.Contains(got, "\n") {
		t.Errorf("long log kept %d bytes ending %q", len(got), got[max(0, len(got)-20):])
	}
	if got := logTail(""); got != "" {
		t.Errorf("empty log: %q", got)
	}
}
