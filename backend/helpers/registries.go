package helpers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A private registry is a Secret of the system namespace: where it is, the
// credential its images are pulled with, which images it has and who may use
// them. A lab that runs one of them gets the credential as a pull Secret of
// its own namespace, named by the pods that need it, and the workers need
// nothing. Which namespaces were given it is on each Namespace, so a new one
// under an old name starts with none.
const (
	RegistriesAnnotation = "kubendt/registries"
	registryLabel        = "kubendt/registry"
	registryPrefix       = "kubendt-registry-"
	registryKind         = "registry"
	pullSecretKind       = "pull-secret"
)

var (
	ErrRegistryRefused  = errors.New("registry refused")
	ErrRegistryExists   = errors.New("the name or the address is taken")
	ErrRegistryNotFound = errors.New("no such registry")
)

// Registry is a private registry as an admin defines it.
type Registry struct {
	Name string
	// Address is its host and, for a part of one, the path under it. The
	// longest that fits an image is the image's.
	Address  string
	Username string
	Password string
	// Images are whole references, each under Address: a name for all its tags,
	// or one version of it. The ones a driver knows are found without them.
	Images []string
	// Everyone, or the namespaces these accounts own and these namespaces. The
	// admins' use them all.
	Everyone   bool
	Users      []string
	Namespaces []string
}

var (
	registryName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	registryHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	registryPath = regexp.MustCompile(`^[a-z0-9]+([._-]+[a-z0-9]+)*$`)
	imageVersion = regexp.MustCompile(`^(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}|@sha256:[0-9a-f]{64})$`)
)

// These serve everybody's images too. A whole one kept for a few would refuse
// alpine to the rest.
var publicHosts = []string{"docker.io", "ghcr.io", "quay.io", "gcr.io"}

// NormalizeRegistryAddress is an address as images are written: no scheme, no
// slash or /* at the end, and Docker Hub by the name its images carry.
func NormalizeRegistryAddress(address string) (string, error) {
	a := strings.ToLower(strings.TrimSpace(address))
	if strings.HasPrefix(a, "http://") {
		return "", errors.New("the workers pull over https, give the address without http://")
	}
	a = strings.Trim(strings.TrimSuffix(strings.TrimPrefix(a, "https://"), "/*"), "/")
	host, path, _ := strings.Cut(a, "/")
	if slices.Contains([]string{"index.docker.io", "registry-1.docker.io", "hub.docker.com"}, host) {
		host = "docker.io"
	}
	if !registryHost.MatchString(host) || (!strings.ContainsAny(host, ".:") && host != "localhost") {
		return "", fmt.Errorf("%q is not a registry's address, such as registry.example.org or registry.example.org/group", address)
	}
	if path == "" {
		return host, nil
	}
	for _, part := range strings.Split(path, "/") {
		if !registryPath.MatchString(part) {
			return "", fmt.Errorf("%q is not a path of a registry", path)
		}
	}
	return host + "/" + path, nil
}

// under says whether an image's name is in the registry at address.
func under(address, name string) bool {
	return name == address || strings.HasPrefix(name, address+"/")
}

// normalizeImages is the images of a registry as whole references. One may be
// written from the registry's address on, and with no tag it is all of them.
func normalizeImages(address string, images []string) ([]string, error) {
	out := []string{}
	for _, given := range images {
		image := strings.Trim(strings.TrimPrefix(strings.TrimSpace(given), "https://"), "/")
		if image == "" {
			continue
		}
		name, version := imageRef(image)
		if !under(address, name) {
			if host, _, more := strings.Cut(image, "/"); more && strings.ContainsAny(host, ".:") {
				return nil, fmt.Errorf("%q is not an image of %s", given, address)
			}
			name, version = imageRef(address + "/" + image)
		}
		if !strings.HasSuffix(image, version) {
			version = ""
		} else if !imageVersion.MatchString(version) {
			return nil, fmt.Errorf("%q is not an image's version", version)
		}
		for _, part := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(name, address), "/"), "/") {
			if part != "" && !registryPath.MatchString(part) {
				return nil, fmt.Errorf("%q is not an image's name", given)
			}
		}
		if image = name + version; !slices.Contains(out, image) {
			out = append(out, image)
		}
	}
	return out, nil
}

func splitList(data []byte) []string {
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == ',' || r == '\n' })
}

func registryOf(s *corev1.Secret) Registry {
	return Registry{Name: s.Labels[registryLabel], Address: string(s.Data["address"]), Username: string(s.Data["username"]), Password: string(s.Data["password"]),
		Images: splitList(s.Data["images"]), Everyone: string(s.Data["everyone"]) == "true", Users: splitList(s.Data["users"])}
}

