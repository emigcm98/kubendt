package executor

import (
	"errors"
	"testing"
	"time"
)

const nginx502 = "<html>\n<head><title>502 Bad Gateway</title></head>\n<body>\n<center><h1>502 Bad Gateway</h1></center>\n</body>\n</html>\ncurl: (22) The requested URL returned error: 502"

func TestVyOSAPINotThere(t *testing.T) {
	exit22 := errors.New("command terminated with exit code 22")
	for name, c := range map[string]struct {
		out  string
		err  error
		want bool
	}{
		"nginx with no daemon behind it":   {nginx502, exit22, true},
		"nginx saying 503":                 {"curl: (22) The requested URL returned error: 503", exit22, true},
		"nobody on the port":               {"curl: (7) Failed to connect to 127.0.0.1 port 8443", errors.New("command terminated with exit code 7"), true},
		"the API refusing a commit":        {`{"success": false, "error": "Configuration path: [interfaces ethernet eth9] is not valid"}` + "\ncurl: (22) The requested URL returned error: 400", exit22, false},
		"a request that timed out":         {"curl: (28) Operation timed out after 25001 milliseconds", errors.New("command terminated with exit code 28"), false},
		"the connection cut half way":      {"curl: (56) Recv failure: Connection reset by peer", errors.New("command terminated with exit code 56"), false},
		"a 502 in the body of a good read": {nginx502, nil, false},
		// What the image's vyos_api says, which goes round nginx.
		"the wrapper, no guest on the port":    {"curl: (7) the guest does not answer on its port", errors.New("command terminated with exit code 7"), true},
		"the wrapper, the daemon gone unheard": {"curl: (52) Empty reply from server\nthe guest's API daemon went away with the request unanswered (502 Bad Gateway)", exit22, true},
		"the wrapper, the way lost half way":   {"vyos_api: the way to the guest was lost with the request sent, it may have been applied", errors.New("command terminated with exit code 255"), false},
	} {
		if got := vyosAPINotThere(c.out, c.err); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestRetryVyOSAPI(t *testing.T) {
	prevTries, prevPause := vyosAPIRetries, vyosAPIRetryPause
	t.Cleanup(func() { vyosAPIRetries, vyosAPIRetryPause = prevTries, prevPause })
	vyosAPIRetries, vyosAPIRetryPause = 3, time.Millisecond
	exit22 := errors.New("command terminated with exit code 22")

	// The daemon comes back on the third request.
	calls := 0
	out, err := retryVyOSAPI("vyos_api_apply", "r-0", "lab", func() (string, error) {
		calls++
		if calls < 3 {
			return nginx502, exit22
		}
		return `{"success": true}`, nil
	})
	if err != nil || out != `{"success": true}` || calls != 3 {
		t.Errorf("back on the third: %q %v after %d calls", out, err, calls)
	}

	// It never comes back: the first request and the retries, then the error.
	calls = 0
	_, err = retryVyOSAPI("vyos_api_apply", "r-0", "lab", func() (string, error) { calls++; return nginx502, exit22 })
	if err == nil || calls != 4 {
		t.Errorf("never back: %v after %d calls", err, calls)
	}

	// What the API itself refuses is not sent again.
	calls = 0
	_, err = retryVyOSAPI("vyos_api_apply", "r-0", "lab", func() (string, error) {
		calls++
		return `{"success": false, "error": "not valid"}`, exit22
	})
	if err == nil || calls != 1 {
		t.Errorf("a refused commit: %v after %d calls", err, calls)
	}
}
