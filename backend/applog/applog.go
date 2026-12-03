// Package applog is the backend's log: one line per event with its level,
// written to stderr and kept in memory for the portal's Logs tab. It imports
// nothing of KubeNDT, so every package may log from its first line.
package applog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

// LevelEnv names the level below which nothing is logged.
const LevelEnv = "KUBENDT_LOG_LEVEL"

// Levels are the words a level is set and shown by, lowest first.
var Levels = []string{"debug", "info", "warn", "error"}

// Capacity is how many lines the memory keeps, the oldest going first.
const Capacity = 5000

// A line longer than this is cut in memory, never on stderr.
const maxKept = 4096

// Entry is one line as the Logs tab reads it.
type Entry struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Level   string    `json:"level" enums:"debug,info,warn,error"`
	Message string    `json:"message"`
}

var (
	level slog.LevelVar

	mu      sync.Mutex
	out     io.Writer = os.Stderr
	kept              = make([]Entry, 0, 256)
	head    int       // where the oldest sits once the memory is full
	lastSeq uint64

	started  = time.Now()
	instance = newInstance()
)

func newInstance() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func init() {
	// The standard log and slog write here too, so a dependency's line has a
	// level and a place in the memory like any other.
	slog.SetDefault(slog.New(handler{}))
	slog.SetLogLoggerLevel(slog.LevelWarn)
	if err := SetLevel(os.Getenv(LevelEnv)); err != nil {
		Warnf("%s: %v, logging at info", LevelEnv, err)
	}
}

// ParseLevel reads a level's word, the empty one being info.
func ParseLevel(word string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("%q is not one of %s", word, strings.Join(Levels, ", "))
}

// SetLevel changes the level at once. A word that is no level changes nothing.
func SetLevel(word string) error {
	l, err := ParseLevel(word)
	if err != nil {
		return err
	}
	level.Set(l)
	return nil
}

// Level is the level in force.
func Level() string { return levelWord(level.Level()) }

func levelWord(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return "debug"
	case l < slog.LevelWarn:
		return "info"
	case l < slog.LevelError:
		return "warn"
	}
	return "error"
}

func Debugf(format string, args ...any) { logf(slog.LevelDebug, format, args...) }
func Infof(format string, args ...any)  { logf(slog.LevelInfo, format, args...) }
func Warnf(format string, args ...any)  { logf(slog.LevelWarn, format, args...) }
func Errorf(format string, args ...any) { logf(slog.LevelError, format, args...) }

// Fatalf logs an error and ends the process.
func Fatalf(format string, args ...any) {
	logf(slog.LevelError, format, args...)
	os.Exit(1)
}

// Consolef writes to stderr alone, whatever the level, and keeps nothing in
// memory: for the one thing the portal must not show, a generated password.
func Consolef(format string, args ...any) {
	emit(time.Now(), slog.LevelInfo, fmt.Sprintf(format, args...), false)
}

func logf(l slog.Level, format string, args ...any) {
	if l < level.Level() {
		return
	}
	emit(time.Now(), l, fmt.Sprintf(format, args...), true)
}

func emit(at time.Time, l slog.Level, msg string, keep bool) {
	msg = strings.TrimRight(msg, "\n")
	word := levelWord(l)
	mu.Lock()
	defer mu.Unlock()
	_, _ = fmt.Fprintf(out, "%s %-5s %s\n", at.Format("2006/01/02 15:04:05"), strings.ToUpper(word), msg)
	if !keep {
		return
	}
	if len(msg) > maxKept {
		msg = fmt.Sprintf("%s... (%d more bytes)", msg[:maxKept], len(msg)-maxKept)
	}
	lastSeq++
	e := Entry{Seq: lastSeq, Time: at, Level: word, Message: msg}
	if len(kept) < Capacity {
		kept = append(kept, e)
		return
	}
	kept[head] = e
	head = (head + 1) % Capacity
}

// Snapshot is what the memory holds after a line, with what tells a reader
// whether it missed any.
type Snapshot struct {
	// Instance changes when the backend restarts, Started says when.
	Instance string    `json:"instance"`
	Started  time.Time `json:"started"`
	Level    string    `json:"level" enums:"debug,info,warn,error"`
	Capacity int       `json:"capacity"`
	// First and Last are the oldest and newest lines held, 0 when none.
	First   uint64  `json:"first"`
	Last    uint64  `json:"last"`
	Entries []Entry `json:"entries"`
}

// Since gives the lines after the one numbered after, the newest limit of
// them when there are more.
func Since(after uint64, limit int) Snapshot {
	if limit <= 0 || limit > Capacity {
		limit = Capacity
	}
	mu.Lock()
	defer mu.Unlock()
	s := Snapshot{Instance: instance, Started: started, Level: Level(), Capacity: Capacity, Last: lastSeq, Entries: []Entry{}}
	n := len(kept)
	if n == 0 {
		return s
	}
	s.First = lastSeq - uint64(n) + 1
	from := uint64(0)
	if after >= s.First {
		from = after - s.First + 1
	}
	if from >= uint64(n) {
		return s
	}
	if count := uint64(n) - from; count > uint64(limit) {
		from = uint64(n) - uint64(limit)
	}
	s.Entries = make([]Entry, 0, uint64(n)-from)
	for i := from; i < uint64(n); i++ {
		s.Entries = append(s.Entries, kept[(head+int(i))%n])
	}
	return s
}

// handler takes what reaches slog or the standard log.
type handler struct{ attrs string }

func (h handler) Enabled(_ context.Context, l slog.Level) bool { return l >= level.Level() }

func (h handler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	b.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		return true
	})
	at := r.Time
	if at.IsZero() {
		at = time.Now()
	}
	emit(at, r.Level, b.String(), true)
	return nil
}

func (h handler) WithAttrs(as []slog.Attr) slog.Handler {
	var b strings.Builder
	b.WriteString(h.attrs)
	for _, a := range as {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
	}
	return handler{attrs: b.String()}
}

func (h handler) WithGroup(string) slog.Handler { return h }
