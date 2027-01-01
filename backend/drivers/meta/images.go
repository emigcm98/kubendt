package drivers_meta

// KnownImagesProvider lists the images a driver was tried with, by tag or by
// digest. A node on another image deploys with an `image_untested` warning,
// never a refusal; a driver that lists none takes any image, which is what a
// host does.
type KnownImagesProvider interface {
	KnownImages() []string
}

// ImageSource says of a driver's image what no registry does: where a site
// builds it from, and whose software it is when that is not KubeNDT's to hand
// out.
type ImageSource struct {
	// Built is the folder of the repository each site builds the image from,
	// for one no registry of KubeNDT's carries.
	Built string
	// Terms names whose software it is and what that leaves to the site.
	Terms string
}

// ImageSourceProvider is a driver whose image each site builds for itself.
type ImageSourceProvider interface {
	ImageSource() ImageSource
}
