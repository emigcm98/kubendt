package handlers

import (
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"kubendt/applog"
	"kubendt/settings"

	"github.com/gin-gonic/gin"
)

func init() {
	settings.Register(settings.Setting{
		Key: applog.LevelEnv, Group: settings.GroupBackend, Label: "Log level",
		Default: "info", Options: applog.Levels,
		Hint: "The backend logs from this level up. A request that only reads is debug.",
		Check: func(v string) error {
			_, err := applog.ParseLevel(v)
			return err
		},
	})
}

// followLogLevel puts the log at the level the settings give. The logger
// cannot ask them itself, since they log too.
func followLogLevel() {
	_ = applog.SetLevel(settings.Value(applog.LevelEnv))
}

// unloggedPaths are asked for all the time by probes, and by the Logs tab
// while it follows, which would fill the log with its own reads.
var unloggedPaths = map[string]bool{"/healthz": true, "/readyz": true, "/backend/logs": true}

// RequestLog writes a line per request once it is answered: debug for a
// read, info for what changes something, error for a 5xx. The path alone,
// never the query.
func RequestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if unloggedPaths[path] {
			c.Next()
			return
		}
		followLogLevel()
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		line := applog.Debugf
		switch {
		case status >= http.StatusInternalServerError:
			line = applog.Errorf
		case c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions:
			line = applog.Infof
		}
		line("%s %s %d in %s", c.Request.Method, path, status, time.Since(start).Round(time.Millisecond))
	}
}

// Recover answers 500 to a handler that panics and logs where it did.
func Recover() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, err any) {
		applog.Errorf("Panic serving %s %s: %v\n%s", c.Request.Method, c.Request.URL.Path, err, debug.Stack())
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}

// GET /backend/logs -> the backend's log as kept in memory since it started,
// or what came after the line numbered ?after=.
func GetBackendLogs(c *gin.Context) {
	var after uint64
	var limit int
	var err error
	if v := c.Query("after"); v != "" {
		if after, err = strconv.ParseUint(v, 10, 64); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "after is the number of a line"})
			return
		}
	}
	if v := c.Query("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit is a number of lines, 1 or more"})
			return
		}
	}
	// This route is not logged, so it follows the level itself: the level it
	// reports is the one in force, whichever backend it was changed on.
	followLogLevel()
	c.JSON(http.StatusOK, applog.Since(after, limit))
}
