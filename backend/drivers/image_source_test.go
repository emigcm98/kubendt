package drivers_base

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
)

// A driver whose image no registry carries says where the site builds it
// from, a folder of this repository with its README, and no other driver says
// such a thing. It is what a lab is told when no worker has the image.
func TestSiteBuiltImagesSayWhereTheyComeFrom(t *testing.T) {
	RegisterAllDrivers()
	for _, d := range drivers_registry.ListAll() {
		inst, err := drivers_registry.NewByName(d.Name)
		if err != nil {
			t.Fatal(err)
		}
		site := false
		if known, ok := inst.(drivers_meta.KnownImagesProvider); ok {
			for _, image := range known.KnownImages() {
				site = site || strings.HasPrefix(image, "localhost/")
			}
		}
		source, says := inst.(drivers_meta.ImageSourceProvider)
		if site != says {
			t.Errorf("%s: an image built on site is %v, and it says where from is %v", d.Name, site, says)
			continue
		}
		if !says {
			continue
		}
		built := source.ImageSource().Built
		readmes, _ := filepath.Glob(filepath.Join("..", "..", built, "README*.md"))
		if built == "" || !strings.HasPrefix(built, "deploy/custom_images/") || len(readmes) == 0 {
			t.Errorf("%s: %q is no folder of the repository with a README", d.Name, built)
		}
		if _, err := os.Stat(filepath.Join("..", "..", built, "Dockerfile")); err != nil {
			if _, err := os.Stat(filepath.Join("..", "..", built, "Dockerfile.kubendt")); err != nil {
				t.Errorf("%s: %q has no Dockerfile to build it from", d.Name, built)
			}
		}
		if terms := source.ImageSource().Terms; strings.ContainsAny(terms, ";\n") || len(terms) > 200 {
			t.Errorf("%s: its terms are a line or two, %q", d.Name, terms)
		}
	}
}
