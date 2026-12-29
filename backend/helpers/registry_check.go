package helpers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"kubendt/types"
)

// What a registry says of its credential, and of an image.
const (
	RegistryOK          = "ok"
	RegistryRefused     = "refused"
	RegistryUnreachable = "unreachable"
	ImageFound          = "found"
	ImageMissing        = "missing"
	ImageUnknown        = "unknown"
)

// One that drops what is sent to it is given up sooner than a slow one.
var registryClient = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
	Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second,
}}

var challengeField = regexp.MustCompile(`([a-zA-Z]+)="([^"]*)"`)

// manifestTypes is what an image may be kept as. A registry asked for less says
// that one it has is not there.
const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

// registryBase is where a registry's API answers. A local one speaks http, as
// the workers' containerd takes it to.
func registryBase(address string) string {
	host, _, _ := strings.Cut(address, "/")
	bare, _, _ := strings.Cut(host, ":")
	switch {
	case host == "docker.io":
		return "https://registry-1.docker.io"
	case bare == "localhost" || strings.HasPrefix(bare, "127."):
		return "http://" + host
	}
	return "https://" + host
}

var errRefused = errors.New("the registry does not take this username and password")

type registryAsk struct {
	ctx      context.Context
	registry Registry
	base     string
	// challenge is how the registry asked to be signed in to.
	challenge string
}

func (a registryAsk) do(method, target string, sign func(*http.Request)) (*http.Response, error) {
	req, err := http.NewRequestWithContext(a.ctx, method, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", manifestTypes)
	if sign != nil {
		sign(req)
	}
	res, err := registryClient.Do(req)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// basic signs with the credential. A public registry is asked without one.
func (a registryAsk) basic(req *http.Request) {
	if a.registry.Username != "" {
		req.SetBasicAuth(a.registry.Username, a.registry.Password)
	}
}

// signer answers how the registry wants its requests signed: with the
// credential itself, or with a token its own service gives for it. A scope
// names what the token is for.
func (a registryAsk) signer(challenge, scope string) (func(*http.Request), error) {
	kind, rest, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(kind, "Bearer") {
		return a.basic, nil
	}
	fields := map[string]string{}
	for _, m := range challengeField.FindAllStringSubmatch(rest, -1) {
		fields[strings.ToLower(m[1])] = m[2]
	}
	realm, err := url.Parse(fields["realm"])
	if err != nil || realm.Host == "" {
		return nil, fmt.Errorf("the registry names no service to sign in with")
	}
	if realm.Scheme != "https" && !strings.HasPrefix(a.base, "http://") {
		return nil, fmt.Errorf("the registry sends its credentials to %s without https", realm.Host)
	}
	q := realm.Query()
	q.Set("service", fields["service"])
	if scope != "" {
		q.Set("scope", scope)
	}
	realm.RawQuery = q.Encode()
	res, err := a.do(http.MethodGet, realm.String(), a.basic)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, errRefused
	}
	var given struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&given); err != nil || res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d to a sign-in", realm.Host, res.StatusCode)
	}
	token := given.Token
	if token == "" {
		token = given.AccessToken
	}
	return func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+token) }, nil
}

// signerOf signs the requests about one repository. A credential the registry took
// and that is not for this repository gets no token for it.
func (a registryAsk) signerOf(repo string) (func(*http.Request), string) {
	sign, err := a.signer(a.challenge, "repository:"+repo+":pull")
	switch {
	case errors.Is(err, errRefused):
		return nil, ImageMissing
	case err != nil:
		return nil, ImageUnknown
	}
	return sign, ImageFound
}

// imageState is what an answer says of an image. A registry says no to what is
// not there too, so as not to tell.
func imageState(status int) string {
	switch status {
	case http.StatusOK:
		return ImageFound
	case http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden:
		return ImageMissing
	}
	return ImageUnknown
}

func (a registryAsk) image(image string) string {
	name, version := imageRef(image)
	_, repo, _ := strings.Cut(name, "/")
	sign, state := a.signerOf(repo)
	if state != ImageFound {
		return state
	}
	res, err := a.do(http.MethodHead, a.base+"/v2/"+repo+"/manifests/"+version[1:], sign)
	if err != nil {
		return ImageUnknown
	}
	_ = res.Body.Close()
	return imageState(res.StatusCode)
}

var (
	nextPage = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)
	// What signs or describes an image is kept as a tag of its own.
	signatureTag = regexp.MustCompile(`^sha256-[0-9a-f]{64}`)
)

// tagPages bounds how much of a long list is read.
const tagPages = 10

// tags reads the tags of an image given by its name.
func (a registryAsk) tags(name string) ([]string, string) {
	_, repo, _ := strings.Cut(name, "/")
	sign, state := a.signerOf(repo)
	if state != ImageFound {
		return nil, state
	}
	var out []string
	next := a.base + "/v2/" + repo + "/tags/list?n=1000"
	for page := 0; next != "" && page < tagPages; page++ {
		res, err := a.do(http.MethodGet, next, sign)
		if err != nil {
			return nil, ImageUnknown
		}
		var list struct {
			Tags []string `json:"tags"`
		}
		state := imageState(res.StatusCode)
		if state == ImageFound && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&list) != nil {
			state = ImageUnknown
		}
		_ = res.Body.Close()
		if state != ImageFound {
			return nil, state
		}
		for _, tag := range list.Tags {
			if !signatureTag.MatchString(tag) {
				out = append(out, tag)
			}
		}
		next = a.after(res)
	}
	if len(out) == 0 {
		return nil, ImageMissing
	}
	return out, ImageFound
}