func (r Registry) secret() *corev1.Secret {
	labels := internalLabels(registryKind)
	labels[registryLabel] = r.Name
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: registryPrefix + r.Name, Namespace: SystemNamespace(), Labels: labels},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{"address": []byte(r.Address), "username": []byte(r.Username), "password": []byte(r.Password),
			"images": []byte(strings.Join(r.Images, "\n")), "everyone": []byte(fmt.Sprint(r.Everyone)), "users": []byte(strings.Join(r.Users, ","))},
	}
}

// readRegistries is every registry by name, without the namespaces that may
// use each.
func readRegistries() ([]Registry, error) {
	list, err := stateSecrets(SystemNamespace()).List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/kind=" + registryKind})
	if err != nil {
		return nil, fmt.Errorf("could not read the registries: %w", err)
	}
	out := make([]Registry, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, registryOf(&list.Items[i]))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Registries is every registry, with the namespaces that were given it.
func Registries() ([]Registry, error) {
	out, err := readRegistries()
	if err != nil || len(out) == 0 {
		return out, err
	}
	list, err := stateNamespaces().List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/enabled=true"})
	if err != nil {
		return nil, fmt.Errorf("could not list the namespaces: %w", err)
	}
	for i := range out {
		for j := range list.Items {
			if slices.Contains(ParseNamespaceAccess(&list.Items[j]).Registries, out[i].Name) {
				out[i].Namespaces = append(out[i].Namespaces, list.Items[j].Name)
			}
		}
	}
	return out, nil
}

// usesAll says whether the namespaces of an account may use every registry: the
// admins give access to any, and one that belongs to nobody is theirs.
var usesAll = func(owner string) bool {
	if owner == "" || !auth.Enabled() {
		return true
	}
	u, ok := auth.GetUser(owner)
	return ok && (u.Role == auth.RoleAdmin || u.Role == auth.RoleOwner)
}

func (r Registry) mayUse(access NamespaceAccess) bool {
	return r.Everyone || slices.Contains(access.Registries, r.Name) || slices.Contains(r.Users, access.Owner) || usesAll(access.Owner)
}

// registryFor is the registry an image comes from, nil when it is of none.
func registryFor(image string, registries []Registry) *Registry {
	name, _ := imageRef(image)
	name = strings.ToLower(name)
	var best *Registry
	for i := range registries {
		if r := &registries[i]; under(r.Address, name) && (best == nil || len(r.Address) > len(best.Address)) {
			best = r
		}
	}
	return best
}

// ResolvePulls names in each node the pull Secret its image needs, and answers
// the registries the namespace has to be given for them. An image of one it may
// not use is refused, unless the lab runs that node with it already: what was
// deployed goes on. before is the nodes a modify updates, as they are.
func ResolvePulls(namespace string, nodes []*types.NodeSpec, before []types.NodeSpec) ([]Registry, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	registries, err := readRegistries()
	if err != nil {
		return nil, err
	}
	var access NamespaceAccess
	if len(registries) > 0 {
		if access, err = ReadNamespaceAccess(namespace); err != nil {
			return nil, fmt.Errorf("could not read who %s belongs to: %w", namespace, err)
		}
	}
	var needed []Registry
	for _, n := range nodes {
		had := ""
		same := slices.ContainsFunc(before, func(b types.NodeSpec) bool {
			if b.Name == n.Name && b.Image == n.Image {
				had = b.PullSecret
				return true
			}
			return false
		})
		r := registryFor(n.Image, registries)
		switch {
		case r != nil && r.mayUse(access):
			n.PullSecret = registryPrefix + r.Name
			if !slices.ContainsFunc(needed, func(o Registry) bool { return o.Name == r.Name }) {
				needed = append(needed, *r)
			}
		case same:
			n.PullSecret = had
		case r != nil:
			return nil, fmt.Errorf("%w: node '%s' runs %s, of the registry '%s', which this namespace may not use. An admin gives access to it", ErrRegistryRefused, n.Name, n.Image, r.Name)
		default:
			n.PullSecret = ""
		}
	}
	return needed, nil
}

// pullSecret is the registry's credential the way a pod names it. Its key is
// the whole address, which the kubelet matches by host and path.
func (r Registry) pullSecret(namespace string) (*corev1.Secret, error) {
	doc, err := json.Marshal(map[string]any{"auths": map[string]any{r.Address: map[string]string{
		"username": r.Username, "password": r.Password, "auth": base64.StdEncoding.EncodeToString([]byte(r.Username + ":" + r.Password))}}})
	if err != nil {
		return nil, err
	}
	labels := internalLabels(pullSecretKind)
	labels[registryLabel] = r.Name
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: registryPrefix + r.Name, Namespace: namespace, Labels: labels},
		Type:       corev1.SecretTypeDockerConfigJson,
		Data:       map[string][]byte{corev1.DockerConfigJsonKey: doc},
	}, nil
}

