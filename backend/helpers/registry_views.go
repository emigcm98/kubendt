package helpers

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"sync"

	drivers_registry "kubendt/drivers/registry"
	"kubendt/types"
)

// driverImages is a driver and the images it was tried with.
type driverImages struct {
	driver string
	images []string
}

func imagesOfDrivers() []driverImages {
	var out []driverImages
	for _, d := range drivers_registry.ListAll() {
		if inst, err := drivers_registry.NewByName(d.Name); err == nil {
			out = append(out, driverImages{d.Name, knownImages(inst)})
		}
	}
	slices.SortFunc(out, func(a, b driverImages) int { return cmp.Compare(a.driver, b.driver) })
	return out
}

// coverImage says which drivers were tried with an image. When none was, tried
// names what the drivers of an image of that name were tried with instead.
func coverImage(known []driverImages, image string) types.RegistryImage {
	out := types.RegistryImage{Image: image, Drivers: []string{}, Tried: []types.TriedImage{}}
	name, _ := imageRef(image)
	for _, d := range known {
		if ImageKnown(d.images, image) {
			out.Drivers = append(out.Drivers, d.driver)
			continue
		}
		for _, k := range d.images {
			if kn, _ := imageRef(k); path.Base(kn) == path.Base(name) {
				out.Tried = append(out.Tried, types.TriedImage{Driver: d.driver, Image: k})
			}
		}
	}
	if len(out.Drivers) > 0 {
		out.Tried = []types.TriedImage{}
	}
	return out
}

// compareTags orders two tags the way versions read, 9 before 10.
func compareTags(a, b string) int {
	digits := func(s string) string { return s[:len(s)-len(strings.TrimLeft(s, "0123456789"))] }
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da == "" || db == "" {
			if a[0] != b[0] {
				return cmp.Compare(a[0], b[0])
			}
			a, b = a[1:], b[1:]
			continue
		}
		x, y := strings.TrimLeft(da, "0"), strings.TrimLeft(db, "0")
		if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 {
			return c
		}
		a, b = a[len(da):], b[len(db):]
	}
	return cmp.Compare(len(a), len(b))
}

// sortImages puts the names a driver knows first and keeps each name together,
// the versions a driver was tried with first and the newest next.
func sortImages(images []types.RegistryImage) {
	last := func(is bool) int {
		if is {
			return 1
		}
		return 0
	}
	slices.SortFunc(images, func(a, b types.RegistryImage) int {
		an, av := imageRef(a.Image)
		bn, bv := imageRef(b.Image)
		return cmp.Or(
			last(len(a.Drivers)+len(a.Tried) == 0)-last(len(b.Drivers)+len(b.Tried) == 0),
			strings.Compare(an, bn),
			last(len(a.Drivers) == 0)-last(len(b.Drivers) == 0),
			compareTags(bv, av),
		)
	})
}

// ShowRegistries is every registry as an admin sees it, its password left out.
func ShowRegistries() ([]types.RegistryView, error) {
	registries, err := Registries()
	if err != nil {
		return nil, err
	}
	labs, err := labsWithPullSecret()
	if err != nil {
		return nil, err
	}
	out := make([]types.RegistryView, 0, len(registries))
	for _, r := range registries {
		out = append(out, types.RegistryView{Name: r.Name, Address: r.Address, Username: r.Username, Everyone: r.Everyone,
			Users: append([]string{}, r.Users...), Namespaces: append([]string{}, r.Namespaces...),
			Images: append([]string{}, r.Images...), UsedBy: append([]string{}, labs[r.Name]...)})
	}
	return out, nil
}

// NamespaceRegistries names the private registries a namespace may use.
func NamespaceRegistries(access NamespaceAccess) ([]string, error) {
	registries, err := readRegistries()
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range registries {
		if r.mayUse(access) {
			out = append(out, r.Name)
		}
	}
	return out, nil
}

// NamespaceImages lists the images of the registries a namespace may use. One
// the backend cannot reach offers the ones written with their version.
func NamespaceImages(namespace string) ([]types.RegistryImage, error) {
	registries, err := readRegistries()
	if err != nil {
		return nil, err
	}
	access, err := ReadNamespaceAccess(namespace)
	if err != nil {
		return nil, err
	}
	read := make([][]types.RegistryImage, len(registries))
	var wg sync.WaitGroup
	for i, r := range registries {
		if r.mayUse(access) {
			wg.Go(func() { read[i] = ReadRegistry(r, false).Images })
		}
	}
	wg.Wait()
	out := []types.RegistryImage{}
	for i, r := range registries {
		for _, v := range read[i] {
			if _, version := imageRef(v.Image); v.State == ImageMissing || !strings.HasSuffix(v.Image, version) {
				continue
			}
			// Another registry may hold a longer part of this one's address.
			if from := registryFor(v.Image, registries); from == nil || from.Name != r.Name {
				continue
			}
			v.Registry = r.Name
			out = append(out, v)
		}
	}
	return out, nil
}
