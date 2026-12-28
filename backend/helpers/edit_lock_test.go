package helpers

import (
	"testing"
	"time"
)

func TestAnEditIsOneAtATimeAndOfWhoHasItsID(t *testing.T) {
	fakeLockStore(t)
	edit, opened, err := OpenEdit("lab", "alice")
	if err != nil || !opened || edit.By != "alice" || edit.StartedAt == "" || len(edit.ID) != 32 {
		t.Fatalf("first edit: %+v %v %v", edit, opened, err)
	}
	other, opened, err := OpenEdit("lab", "bob")
	if err != nil || opened || other.By != "alice" {
		t.Fatalf("a second edit must come back with the first's: %+v %v %v", other, opened, err)
	}
	if got, err := CurrentEdit("lab"); err != nil || got == nil || got.ID != edit.ID {
		t.Fatalf("the edit in course: %+v %v", got, err)
	}
	for id, want := range map[string]bool{edit.ID: true, "another": false, "": false} {
		if kept, err := KeepEdit("lab", id); err != nil || kept != want {
			t.Errorf("keep %q: %v %v, want %v", id, kept, err, want)
		}
	}
	for _, id := range []string{"another", ""} {
		if ended, err := EndEdit("lab", id); err != nil || ended {
			t.Errorf("id %q ended an edit that is not its own: %v %v", id, ended, err)
		}
	}
	if ended, err := EndEdit("lab", edit.ID); err != nil || !ended {
		t.Fatalf("end: %v %v", ended, err)
	}
	if ended, err := EndEdit("lab", edit.ID); err != nil || ended {
		t.Fatalf("a second end finds nothing: %v %v", ended, err)
	}
	if got, err := CurrentEdit("lab"); err != nil || got != nil {
		t.Fatalf("nobody edits now: %+v %v", got, err)
	}
	if kept, err := KeepEdit("lab", edit.ID); err != nil || kept {
		t.Fatalf("an ended edit cannot be kept: %v %v", kept, err)
	}
}

// A browser that is gone leaves its edit to lapse. It is over then even if
// nobody took the lab: another may have changed it and left in between.
func TestAnEditLapsesWhenItIsNotKept(t *testing.T) {
	fakeLockStore(t)
	now := time.Now()
	lockNow = func() time.Time { return now }
	edit, _, err := OpenEdit("lab", "alice")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(170 * time.Second)
	if kept, err := KeepEdit("lab", edit.ID); err != nil || !kept {
		t.Fatalf("kept in time: %v %v", kept, err)
	}
	now = now.Add(170 * time.Second)
	if got, _ := CurrentEdit("lab"); got == nil || got.StartedAt != edit.StartedAt {
		t.Fatalf("a kept edit is the same one, got %+v", got)
	}
	now = now.Add(20 * time.Second)
	if got, _ := CurrentEdit("lab"); got != nil {
		t.Fatalf("the edit should have lapsed, got %+v", got)
	}
	if kept, err := KeepEdit("lab", edit.ID); err != nil || kept {
		t.Fatalf("a lapsed edit cannot be kept: %v %v", kept, err)
	}
	next, opened, err := OpenEdit("lab", "bob")
	if err != nil || !opened || next.By != "bob" || next.ID == edit.ID {
		t.Fatalf("bob takes the lab: %+v %v %v", next, opened, err)
	}
	if ended, err := EndEdit("lab", edit.ID); err != nil || ended {
		t.Fatalf("the old id must not end bob's: %v %v", ended, err)
	}
}

// The edit and the operation's lock are apart: an operation of the edit takes
// its own, and neither ends with the other.
func TestAnEditAndAnOperationAreApart(t *testing.T) {
	fakeLockStore(t)
	edit, _, err := OpenEdit("lab", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, acquired, err := AcquireNamespaceOperationLock("lab", "modify-network"); err != nil || !acquired {
		t.Fatalf("operation in an edit: %v %v", acquired, err)
	}
	if err := ReleaseNamespaceOperationLock("lab"); err != nil {
		t.Fatal(err)
	}
	if got, _ := CurrentEdit("lab"); got == nil || got.ID != edit.ID {
		t.Fatalf("the edit outlives its operations, got %+v", got)
	}
}