// GivePullSecrets puts the credential of each registry in the namespace.
func GivePullSecrets(namespace string, registries []Registry) error {
	for _, r := range registries {
		s, err := r.pullSecret(namespace)
		if err != nil {
			return err
		}
		_, err = stateSecrets(namespace).Create(context.TODO(), s, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			_, err = stateSecrets(namespace).Update(context.TODO(), s, metav1.UpdateOptions{})
		}
		if err != nil {
			return fmt.Errorf("could not give %s the credential of the registry '%s': %w", namespace, r.Name, err)
		}
	}
	return nil
}

// DropUnusedPullSecrets takes from a namespace the credentials no node of its
// needs any more.
func DropUnusedPullSecrets(namespace string) {
	list, err := stateSecrets(namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/kind=" + pullSecretKind})
	if err != nil || len(list.Items) == 0 {
		if err != nil {
			applog.Warnf("Could not list the pull Secrets of '%s': %v", namespace, err)
		}
		return
	}
	sets, err := stateStatefulSets(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		applog.Warnf("Could not tell which pull Secrets of '%s' are in use: %v", namespace, err)
		return
	}
	used := map[string]bool{}
	for i := range sets.Items {
		for _, ref := range sets.Items[i].Spec.Template.Spec.ImagePullSecrets {
			used[ref.Name] = true
		}
	}
	for i := range list.Items {
		if name := list.Items[i].Name; !used[name] {
			if err := stateSecrets(namespace).Delete(context.TODO(), name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				applog.Warnf("Could not delete the pull Secret %s of '%s': %v", name, namespace, err)
			}
		}
	}
}

// labsWithPullSecret lists the labs that hold a registry's credential, by the
// registry's name.
func labsWithPullSecret() (map[string][]string, error) {
	list, err := stateSecrets(metav1.NamespaceAll).List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/kind=" + pullSecretKind})
	if err != nil {
		return nil, fmt.Errorf("could not list which labs use a registry: %w", err)
	}
	out := map[string][]string{}
	for i := range list.Items {
		name := list.Items[i].Labels[registryLabel]
		out[name] = append(out[name], list.Items[i].Namespace)
	}
	for _, labs := range out {
		sort.Strings(labs)
	}
	return out, nil
}

// CheckFields is what a registry has to be before it is asked anything.
// It leaves its address and its images as they are kept.
func (r *Registry) CheckFields() error {
	var err error
	if !registryName.MatchString(r.Name) {
		return errors.New("a registry's name is up to 40 lowercase letters, digits and dashes")
	}
	if r.Address, err = NormalizeRegistryAddress(r.Address); err != nil {
		return err
	}
	if slices.Contains(publicHosts, r.Address) && !r.Everyone {
		return fmt.Errorf("%s has everybody's images too: give the path of yours, such as %s/yours, or let everyone use it", r.Address, r.Address)
	}
	if r.Images, err = normalizeImages(r.Address, r.Images); err != nil {
		return err
	}
	if r.Username = strings.TrimSpace(r.Username); r.Username == "" || r.Password == "" {
		return errors.New("a registry needs a username and a password or token")
	}
	if strings.Contains(r.Username, ":") {
		return errors.New("a registry's username has no colon")
	}
	return nil
}

// CheckRegistryAccess is whether the accounts and the namespaces a registry is
// given to are there.
func CheckRegistryAccess(users, namespaces []string) error {
	for _, name := range users {
		if _, ok := auth.GetUser(name); !ok {
			return fmt.Errorf("no such account: %s", name)
		}
	}
	for _, ns := range namespaces {
		if err := ValidateNamespaceEnabled(ns); err != nil {
			return err
		}
	}
	return nil
}

// RegistryTaken says whether a new registry's name or address is another's.
func RegistryTaken(r Registry) error {
	others, err := readRegistries()
	if err != nil {
		return err
	}
	for _, o := range others {
		if o.Name == r.Name || o.Address == r.Address {
			return fmt.Errorf("%w: '%s' at %s", ErrRegistryExists, o.Name, o.Address)
		}
	}
	// A lab still on a deleted one would get this one's credential in its place.
	labs, err := labsWithPullSecret()
	if err != nil {
		return err
	}
	if held := labs[r.Name]; len(held) > 0 {
		return fmt.Errorf("%w: a deleted registry called '%s' is still used in %s", ErrRegistryExists, r.Name, strings.Join(held, ", "))
	}
	return nil
}

// CreateRegistry keeps a new registry, already checked.
func CreateRegistry(r Registry) error {
	if _, err := stateSecrets(SystemNamespace()).Create(context.TODO(), r.secret(), metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("%w: '%s'", ErrRegistryExists, r.Name)
		}
		return fmt.Errorf("could not save the registry: %w", err)
	}
	return giveRegistryTo(r.Name, r.Namespaces)
}

