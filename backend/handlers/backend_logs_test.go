package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/applog"
	"kubendt/settings"

	"github.com/gin-gonic/gin"
)

// atLevel sets the log's level for a test and gives what was logged since.
func atLevel(t *testing.T, word string) func() []applog.Entry {
	t.Helper()
	prev := applog.Level()
	if err := applog.SetLevel(word); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = applog.SetLevel(prev) })
	from := applog.Since(0, 1).Last
	return func() []applog.Entry { return applog.Since(from, 0).Entries }
}

func logRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestLog(), Recover())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/backend/logs", GetBackendLogs)
	r.GET("/pods/:namespace", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{}) })
	r.POST("/network/configure/:namespace", func(c *gin.Context) { c.JSON(http.StatusBadRequest, gin.H{}) })
	r.GET("/broken", func(c *gin.Context) { c.JSON(http.StatusInternalServerError, gin.H{}) })
	r.GET("/panics", func(c *gin.Context) { panic("nil map") })
	return r
}

func TestARequestIsLoggedByWhatItDoes(t *testing.T) {
	// The level follows the settings on every request, here the environment's.
	t.Setenv(applog.LevelEnv, "debug")
	since := atLevel(t, "debug")
	r := logRouter()
	for _, req := range [][2]string{
		{"GET", "/healthz"},
		{"GET", "/backend/logs?after=3"},
		{"GET", "/pods/lab?intf=eth1&token=abc"},
		{"POST", "/network/configure/lab"},
		{"GET", "/broken"},
	} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(req[0], req[1], strings.NewReader("{}")))
	}
	got := since()
	if len(got) != 3 {
		t.Fatalf("lines: %+v", got)
	}
	want := []struct{ level, starts string }{
		{"debug", "GET /pods/lab 200 in "},
		{"info", "POST /network/configure/lab 400 in "},
		{"error", "GET /broken 500 in "},
	}
	for i, w := range want {
		if got[i].Level != w.level || !strings.HasPrefix(got[i].Message, w.starts) {
			t.Errorf("line %d: %s %q, wanted %s %q", i, got[i].Level, got[i].Message, w.level, w.starts)
		}
	}
}

func TestAPanicIsAnsweredAndLoggedWithItsPlace(t *testing.T) {
	t.Setenv(applog.LevelEnv, "info")
	since := atLevel(t, "info")
	w := httptest.NewRecorder()
	logRouter().ServeHTTP(w, httptest.NewRequest("GET", "/panics", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("answered %d", w.Code)
	}
	got := since()
	if len(got) != 2 || got[0].Level != "error" || !strings.HasPrefix(got[0].Message, "Panic serving GET /panics: nil map\n") || !strings.Contains(got[0].Message, "backend_logs_test.go") {
		t.Fatalf("lines: %+v", got)
	}
	if got[1].Level != "error" || !strings.HasPrefix(got[1].Message, "GET /panics 500 in ") {
		t.Fatalf("the request's line: %+v", got[1])
	}
}

func TestTheLogIsReadSinceALine(t *testing.T) {
	t.Setenv(applog.LevelEnv, "info")
	since := atLevel(t, "info")
	applog.Infof("one")
	applog.Warnf("two")
	applog.Debugf("below the level")
	first := since()[0].Seq
	r := logRouter()
	read := func(query string) (int, applog.Snapshot) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/backend/logs"+query, nil))
		var s applog.Snapshot
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		return w.Code, s
	}
	code, all := read("")
	if code != http.StatusOK || all.Level != "info" || all.Instance == "" || all.Started.IsZero() || all.Capacity != applog.Capacity || all.Last != first+1 {
		t.Fatalf("%d %+v", code, all)
	}
	code, next := read("?after=" + itoa(first))
	if code != http.StatusOK || len(next.Entries) != 1 || next.Entries[0].Message != "two" || next.Entries[0].Level != "warn" {
		t.Fatalf("after the first: %d %+v", code, next.Entries)
	}
	if _, one := read("?limit=1"); len(one.Entries) != 1 || one.Entries[0].Message != "two" {
		t.Fatalf("limit 1: %+v", one.Entries)
	}
	for _, bad := range []string{"?after=x", "?after=-1", "?limit=0", "?limit=many"} {
		if code, _ := read(bad); code != http.StatusBadRequest {
			t.Errorf("%s answered %d", bad, code)
		}
	}
}

func TestTheLevelIsASettingOfTheBackend(t *testing.T) {
	var found *settings.Entry
	for _, e := range settings.List() {
		if e.Key == applog.LevelEnv {
			e := e
			found = &e
		}
	}
	if found == nil || found.Group != settings.GroupBackend || found.Default != "info" || strings.Join(found.Options, ",") != "debug,info,warn,error" {
		t.Fatalf("the setting: %+v", found)
	}
	word := "verbose"
	if err := settings.Save(map[string]*string{applog.LevelEnv: &word}); err == nil || !strings.Contains(err.Error(), "not one of") {
		t.Fatalf("verbose saved: %v", err)
	}
	// A request puts the log at the level the settings give.
	t.Setenv(applog.LevelEnv, "warn")
	atLevel(t, "info")
	logRouter().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/pods/lab", nil))
	if applog.Level() != "warn" {
		t.Fatalf("the level stayed at %s", applog.Level())
	}
	// Reading the log is not logged, and still reports the level in force.
	t.Setenv(applog.LevelEnv, "error")
	w := httptest.NewRecorder()
	logRouter().ServeHTTP(w, httptest.NewRequest("GET", "/backend/logs?limit=1", nil))
	var s applog.Snapshot
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	if s.Level != "error" {
		t.Fatalf("the log read at %s", s.Level)
	}
}

func itoa(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
