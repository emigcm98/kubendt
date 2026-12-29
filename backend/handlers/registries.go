package handlers

import (
	"errors"
	"net/http"
	"slices"

	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
)

// The private registries are the admins': where images KubeNDT cannot publish
// come from, and who may use them. The password goes in and never comes out.

func registryError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, helpers.ErrRegistryNotFound):
		status = http.StatusNotFound
	case errors.Is(err, helpers.ErrRegistryExists):
		status = http.StatusConflict
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

// credentialsRefused asks the registry about a credential before it is kept.
// One it refuses answers the request. One nobody could ask about is kept, and
// the answer says so.
func credentialsRefused(c *gin.Context, r helpers.Registry) (types.RegistryCheck, bool) {
	check := helpers.ReadRegistry(r, true)
	if check.State != helpers.RegistryRefused {
		return check, false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": r.Address + " does not take this username and password.", "code": "REGISTRY_CREDENTIALS"})
	return check, true
}

func answerRegistry(c *gin.Context, status int, name string, check *types.RegistryCheck) {
	list, err := helpers.ShowRegistries()
	if err != nil {
		registryError(c, err)
		return
	}
	i := slices.IndexFunc(list, func(v types.RegistryView) bool { return v.Name == name })
	if i < 0 {
		registryError(c, helpers.ErrRegistryNotFound)
		return
	}
	c.JSON(status, types.RegistryResponse{Registry: list[i], Check: check})
}

// GET /registries
func ListRegistries(c *gin.Context) {
	list, err := helpers.ShowRegistries()
	if err != nil {
		registryError(c, err)
		return
	}
	c.JSON(http.StatusOK, types.RegistriesResponse{Registries: list})
}

// POST /registries
func CreateRegistry(c *gin.Context) {
	var req types.CreateRegistryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payload"})
		return
	}
	r := helpers.Registry{Name: req.Name, Address: req.Address, Username: req.Username, Password: req.Password,
		Images: req.Images, Everyone: req.Everyone, Users: req.Users, Namespaces: req.Namespaces}
	err := r.CheckFields()
	if err == nil {
		err = helpers.CheckRegistryAccess(r.Users, r.Namespaces)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.RegistryTaken(r); err != nil {
		registryError(c, err)
		return
	}
	check, refused := credentialsRefused(c, r)
	if refused {
		return
	}
	if err := helpers.CreateRegistry(r); err != nil {
		registryError(c, err)
		return
	}
	answerRegistry(c, http.StatusCreated, r.Name, &check)
}

// PUT /registries/:name
func UpdateRegistry(c *gin.Context) {
	var patch types.UpdateRegistryRequest
	if err := c.ShouldBindJSON(&patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payload"})
		return
	}
	was, err := helpers.GetRegistry(c.Param("name"))
	if err != nil {
		registryError(c, err)
		return
	}
	r, err := was.With(patch)
	if err == nil {
		err = r.CheckFields()
	}
	if err == nil {
		var users, namespaces []string
		if patch.Users != nil {
			users = *patch.Users
		}
		if patch.Namespaces != nil {
			namespaces = *patch.Namespaces
		}
		err = helpers.CheckRegistryAccess(users, namespaces)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var check *types.RegistryCheck
	switch {
	case r.Username != was.Username || r.Password != was.Password:
		answer, refused := credentialsRefused(c, r)
		if refused {
			return
		}
		check = &answer
	case !slices.Equal(r.Images, was.Images):
		answer := helpers.ReadRegistry(r, true)
		check = &answer
	}
	if err := helpers.SaveRegistry(r); err != nil {
		registryError(c, err)
		return
	}
	answerRegistry(c, http.StatusOK, r.Name, check)
}

// DELETE /registries/:name
func DeleteRegistry(c *gin.Context) {
	labs, err := helpers.DeleteRegistry(c.Param("name"))
	if err != nil {
		registryError(c, err)
		return
	}
	c.JSON(http.StatusOK, types.DeleteRegistryResponse{Message: "registry deleted", UsedBy: append([]string{}, labs...)})
}

// GET /registries/:name/images
func GetRegistryImages(c *gin.Context) {
	r, err := helpers.GetRegistry(c.Param("name"))
	if err != nil {
		registryError(c, err)
		return
	}
	c.JSON(http.StatusOK, helpers.ReadRegistry(r, c.Query("fresh") == "true"))
}

// GET /network/images/:namespace
func GetNamespaceImages(c *gin.Context) {
	namespace := c.Param("namespace")
	if namespaceRefused(c, namespace) {
		return
	}
	images, err := helpers.NamespaceImages(namespace)
	if err != nil {
		registryError(c, err)
		return
	}
	c.JSON(http.StatusOK, types.NamespaceImagesResponse{Images: images})
}

// GET /network/image/:namespace?image=
func GetImage(c *gin.Context) {
	namespace := c.Param("namespace")
	if namespaceRefused(c, namespace) {
		return
	}
	found, err := helpers.LookUpImage(c.Request.Context(), namespace, c.Query("image"))
	if errors.Is(err, helpers.ErrNoImage) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		registryError(c, err)
		return
	}
	c.JSON(http.StatusOK, found)
}
