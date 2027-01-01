package helpers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"kubendt/types"
)

// What an image somebody wrote may be, besides found, missing and unknown.
const (
	ImageOnWorkers = "workers"
	ImageRefused   = "refused"
)

// ErrNoImage is what names no image.
var ErrNoImage = errors.New("not an image")

// publicPages are the registries asked about an image with no credential, and
// the page each has of one. No other is asked: the host is whatever an editor
// writes, and the backend may reach some that they do not.
var publicPages = map[string]func(repo string) string{
	"docker.io": func(repo string) string {
		if official, ok := strings.CutPrefix(repo, "library/"); ok {
			return "https://hub.docker.com/_/" + official
		}
		return "https://hub.docker.com/r/" + repo
	},
	"quay.io":           func(repo string) string { return "https://quay.io/repository/" + repo },
	"ghcr.io":           func(repo string) string { return "https://ghcr.io/" + repo },
	"gcr.io":            func(repo string) string { return "https://gcr.io/" + repo },
	"mcr.microsoft.com": func(repo string) string { return "https://mcr.microsoft.com/artifact/mar/" + repo },
	"public.ecr.aws":    func(repo string) string { return "https://gallery.ecr.aws/" + repo },
	"registry.k8s.io":   func(string) string { return "" },
}

// pageOfImage reads an image off the address of its page.
var pageOfImage = []struct {
	page *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`^hub\.docker\.com/_/([^/]+)`), "$1"},
	{regexp.MustCompile(`^hub\.docker\.com/(?:r|repository/docker)/([^/]+/[^/]+)`), "$1"},
	{regexp.MustCompile(`^quay\.io/repository/([^/]+/[^/]+)`), "quay.io/$1"},
	{regexp.MustCompile(`^github\.com/([^/]+)/[^/]+/pkgs/container/([^/]+)`), "ghcr.io/$1/$2"},
	{regexp.MustCompile(`^github\.com/(?:orgs|users|-)/([^/]+)/packages/container/(?:package/)?([^/]+)`), "ghcr.io/$1/$2"},
	{regexp.MustCompile(`^mcr\.microsoft\.com/(?:[a-z-]+/)?artifact/mar/(.+?)(?:/(?:about|tags))?$`), "mcr.microsoft.com/$1"},
	{regexp.MustCompile(`^gallery\.ecr\.aws/([^/]+/.+)$`), "public.ecr.aws/$1"},
}

// readImage is the image in what somebody wrote or pasted: its name, a line that
// pulls it or the address of its page.
func readImage(given string) (string, error) {
	image := strings.TrimSpace(given)
	for _, pull := range []string{"docker pull ", "podman pull "} {
		image = strings.TrimSpace(strings.TrimPrefix(image, pull))
	}
	if _, rest, ok := strings.Cut(image, "://"); ok {
		u, err := url.Parse(image)
		if err != nil {
			return "", fmt.Errorf("%w: %q", ErrNoImage, given)
		}
		image = strings.TrimSuffix(rest, "/")
		at := u.Host + strings.TrimSuffix(u.Path, "/")
		for _, p := range pageOfImage {
			if m := p.page.FindStringSubmatchIndex(at); m != nil {
				image = string(p.page.ExpandString(nil, p.name, at, m))
				if tag := u.Query().Get("tag"); tag != "" {
					image += ":" + tag
				}
				break
			}
		}
	}
	name, version := imageRef(image)
	host, repo, _ := strings.Cut(name, "/")
	if image == "" || !registryHost.MatchString(host) || !imageVersion.MatchString(version) {
		return "", fmt.Errorf("%w: %q", ErrNoImage, given)
	}
	for _, part := range strings.Split(repo, "/") {
		if !registryPath.MatchString(part) {
			if registryPath.MatchString(strings.ToLower(part)) {
				return "", fmt.Errorf("%w: %q, its name is in lowercase", ErrNoImage, given)
			}
			return "", fmt.Errorf("%w: %q", ErrNoImage, given)
		}
	}
	return image, nil
}

var plainVersion = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+)*$`)

// newestVersions is the tags worth offering, the plain versions first.
func newestVersions(tags []string) []string {
	out := slices.Clone(tags)
	slices.SortFunc(out, func(a, b string) int {
		if pa, pb := plainVersion.MatchString(a), plainVersion.MatchString(b); pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		return compareTags(b, a)
	})
	return out[:min(len(out), 40)]
}

// LookUpImage says what an image is and whether its registry has it. It is only
// asked whether it is there, since reading it counts as a pull on Docker Hub.
func LookUpImage(ctx context.Context, namespace, given string) (types.ImageLookup, error) {
	image, err := readImage(given)
	if err != nil {
		return types.ImageLookup{}, err
	}
	name, version := imageRef(image)
	host, repo, _ := strings.Cut(name, "/")
	cover := coverImage(imagesOfDrivers(), image)
	out := types.ImageLookup{Image: image, Host: host, State: ImageUnknown, Versions: []string{}, Drivers: cover.Drivers, Tried: cover.Tried}
	// What its driver says of it goes with it wherever it is pulled from.
	for _, driver := range cover.Drivers {
		if source := imageSourceOf(driver); source != nil {
			out.Built, out.Terms = source.Built, source.Terms
			break
		}
	}
	if siteBuilt(name) {
		out.State = ImageOnWorkers
		if have, lack, ok := WorkersWith(ctx, image, nil); ok {
			out.Workers = &types.ImageWorkers{Have: have, Lack: lack}
		}
		return out, nil
	}
	registries, err := readRegistries()
	if err != nil {
		return out, err
	}
	ask := registryAsk{base: registryBase(host)}
	page, public := publicPages[host]
	if r := registryFor(image, registries); r != nil {
		access, err := ReadNamespaceAccess(namespace)
		if err != nil {
			return out, err
		}
		out.Registry = r.Name
		if !r.mayUse(access) {
			out.State = ImageRefused
			return out, nil
		}
		// A refused credential is not tried again for a while, a registry may ban
		// who insists.
		if said := ReadRegistry(*r, false); said.State != RegistryOK {
			out.Detail = said.Detail
			return out, nil
		}
		ask.registry = *r
	} else if !public {
		out.Detail = host + " is not a registry KubeNDT asks"
		return out, nil
	} else {
		out.Page = page(repo)
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ask.ctx = ctx
	if _, err := ask.knock(); err != nil {
		out.Detail = host + " did not answer"
		return out, nil
	}
	offer := func() {
		tags, _ := ask.tags(name)
		out.Versions = newestVersions(tags)
	}
	var wg sync.WaitGroup
	versioned := strings.HasSuffix(image, version)
	if !versioned {
		wg.Go(offer)
	}
	state := ask.image(image)
	wg.Wait()
	switch out.State = state; state {
	case ImageUnknown:
		out.Detail = host + " did not answer"
	case ImageMissing:
		// Maybe only that version is.
		if versioned {
			offer()
		}
	}
	return out, nil
}
