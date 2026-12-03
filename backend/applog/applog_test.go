package applog

import (
	"bytes"
	"log"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

// fresh empties the memory and catches what would go to stderr.
func fresh(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	mu.Lock()
	prevOut, prevLevel := out, level.Level()
	out, kept, head, lastSeq = buf, kept[:0], 0, 0
	mu.Unlock()
	level.Set(slog.LevelInfo)
	t.Cleanup(func() {
		mu.Lock()
		out, kept, head, lastSeq = prevOut, kept[:0], 0, 0
		mu.Unlock()
		level.Set(prevLevel)
	})
	return buf
}

func TestALineCarriesItsLevelAndNoMore(t *testing.T) {
	buf := fresh(t)
	Warnf("Could not read %s: %v", "the settings", "timeout")
	line := regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d WARN  Could not read the settings: timeout\n$`)
	if !line.MatchString(buf.String()) {
		t.Fatalf("the line written: %q", buf.String())
	}
	got := Since(0, 0)
	if len(got.Entries) != 1 || got.Entries[0].Level != "warn" || got.Entries[0].Message != "Could not read the settings: timeout" || got.Entries[0].Seq != 1 {
		t.Fatalf("the line kept: %+v", got.Entries)
	}
}

func TestBelowTheLevelNothingIsWrittenNorKept(t *testing.T) {
	buf := fresh(t)
	Debugf("a read")
	if buf.Len() != 0 || len(Since(0, 0).Entries) != 0 {
		t.Fatalf("a debug line at info: %q", buf.String())
	}
	if err := SetLevel("debug"); err != nil {
		t.Fatal(err)
	}
	Debugf("a read")
	if err := SetLevel("error"); err != nil {
		t.Fatal(err)
	}
	Warnf("left out")
	Errorf("kept")
	got := Since(0, 0)
	if len(got.Entries) != 2 || got.Entries[0].Level != "debug" || got.Entries[1].Message != "kept" || got.Level != "error" {
		t.Fatalf("kept: %+v at %s", got.Entries, got.Level)
	}
}

func TestAWordThatIsNoLevelChangesNothing(t *testing.T) {
	fresh(t)
	if err := SetLevel("verbose"); err == nil || !strings.Contains(err.Error(), "debug, info, warn, error") {
		t.Fatalf("verbose taken: %v", err)
	}
	if Level() != "info" {
		t.Fatalf("the level moved to %s", Level())
	}
	for word, want := range map[string]string{"": "info", "WARNING": "warn", " Debug ": "debug"} {
		if err := SetLevel(word); err != nil || Level() != want {
			t.Fatalf("%q gave %s, %v", word, Level(), err)
		}
	}
}

func TestTheMemoryKeepsTheNewestAndSaysWhatItHolds(t *testing.T) {
	fresh(t)
	for i := 0; i < Capacity+10; i++ {
		Infof("line %d", i)
	}
	got := Since(0, 0)
	if len(got.Entries) != Capacity || got.First != 11 || got.Last != Capacity+10 {
		t.Fatalf("%d lines, from %d to %d", len(got.Entries), got.First, got.Last)
	}
	if got.Entries[0].Seq != 11 || got.Entries[0].Message != "line 10" || got.Entries[Capacity-1].Seq != Capacity+10 {
		t.Fatalf("out of order: %+v ... %+v", got.Entries[0], got.Entries[Capacity-1])
	}
	// A reader that follows asks for what came after its last line.
	next := Since(got.Last-3, 0)
	if len(next.Entries) != 3 || next.Entries[0].Seq != got.Last-2 {
		t.Fatalf("after %d: %+v", got.Last-3, next.Entries)
	}
	if after := Since(got.Last, 0); len(after.Entries) != 0 || after.Last != got.Last {
		t.Fatalf("after the last: %+v", after.Entries)
	}
	// One that fell behind gets what is still held, and First tells it so.
	if behind := Since(2, 0); len(behind.Entries) != Capacity || behind.First != 11 {
		t.Fatalf("behind: %d lines from %d", len(behind.Entries), behind.First)
	}
	// With a limit, the newest.
	if few := Since(0, 5); len(few.Entries) != 5 || few.Entries[4].Seq != got.Last {
		t.Fatalf("limited: %+v", few.Entries)
	}
	// A number from another backend's memory gets nothing, not a panic.
	if other := Since(got.Last+500, 0); len(other.Entries) != 0 {
		t.Fatalf("beyond the last: %+v", other.Entries)
	}
}

func TestConsoleLinesStayOutOfTheMemory(t *testing.T) {
	buf := fresh(t)
	if err := SetLevel("error"); err != nil {
		t.Fatal(err)
	}
	Consolef("      user: admin   password: %s", "s3cret")
	if !strings.Contains(buf.String(), "password: s3cret") {
		t.Fatalf("not written at the error level: %q", buf.String())
	}
	if got := Since(0, 0); len(got.Entries) != 0 {
		t.Fatalf("kept: %+v", got.Entries)
	}
}

func TestTheStandardLogAndSlogLandHereWithALevel(t *testing.T) {
	buf := fresh(t)
	log.Printf("http: superfluous response.WriteHeader call")
	slog.Info("throttled", "wait", "1.2s")
	slog.Debug("left out")
	got := Since(0, 0)
	if len(got.Entries) != 2 {
		t.Fatalf("kept: %+v", got.Entries)
	}
	if got.Entries[0].Level != "warn" || got.Entries[0].Message != "http: superfluous response.WriteHeader call" {
		t.Fatalf("the standard log's line: %+v", got.Entries[0])
	}
	if got.Entries[1].Level != "info" || got.Entries[1].Message != "throttled wait=1.2s" {
		t.Fatalf("slog's line: %+v", got.Entries[1])
	}
	if strings.Count(buf.String(), "WARN ") != 1 {
		t.Fatalf("written: %q", buf.String())
	}
}

func TestALongLineIsCutInMemoryOnly(t *testing.T) {
	buf := fresh(t)
	Infof("%s", strings.Repeat("x", maxKept+100))
	if got := Since(0, 0).Entries[0].Message; len(got) > maxKept+40 || !strings.HasSuffix(got, "(100 more bytes)") {
		t.Fatalf("kept %d bytes ending %q", len(got), got[len(got)-30:])
	}
	if buf.Len() < maxKept+100 {
		t.Fatalf("stderr got %d bytes", buf.Len())
	}
}