// after is where a list goes on, only within the registry: the request carries
// its credential.
func (a registryAsk) after(res *http.Response) string {
	m := nextPage.FindStringSubmatch(res.Header.Get("Link"))
	if m == nil {
		return ""
	}
	u, err := res.Request.URL.Parse(m[1])
	if err != nil || !strings.HasPrefix(u.String(), a.base+"/v2/") {
		return ""
	}
	return u.String()
}

// knock is whether a registry answers, and keeps how it wants to be signed in
// to. One that lets anybody in is open.
func (a *registryAsk) knock() (open bool, err error) {
	res, err := a.do(http.MethodGet, a.base+"/v2/", nil)
	if err != nil {
		return false, err
	}
	_ = res.Body.Close()
	a.challenge = res.Header.Get("WWW-Authenticate")
	if res.StatusCode != http.StatusOK && (res.StatusCode != http.StatusUnauthorized || a.challenge == "") {
		return false, fmt.Errorf("%s answered %d, as no registry does", a.base, res.StatusCode)
	}
	return res.StatusCode == http.StatusOK, nil
}

// signIn tries the credential, and keeps how the registry wants it.
func (a *registryAsk) signIn() (state, detail string) {
	open, err := a.knock()
	if err != nil {
		return RegistryUnreachable, err.Error()
	}
	if open {
		return RegistryOK, ""
	}
	var res *http.Response
	sign, err := a.signer(a.challenge, "")
	if err == nil && !strings.HasPrefix(strings.ToLower(a.challenge), "bearer") {
		if res, err = a.do(http.MethodGet, a.base+"/v2/", sign); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
				err = errRefused
			}
		}
	}
	switch {
	case errors.Is(err, errRefused):
		return RegistryRefused, err.Error()
	case err != nil:
		return RegistryUnreachable, err.Error()
	}
	return RegistryOK, ""
}

// toRead is what a registry is asked for: the images written with a version,
// and the names whose tags are read, true for the ones written. The names its
// drivers know are looked for right under the address, not on a whole public
// host, which has others' under them.
func (r Registry) toRead(known []driverImages) (pinned []string, names map[string]bool) {
	names = map[string]bool{}
	alone := map[string]bool{}
	for _, image := range r.Images {
		if name, version := imageRef(image); strings.HasSuffix(image, version) {
			pinned = append(pinned, image)
			alone[name] = true
		} else {
			names[name] = true
		}
	}
	if !slices.Contains(publicHosts, r.Address) {
		for _, d := range known {
			for _, image := range d.images {
				of, _ := imageRef(image)
				if name := r.Address + "/" + path.Base(of); !names[name] && !alone[name] {
					names[name] = false
				}
			}
		}
	}
	return pinned, names
}

// AskRegistry asks a registry whether it takes the credential and which images
// it has, with their drivers. The backend may not reach one the workers do, so
// no answer is no refusal.
func AskRegistry(ctx context.Context, r Registry) types.RegistryCheck {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	known := imagesOfDrivers()
	pinned, names := r.toRead(known)
	out := types.RegistryCheck{Images: []types.RegistryImage{}}
	add := func(image, state string) {
		v := coverImage(known, image)
		v.State = state
		out.Images = append(out.Images, v)
	}
	ask := registryAsk{ctx: ctx, registry: r, base: registryBase(r.Address)}
	if out.State, out.Detail = ask.signIn(); out.State != RegistryOK {
		for _, image := range r.Images {
			add(image, ImageUnknown)
		}
		return out
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	each := func(read func()) {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			read()
		})
	}
	for _, image := range pinned {
		each(func() {
			state := ask.image(image)
			mu.Lock()
			defer mu.Unlock()
			add(image, state)
		})
	}
	for name, written := range names {
		each(func() {
			tags, state := ask.tags(name)
			mu.Lock()
			defer mu.Unlock()
			for _, tag := range tags {
				add(name+":"+tag, state)
			}
			if state != ImageFound && written {
				add(name, state)
			}
		})
	}
	wg.Wait()
	sortImages(out.Images)
	return out
}

// How long an answer is kept. A refused credential is not tried again for a
// while: a registry may ban who insists.
const (
	readingKept = time.Minute
	refusalKept = 15 * time.Minute
)

type registryReading struct {
	sync.Mutex
	of     [sha256.Size]byte
	until  time.Time
	answer types.RegistryCheck
}

var registryReadings sync.Map

// ReadRegistry is what a registry answered not long ago, or asks it. A changed
// one is asked again, and fresh asks it whatever is kept.
func ReadRegistry(r Registry, fresh bool) types.RegistryCheck {
	kept, _ := registryReadings.LoadOrStore(r.Name, &registryReading{})
	k := kept.(*registryReading)
	k.Lock()
	defer k.Unlock()
	of := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q", r.Address, r.Username, r.Password, r.Images))
	if fresh || of != k.of || time.Now().After(k.until) {
		// Not the request's context: whoever asks next is served by this answer.
		k.answer, k.of = AskRegistry(context.Background(), r), of
		k.until = time.Now().Add(readingKept)
		if k.answer.State == RegistryRefused {
			k.until = time.Now().Add(refusalKept)
		}
	}
	return k.answer
}
