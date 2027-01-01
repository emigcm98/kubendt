package types

// RegistryView is a private registry as an admin sees it. Its password is never
// answered.
type RegistryView struct {
	Name string `json:"name" example:"campus"`
	// Host and, for a part of one, the path under it.
	Address  string `json:"address" example:"registry.example.org/net"`
	Username string `json:"username" example:"puller"`
	// Everyone, or the namespaces these accounts own and these namespaces. The
	// namespaces of the admins may use every registry.
	Everyone   bool     `json:"everyone" example:"false"`
	Users      []string `json:"users" example:"alice"`
	Namespaces []string `json:"namespaces" example:"lab"`
	// Images is the ones named by hand. GET /registries/{name}/images has them all.
	Images []string `json:"images" example:"registry.example.org/net/probe"`
	// UsedBy is the labs that hold its credential, those that lost access too.
	UsedBy []string `json:"used_by" example:"lab"`
}

// RegistryImage is an image of a private registry and the drivers it is for.
type RegistryImage struct {
	Image string `json:"image" example:"registry.example.org/net/xrd-router:24.4.2-4"`
	// Registry is the one it is in, where the images of several are listed.
	Registry string `json:"registry,omitempty" example:"campus"`
	// State is missing when it is not there, or not for this credential.
	State string `json:"state" example:"found" enums:"found,missing,unknown"`
	// Drivers are the ones tried with this image. A node of any other deploys
	// with an image_untested warning.
	Drivers []string `json:"drivers" example:"XRDRouterDriver"`
	// Tried is what the drivers of an image of this name were tried with, when
	// none was with this one.
	Tried []TriedImage `json:"tried"`
}

// TriedImage is an image a driver was tried with.
type TriedImage struct {
	Driver string `json:"driver" example:"XRDRouterDriver"`
	Image  string `json:"image" example:"localhost/xrd-router:24.4.2-4"`
}

// CreateRegistryRequest is the body of POST /registries.
type CreateRegistryRequest struct {
	Name string `json:"name" example:"campus"`
	// Not changed later: the labs are on it.
	Address  string `json:"address" example:"registry.example.org/net"`
	Username string `json:"username" example:"puller"`
	// A token that may only pull is enough, and better.
	Password string `json:"password" example:"a-read-only-token"`
	// The ones no driver knows, whole or from the address on: a name for all its
	// tags, or one tag of it.
	Images     []string `json:"images" example:"probe"`
	Everyone   bool     `json:"everyone" example:"false"`
	Users      []string `json:"users" example:"alice"`
	Namespaces []string `json:"namespaces" example:"lab"`
}

// UpdateRegistryRequest is the body of PUT /registries/{name}. What is left out
// stays, and a list given replaces the one there was.
type UpdateRegistryRequest struct {
	Username *string `json:"username,omitempty" example:"puller"`
	// Reaches the labs that use the registry at once.
	Password   *string   `json:"password,omitempty" example:"a-new-token"`
	Images     *[]string `json:"images,omitempty" example:"probe"`
	Everyone   *bool     `json:"everyone,omitempty" example:"false"`
	Users      *[]string `json:"users,omitempty" example:"alice"`
	Namespaces *[]string `json:"namespaces,omitempty" example:"lab"`
}

// RegistriesResponse is returned by GET /registries.
type RegistriesResponse struct {
	Registries []RegistryView `json:"registries"`
}

// RegistryResponse is a registry as saved, and what it answered when its
// credential or its images changed.
type RegistryResponse struct {
	Registry RegistryView   `json:"registry"`
	Check    *RegistryCheck `json:"check,omitempty"`
}

// DeleteRegistryResponse is returned by DELETE /registries/{name}.
type DeleteRegistryResponse struct {
	Message string `json:"message" example:"registry deleted"`
	// UsedBy is the labs that keep its credential until they are cleared.
	UsedBy []string `json:"used_by" example:"lab"`
}

// ImageLookup is returned by GET /network/image/{namespace}: what an image
// somebody wrote turned out to be, before a node runs it.
type ImageLookup struct {
	// Image is how a node names it, from what was written or from the address of
	// its page.
	Image string `json:"image" example:"quay.io/frrouting/frr:10.7.1"`
	// Host is where it is pulled from.
	Host string `json:"host" example:"quay.io"`
	// Registry is the private one it is in.
	Registry string `json:"registry,omitempty" example:"campus"`
	// State is workers for one built on site, which no registry has and whose
	// Workers says where it is, and refused for one of a private registry the
	// namespace may not use. A missing one may be somebody's private one.
	// Detail says why it is unknown.
	State  string `json:"state" example:"found" enums:"found,missing,unknown,workers,refused"`
	Detail string `json:"detail,omitempty" example:"quay.io did not answer"`
	// Page is where to read about it, for a registry with pages.
	Page string `json:"page,omitempty" example:"https://quay.io/repository/frrouting/frr"`
	// Versions is the newest it has, where none was written or that one is missing.
	Versions []string     `json:"versions" example:"10.7.1"`
	Drivers  []string     `json:"drivers" example:"FRRRouterDriver"`
	Tried    []TriedImage `json:"tried"`
	// Workers is, for an image built on site, the workers that report having
	// it and the ones that do not. Left out when the cluster cannot be asked.
	Workers *ImageWorkers `json:"workers,omitempty"`
	// Built is the folder of the repository an image built on site comes from
	// and Terms whose software it is, as its driver says them.
	Built string `json:"built,omitempty" example:"deploy/custom_images/vyos"`
	Terms string `json:"terms,omitempty" example:"XRd is Cisco's software under Cisco's terms."`
}

// ImageWorkers is where an image built on site is, as far as the workers
// report: each lists its largest images, so one not listed may still be there.
type ImageWorkers struct {
	Have []string `json:"have" example:"k8s-worker1"`
	Lack []string `json:"lack" example:"k8s-worker2"`
}

// NamespaceImagesResponse is returned by GET /network/images/{namespace}.
type NamespaceImagesResponse struct {
	Images []RegistryImage `json:"images"`
}

// RegistryCheck is what a registry answered when it was asked.
type RegistryCheck struct {
	State  string `json:"state" example:"ok" enums:"ok,refused,unreachable"`
	Detail string `json:"detail,omitempty" example:"the registry does not take this username and password"`
	// Images is the ones its drivers know that are there, and the ones named by
	// hand.
	Images []RegistryImage `json:"images"`
}
