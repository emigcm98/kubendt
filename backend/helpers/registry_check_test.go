package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	drivers_base "kubendt/drivers"
	"kubendt/types"
)

// aRegistry answers as one does, with basic auth or with a token service, and
// has these tags. It lists two at a time, and tells how often it was asked.
func aRegistry(t *testing.T, bearer bool, has map[string][]string) (string, *atomic.Int32) {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	asked := &atomic.Int32{}
	signed := func(r *http.Request) bool {
		u, p, ok := r.BasicAuth()
		return ok && u == "u" && p == "p"
	}
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if !signed(r) || strings.Contains(r.URL.Query().Get("scope"), "forbidden") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprintf(w, `{"token":"for %s of %s"}`, r.URL.Query().Get("scope"), r.URL.Query().Get("service"))
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		repo, version, isManifest := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
		repo, _, isList := strings.Cut(repo, "/tags/list")
		ok := signed(r)
		if bearer {
			scope := ""
			if isManifest || isList {
				scope = "repository:" + repo + ":pull"
			}
			ok = r.Header.Get("Authorization") == "Bearer for "+scope+" of reg"
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="reg"`, srv.URL))
		} else {
			w.Header().Set("WWW-Authenticate", `Basic realm="reg"`)
		}
		tags := has[repo]
		switch {
		case !ok:
			w.WriteHeader(http.StatusUnauthorized)
		case isManifest && (!slices.Contains(tags, version) || !strings.Contains(r.Header.Get("Accept"), "oci.image.index")), isList && tags == nil:
			w.WriteHeader(http.StatusNotFound)
		case isList:
			from := slices.Index(tags, r.URL.Query().Get("last")) + 1
			to := min(from+2, len(tags))
			if to < len(tags) {
				w.Header().Set("Link", fmt.Sprintf(`</v2/%s/tags/list?last=%s&n=2>; rel="next"`, repo, tags[to-1]))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": tags[from:to]})
		}
	})
	return strings.TrimPrefix(srv.URL, "http://"), asked
}

func said(images []types.RegistryImage) (out []string) {
	for _, i := range images {
		out = append(out, i.Image[strings.LastIndex(i.Image, "/")+1:]+" "+i.State)
	}
	return out
}

func TestAskRegistry(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	has := map[string][]string{
		"net/xrd-router":  {"9", "10", "sha256-" + strings.Repeat("a", 64) + ".sig", "24.4.2-4", "latest"},
		"net/exos-switch": {"30", "31"},
		"net/probe":       {"1.9", "1.10"},
		"net/other":       {"1"},
	}
	for _, bearer := range []bool{false, true} {
		at, _ := aRegistry(t, bearer, has)
		r := Registry{Address: at + "/net", Username: "u", Password: "p", Images: []string{at + "/net/probe", at + "/net/exos-switch:31", at + "/net/other:2", at + "/net/forbidden"}}
		got := AskRegistry(context.Background(), r)
		// A name a driver knows is found unasked, one written with its tag is that
		// tag alone, and the one nobody names is not shown.
		want := []string{"exos-switch:31 found", "xrd-router:24.4.2-4 found", "xrd-router:latest found", "xrd-router:10 found", "xrd-router:9 found",
			"forbidden missing", "other:2 missing", "probe:1.10 found", "probe:1.9 found"}
		if got.State != RegistryOK || !slices.Equal(said(got.Images), want) {
			t.Errorf("bearer %v: %s %v, want %v", bearer, got.State, said(got.Images), want)
		}
		r.Password = "wrong"
		got = AskRegistry(context.Background(), r)
		if got.State != RegistryRefused || len(got.Images) != 4 || got.Images[0].State != ImageUnknown || strings.Contains(got.Detail, "wrong") {
			t.Errorf("bearer %v, a wrong password: %+v", bearer, got)
		}
	}
}

func TestAskRegistryThatIsNone(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	at := strings.TrimPrefix(gone.URL, "http://")
	if got := AskRegistry(context.Background(), Registry{Address: at, Username: "u", Password: "p"}); got.State != RegistryUnreachable || got.Detail == "" || got.Images == nil {
		t.Errorf("a web server: %+v", got)
	}
	gone.Close()
	if got := AskRegistry(context.Background(), Registry{Address: at, Username: "u", Password: "secret-word", Images: []string{at + "/x:1"}}); got.State != RegistryUnreachable || !slices.Equal(said(got.Images), []string{"x:1 unknown"}) || strings.Contains(got.Detail, "secret-word") {
		t.Errorf("nobody there: %+v", got)
	}
}

// Not even its drivers' names are looked for on a host that is everybody's.
func TestWhatARegistryIsAskedFor(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	known := imagesOfDrivers()
	if _, names := (Registry{Address: "ghcr.io"}).toRead(known); len(names) != 0 {
		t.Errorf("a whole public host: %v", names)
	}
	_, names := Registry{Address: "ghcr.io/acme", Images: []string{"ghcr.io/acme/xrd-router:9", "ghcr.io/acme/vyos-router"}}.toRead(known)
	if _, there := names["ghcr.io/acme/xrd-router"]; there || !names["ghcr.io/acme/vyos-router"] || names["ghcr.io/acme/exos-switch"] {
		t.Errorf("a path of one: %v", names)
	}
	if _, there := names["ghcr.io/acme/exos-switch"]; !there {
		t.Errorf("a driver's name is not looked for: %v", names)
	}
}

func TestAnAnswerIsKept(t *testing.T) {
	at, asked := aRegistry(t, false, map[string][]string{"probe": {"1"}})
	r := Registry{Name: "kept", Address: at, Username: "u", Password: "p", Images: []string{at + "/probe"}}
	t.Cleanup(func() { registryReadings.Delete("kept") })
	asks := func(r Registry, fresh bool, state string) bool {
		t.Helper()
		before := asked.Load()
		if got := ReadRegistry(r, fresh); got.State != state {
			t.Fatalf("%s, want %s", got.State, state)
		}
		return asked.Load() != before
	}
	if !asks(r, false, RegistryOK) || asks(r, false, RegistryOK) || !asks(r, true, RegistryOK) {
		t.Error("asked once, and again when told to")
	}
	r.Password = "wrong"
	if !asks(r, false, RegistryRefused) || asks(r, false, RegistryRefused) {
		t.Error("a changed credential is tried, once")
	}
	v, _ := registryReadings.Load("kept")
	if left := time.Until(v.(*registryReading).until); left < 10*time.Minute {
		t.Errorf("a refused one is tried again in %s", left)
	}
}

func TestTheNextPageStaysInTheRegistry(t *testing.T) {
	a := registryAsk{base: "https://reg.example.org"}
	from, _ := url.Parse("https://reg.example.org/v2/x/tags/list?n=1000")
	for link, want := range map[string]string{
		`</v2/x/tags/list?last=b&n=2>; rel="next"`:                 "https://reg.example.org/v2/x/tags/list?last=b&n=2",
		`<https://reg.example.org/v2/x/tags/list?last=b>;rel=next`: "https://reg.example.org/v2/x/tags/list?last=b",
		`<https://elsewhere.example.org/v2/x>; rel="next"`:         "",
		`</other>; rel="next"`:                                     "",
		"":                                                         "",
	} {
		if got := a.after(&http.Response{Header: http.Header{"Link": {link}}, Request: &http.Request{URL: from}}); got != want {
			t.Errorf("%s: %q, want %q", link, got, want)
		}
	}
}

