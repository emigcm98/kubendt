package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
)

func TestAnImageIsReadFromWhatIsPasted(t *testing.T) {
	for given, want := range map[string]string{
		"nginx":                                                             "nginx",
		" quay.io/frrouting/frr:10.7.1 ":                                    "quay.io/frrouting/frr:10.7.1",
		"docker pull nginx:1.29":                                            "nginx:1.29",
		"https://hub.docker.com/_/nginx":                                    "nginx",
		"https://hub.docker.com/_/nginx/tags?name=1.29":                     "nginx",
		"https://hub.docker.com/r/frrouting/frr/tags":                       "frrouting/frr",
		"https://quay.io/repository/frrouting/frr?tab=tags&tag=10.7.1":      "quay.io/frrouting/frr:10.7.1",
		"https://github.com/astral-sh/uv/pkgs/container/uv":                 "ghcr.io/astral-sh/uv",
		"https://github.com/orgs/astral-sh/packages/container/package/uv":   "ghcr.io/astral-sh/uv",
		"https://mcr.microsoft.com/en-us/artifact/mar/dotnet/runtime/about": "mcr.microsoft.com/dotnet/runtime",
		"https://mcr.microsoft.com/artifact/mar/dotnet/runtime/about":       "mcr.microsoft.com/dotnet/runtime",
		"https://gallery.ecr.aws/docker/library/nginx":                      "public.ecr.aws/docker/library/nginx",
		"https://ghcr.io/astral-sh/uv:0.9":                                  "ghcr.io/astral-sh/uv:0.9",
		"localhost/vyos-router:dev":                                         "localhost/vyos-router:dev",
		"nginx@sha256:" + strings.Repeat("a", 64):                           "nginx@sha256:" + strings.Repeat("a", 64),
		"":           "",
		"two words":  "",
		"nginx:":     "",
		"a//b":       "",
		"ngi$nx:1.0": "",
	} {
		got, err := readImage(given)
		if got != want || (want == "") != errors.Is(err, ErrNoImage) {
			t.Errorf("%q: %q, %v, want %q", given, got, err, want)
		}
	}
	if _, err := readImage("Nginx:1.29"); err == nil || !strings.Contains(err.Error(), "lowercase") {
		t.Errorf("an upper case name: %v", err)
	}
}

func TestTheNewestVersionsFirst(t *testing.T) {
	got := newestVersions([]string{"1.9", "1.29-alpine", "latest", "1.29", "v2.0", "1.30-perl"})
	if want := []string{"v2.0", "1.29", "1.9", "latest", "1.30-perl", "1.29-alpine"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// aPublicRegistry gives a token to whoever asks with no credential, and has
// these tags of one image.
func aPublicRegistry(t *testing.T, repo string, tags ...string) string {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"token":"any"}`)
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer any" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="reg"`, srv.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		at := strings.TrimPrefix(r.URL.Path, "/v2/"+repo)
		if at == "/tags/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{"tags": tags})
		} else if !slices.Contains(tags, strings.TrimPrefix(at, "/manifests/")) || r.Method != http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
		}
	})
	host := strings.TrimPrefix(srv.URL, "http://")
	publicPages[host] = func(repo string) string { return "https://pages.example/" + repo }
	t.Cleanup(func() { delete(publicPages, host) })
	return host
}

func TestLookUpImage(t *testing.T) {
	public := aPublicRegistry(t, "acme/tool", "1.9", "1.10", "latest")
	private, _ := aRegistry(t, true, map[string][]string{"net/xrd-router": {"24.4.2-4"}, "net/probe": {"1"}})
	registryCluster(t, []Registry{
		{Name: "campus", Address: private + "/net", Username: "u", Password: "p", Users: []string{"alice"}},
		{Name: "shut", Address: private + "/shut", Username: "u", Password: "wrong", Everyone: true},
	})
	for _, c := range []struct{ namespace, image, state, registry, page string }{
		{"alices", public + "/acme/tool:1.10", ImageFound, "", "https://pages.example/acme/tool"},
		{"alices", public + "/acme/tool:7", ImageMissing, "", "https://pages.example/acme/tool"},
		{"alices", private + "/net/xrd-router:24.4.2-4", ImageFound, "campus", ""},
		{"alices", private + "/net/xrd-router:1", ImageMissing, "campus", ""},
		{"alices", private + "/shut/x:1", ImageUnknown, "shut", ""},
		{"bobs", private + "/net/probe:1", ImageRefused, "campus", ""},
		{"alices", "localhost/vyos-router:dev", ImageOnWorkers, "", ""},
		// The backend asks no host an editor makes it ask.
		{"alices", "10.0.0.1:8080/acme/tool:1", ImageUnknown, "", ""},
	} {
		got, err := LookUpImage(context.Background(), c.namespace, c.image)
		if err != nil || got.State != c.state || got.Registry != c.registry || got.Page != c.page || (got.State == ImageUnknown) != (got.Detail != "") {
			t.Errorf("%s: %+v, %v", c.image, got, err)
		}
	}
	got, err := LookUpImage(context.Background(), "alices", public+"/acme/tool")
	if err != nil || got.State != ImageFound || !slices.Equal(got.Versions, []string{"1.10", "1.9", "latest"}) {
		t.Errorf("with no version: %+v, %v", got, err)
	}
	got, _ = LookUpImage(context.Background(), "alices", public+"/acme/tool:7")
	if !slices.Equal(got.Versions, []string{"1.10", "1.9", "latest"}) {
		t.Errorf("a version it does not have offers no other: %+v", got)
	}
	got, _ = LookUpImage(context.Background(), "alices", private+"/net/xrd-router:24.4.2-4")
	if !slices.Equal(got.Drivers, []string{"XRDRouterDriver"}) {
		t.Errorf("the drivers of a known one: %+v", got)
	}
	// Whose software it is goes with it in a registry too, and no worker is asked.
	if !strings.Contains(got.Terms, "Cisco's software") || got.Built != "deploy/custom_images/xrd" || got.Workers != nil {
		t.Errorf("what its driver says of it: %+v", got)
	}

	// One built on site is where the workers say, and says nothing with no cluster to ask.
	got, _ = LookUpImage(context.Background(), "alices", "localhost/vyos-router:dev")
	if got.Workers != nil || got.Built != "deploy/custom_images/vyos" || got.Terms != "" {
		t.Errorf("with nobody to ask: %+v", got)
	}
	prev := clusterNodes
	clusterNodes = func(context.Context) ([]v1.Node, error) {
		return []v1.Node{holding("w1", "localhost/vyos-router:dev"), holding("w2")}, nil
	}
	forgetWorkers()
	t.Cleanup(func() { clusterNodes = prev; forgetWorkers() })
	got, _ = LookUpImage(context.Background(), "alices", "localhost/vyos-router:dev")
	if got.State != ImageOnWorkers || got.Workers == nil || !slices.Equal(got.Workers.Have, []string{"w1"}) || !slices.Equal(got.Workers.Lack, []string{"w2"}) {
		t.Errorf("on one of two workers: %+v %+v", got, got.Workers)
	}
	got, _ = LookUpImage(context.Background(), "alices", "localhost/mine:2")
	if got.Workers == nil || len(got.Workers.Have) != 0 || len(got.Workers.Lack) != 2 || got.Built != "" {
		t.Errorf("somebody's own on none: %+v %+v", got, got.Workers)
	}
	if _, err := LookUpImage(context.Background(), "alices", "no image"); !errors.Is(err, ErrNoImage) {
		t.Errorf("no image: %v", err)
	}
}