// GetRegistry is one registry by its name.
func GetRegistry(name string) (Registry, error) {
	list, err := Registries()
	if err != nil {
		return Registry{}, err
	}
	for _, r := range list {
		if r.Name == name {
			return r, nil
		}
	}
	return Registry{}, fmt.Errorf("%w: %s", ErrRegistryNotFound, name)
}

// With is the registry with a change on it. Its address does not change: the
// running labs are on it.
func (r Registry) With(p types.UpdateRegistryRequest) (Registry, error) {
	if p.Username != nil && *p.Username != r.Username && (p.Password == nil || *p.Password == "") {
		return r, errors.New("another username needs its password")
	}
	set := func(to *string, v *string) {
		if v != nil && *v != "" {
			*to = *v
		}
	}
	set(&r.Username, p.Username)
	set(&r.Password, p.Password)
	list := func(to *[]string, v *[]string) {
		if v != nil {
			*to = slices.Clone(*v)
		}
	}
	list(&r.Images, p.Images)
	list(&r.Users, p.Users)
	list(&r.Namespaces, p.Namespaces)
	if p.Everyone != nil {
		r.Everyone = *p.Everyone
	}
	return r, nil
}

// SaveRegistry writes a registry that is there, and its credential in every lab
// that holds it. Who lost access keeps what runs: only new nodes are refused.
func SaveRegistry(r Registry) error {
	s := r.secret()
	if _, err := stateSecrets(SystemNamespace()).Update(context.TODO(), s, metav1.UpdateOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("%w: %s", ErrRegistryNotFound, r.Name)
		}
		return fmt.Errorf("could not save the registry: %w", err)
	}
	if err := giveRegistryTo(r.Name, r.Namespaces); err != nil {
		return err
	}
	labs, err := labsWithPullSecret()
	if err != nil {
		return err
	}
	for _, namespace := range labs[r.Name] {
		if err := GivePullSecrets(namespace, []Registry{r}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// giveRegistryTo leaves a registry's access with these namespaces and no other.
func giveRegistryTo(name string, namespaces []string) error {
	list, err := stateNamespaces().List(context.TODO(), metav1.ListOptions{LabelSelector: "kubendt/enabled=true"})
	if err != nil {
		return fmt.Errorf("could not list the namespaces: %w", err)
	}
	for i := range list.Items {
		ns := &list.Items[i]
		has := ParseNamespaceAccess(ns).Registries
		if slices.Contains(has, name) == slices.Contains(namespaces, ns.Name) {
			continue
		}
		if slices.Contains(has, name) {
			has = slices.DeleteFunc(has, func(n string) bool { return n == name })
		} else {
			has = append(has, name)
		}
		sort.Strings(has)
		var value *string
		if len(has) > 0 {
			joined := strings.Join(has, ",")
			value = &joined
		}
		if err := patchNamespaceAnnotations(ns.Name, map[string]*string{RegistriesAnnotation: value}); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRegistry forgets a registry. The labs that hold its credential keep it
// until they are cleared, and are answered.
func DeleteRegistry(name string) (labs []string, err error) {
	if err := stateSecrets(SystemNamespace()).Delete(context.TODO(), registryPrefix+name, metav1.DeleteOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("%w: %s", ErrRegistryNotFound, name)
		}
		return nil, fmt.Errorf("could not delete the registry: %w", err)
	}
	registryReadings.Delete(name)
	if err := giveRegistryTo(name, nil); err != nil {
		return nil, err
	}
	held, err := labsWithPullSecret()
	return held[name], err
}

// RemoveAccountFromRegistries takes a deleted account out of every registry, so
// another of its name does not find the door open.
func RemoveAccountFromRegistries(account string) error {
	registries, err := readRegistries()
	if err != nil {
		return err
	}
	for _, r := range registries {
		if !slices.Contains(r.Users, account) {
			continue
		}
		r.Users = slices.DeleteFunc(r.Users, func(u string) bool { return u == account })
		if _, err := stateSecrets(SystemNamespace()).Update(context.TODO(), r.secret(), metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("could not take %s out of the registry '%s': %w", account, r.Name, err)
		}
	}
	return nil
}
