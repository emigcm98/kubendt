package handlers

import (
	"net/http"
	"strings"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Who may do what in a namespace, read by anyone who sees it and written by
// its owner or an admin: the owner, and the guests with their level. With it
// go the options of the lab, what it lets anybody do.

// accessAnswer is a namespace's access as the API gives it.
func accessAnswer(namespace string, access helpers.NamespaceAccess) gin.H {
	// The registries are another read: without them the rest still answers.
	registries, err := helpers.NamespaceRegistries(access)
	if err != nil {
		applog.Warnf("The registries of '%s' are not told: %v", namespace, err)
		registries = []string{}
	}
	return gin.H{"namespace": namespace, "owner": access.Owner, "guests": access.Guests,
		"external": access.External, "configuration": access.Configuration, "registries": registries}
}

// guestsWrong says what keeps the guests of a namespace from being its
// guests, "" for nothing: an account that is not there, or a level that is
// none. The owner is nobody's guest.
func guestsWrong(owner string, guests map[string]string, known func(string) bool) string {
	delete(guests, owner)
	for name := range guests {
		if !known(name) {
			return "no such user: " + name
		}
	}
	for name, level := range guests {
		if !auth.ValidLevel(level) {
			return name + ": a guest's level is viewer, operator or editor"
		}
	}
	return ""
}

// guestsRefused answers the request whose guests cannot be.
func guestsRefused(c *gin.Context, owner string, guests map[string]string) bool {
	known := func(string) bool { return true }
	if auth.Enabled() {
		known = func(name string) bool { _, ok := auth.GetUser(name); return ok }
	}
	if wrong := guestsWrong(owner, guests, known); wrong != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": wrong})
		return true
	}
	return false
}

// GET /namespaces/access/:namespace
func GetNamespaceAccess(c *gin.Context) {
	namespace := c.Param("namespace")
	access, err := helpers.ReadNamespaceAccess(namespace)
	if err != nil {
		if apierrors.IsNotFound(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "namespace not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, accessAnswer(namespace, access))
}

// PUT /namespaces/access/:namespace  -> the owner and the guests, whole
func PutNamespaceAccess(c *gin.Context) {
	namespace := c.Param("namespace")
	var req struct {
		Owner  string            `json:"owner"`
		Guests map[string]string `json:"guests"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payload"})
		return
	}
	req.Owner = strings.TrimSpace(req.Owner)
	if req.Guests == nil {
		req.Guests = map[string]string{}
	}
	if req.Owner == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A namespace has an owner"})
		return
	}
	// Every account named must exist.
	if auth.Enabled() {
		if _, ok := auth.GetUser(req.Owner); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "no such user: " + req.Owner})
			return
		}
	}
	if guestsRefused(c, req.Owner, req.Guests) {
		return
	}
	access, err := helpers.ReadNamespaceAccess(namespace)
	if err != nil {
		if apierrors.IsNotFound(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "namespace not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.SetNamespaceOwner(namespace, req.Owner); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.SetNamespaceGuests(namespace, req.Guests); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	access.Owner, access.Guests = req.Owner, req.Guests
	c.JSON(http.StatusOK, accessAnswer(namespace, access))
}

// PUT /namespaces/external/:namespace  -> the external network on or off
func PutNamespaceExternal(c *gin.Context) {
	namespace := c.Param("namespace")
	var req types.NamespaceExternalRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.External == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "external is true or false"})
		return
	}
	if namespaceRefused(c, namespace) {
		return
	}
	if err := helpers.SetExternal(namespace, *req.External); err != nil {
		applog.Errorf("%v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	state := "off"
	if *req.External {
		state = "on"
	}
	applog.Infof("The external network of '%s' is %s", namespace, state)
	c.JSON(http.StatusOK, gin.H{"namespace": namespace, "external": *req.External})
}

// PUT /namespaces/configuration/:namespace  -> configuring through KubeNDT on or off
func PutNamespaceConfiguration(c *gin.Context) {
	namespace := c.Param("namespace")
	var req types.NamespaceConfigurationRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Configuration == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "configuration is true or false"})
		return
	}
	if namespaceRefused(c, namespace) {
		return
	}
	if err := helpers.SetConfiguration(namespace, *req.Configuration); err != nil {
		applog.Errorf("%v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	state := "off"
	if *req.Configuration {
		state = "on"
	}
	applog.Infof("Configuring through KubeNDT is %s in '%s'", state, namespace)
	c.JSON(http.StatusOK, gin.H{"namespace": namespace, "configuration": *req.Configuration})
}