func TestTagsReadAsVersions(t *testing.T) {
	tags := []string{"1.10", "latest", "1.9", "1.9.1", "24.4.2-4", "dev", "1.09", "2"}
	slices.SortStableFunc(tags, compareTags)
	if want := []string{"1.9", "1.09", "1.9.1", "1.10", "2", "24.4.2-4", "dev", "latest"}; !slices.Equal(tags, want) {
		t.Errorf("%v, want %v", tags, want)
	}
}

func TestWhereARegistryAnswers(t *testing.T) {
	for address, want := range map[string]string{"docker.io/acme": "https://registry-1.docker.io", "reg.example.org:5000/a": "https://reg.example.org:5000", "localhost:15500/a": "http://localhost:15500", "127.0.0.1:5000": "http://127.0.0.1:5000"} {
		if got := registryBase(address); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

// A credential is not sent in the clear to wherever a registry points.
func TestATokenServiceWithoutHTTPS(t *testing.T) {
	a := registryAsk{ctx: context.Background(), base: "https://reg.example.org"}
	if _, err := a.signer(`Bearer realm="http://elsewhere.example.org/token",service="x"`, ""); err == nil {
		t.Error("the credential would go in the clear")
	}
	if _, err := a.signer(`Bearer service="x"`, ""); err == nil {
		t.Error("no realm")
	}
}
