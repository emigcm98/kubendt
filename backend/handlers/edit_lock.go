package handlers

import (
	"net/http"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"

	"github.com/gin-gonic/gin"
)

// EditHeader carries the id of an edit in the requests that belong to it.
const EditHeader = "X-Kubendt-Edit"

// Of the routes an editor may use, the ones that do not wait for the edit of
// another: they change nothing, or are the edit's own.
var passDuringEdit = map[string]bool{
	"POST /network/diff-network/:namespace": true,
	"POST /network/undo-conf/:namespace":    true,
	"GET /network/image/:namespace":         true,
	"POST /namespaces/edit/:namespace":      true,
	"PUT /namespaces/edit/:namespace":       true,
	"DELETE /namespaces/edit/:namespace":    true,
}

// The owner's routes that do wait. Sharing the namespace is not one.
var ownerWaitsForEdit = map[string]bool{
	"DELETE /network/clear-topology/:namespace": true,
	"DELETE /namespaces/:namespace":             true,
}

// WaitsForEdit says whether a route is refused while someone edits the lab.
func WaitsForEdit(method, pattern string) bool {
	perm, _ := RoutePermission(method, pattern)
	route := method + " " + pattern
	return (perm == auth.PermEdit && !passDuringEdit[route]) || ownerWaitsForEdit[route]
}

// currentEdit reads the edit of a lab, a variable for the tests.
var currentEdit = helpers.CurrentEdit

// RequireNoOtherEdit refuses what changes a lab that someone else is editing,
// whoever asks. It goes after RequireAccess.
func RequireNoOtherEdit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if pattern := c.FullPath(); WaitsForEdit(c.Request.Method, pattern) {
			if namespace, ok := namespaceOfRequest(c, pattern); ok && namespace != "" && editRefused(c, namespace) {
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

// editRefused answers a request that would change a lab in the middle of an
// edit that is not its own. One of an edit that is over is refused too, though
// nobody edits now: it was drawn on a lab another may have changed since.
func editRefused(c *gin.Context, namespace string) bool {
	id := c.GetHeader(EditHeader)
	edit, err := currentEdit(namespace)
	switch {
	case err != nil:
		applog.Errorf("Could not read who edits '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read whether someone is editing this lab"})
	case edit != nil && edit.ID == id, edit == nil && id == "":
		return false
	case id != "":
		writeEditLost(c)
	default:
		writeBeingEdited(c, edit)
	}
	return true
}

func writeBeingEdited(c *gin.Context, edit *helpers.EditLock) {
	who := "Someone"
	if edit.By != "" {
		who = "'" + edit.By + "'"
	}
	c.JSON(http.StatusConflict, gin.H{"error": who + " is editing this lab, what changes it waits until the edit ends", "code": "BEING_EDITED",
		"edited_by": edit.By, "started_at": edit.StartedAt})
}

func writeEditLost(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{"error": "This edit is over: it went too long without being kept, or someone ended it", "code": "EDIT_LOST"})
}

// OpenEdit starts an edit of the lab and answers the id its requests carry.
func OpenEdit(c *gin.Context) {
	namespace := c.Param("namespace")
	if namespaceRefused(c, namespace) {
		return
	}
	by := ""
	if p := PrincipalOf(c); p != nil {
		by = p.Identity
	}
	edit, opened, err := helpers.OpenEdit(namespace, by)
	if err != nil {
		applog.Errorf("Could not open an edit of '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not open the edit"})
		return
	}
	if !opened {
		writeBeingEdited(c, edit)
		return
	}
	// Read once the edit is there, as an operation reads the edit once it has
	// its lock, so of two that start together one sees the other.
	lock, err := helpers.GetNamespaceOperationLock(namespace)
	if err != nil || lock != nil {
		if _, endErr := helpers.EndEdit(namespace, edit.ID); endErr != nil {
			applog.Warnf("Could not take back the edit of '%s': %v", namespace, endErr)
		}
		if err != nil {
			applog.Errorf("Could not read the operation lock of '%s': %v", namespace, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read the operation in progress"})
			return
		}
		writeOperationLockConflict(c, namespace, lock)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": edit.ID, "by": edit.By, "started_at": edit.StartedAt, "expires_in_seconds": helpers.EditLeaseSeconds})
}

// KeepEdit is the browser's word that the edit goes on.
func KeepEdit(c *gin.Context) {
	namespace := c.Param("namespace")
	id := c.GetHeader(EditHeader)
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The " + EditHeader + " header names the edit to keep"})
		return
	}
	kept, err := helpers.KeepEdit(namespace, id)
	switch {
	case err != nil:
		applog.Errorf("Could not keep the edit of '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not keep the edit"})
	case !kept:
		writeEditLost(c)
	default:
		c.JSON(http.StatusOK, gin.H{"expires_in_seconds": helpers.EditLeaseSeconds})
	}
}

// EndEdit ends the edit the header names, and only that one. With no header it
// ends whichever is in course, for whoever may.
func EndEdit(c *gin.Context) {
	namespace := c.Param("namespace")
	id := c.GetHeader(EditHeader)
	if id == "" {
		edit, err := currentEdit(namespace)
		if err != nil {
			applog.Errorf("Could not read who edits '%s': %v", namespace, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read whether someone is editing this lab"})
			return
		}
		if edit == nil {
			c.JSON(http.StatusOK, gin.H{"ended": false})
			return
		}
		may, err := mayEndEdit(c, namespace, edit)
		if err != nil {
			applog.Errorf("Could not read the access to '%s': %v", namespace, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read who may end this edit"})
			return
		}
		if !may {
			c.JSON(http.StatusForbidden, gin.H{"error": "Only who opened it, the namespace's owner or an admin ends this edit", "code": "FORBIDDEN"})
			return
		}
		id = edit.ID
		applog.Infof("The edit of '%s' by '%s' is ended from outside it", namespace, edit.By)
	}
	ended, err := helpers.EndEdit(namespace, id)
	if err != nil {
		applog.Errorf("Could not end the edit of '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not end the edit"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ended": ended})
}

// editShown is the edit in course as the pages show it, nil when there is none
// or it cannot be read.
func editShown(c *gin.Context, namespace string) gin.H {
	edit, err := currentEdit(namespace)
	if err != nil {
		applog.Warnf("Could not read who edits '%s': %v", namespace, err)
	}
	if err != nil || edit == nil {
		return nil
	}
	may, err := mayEndEdit(c, namespace, edit)
	if err != nil {
		applog.Warnf("Could not read the access to '%s': %v", namespace, err)
	}
	return gin.H{"by": edit.By, "started_at": edit.StartedAt, "may_end": may}
}

// mayEndEdit says whether the request's account ends an edit from outside it:
// its own, or any in a namespace it owns.
func mayEndEdit(c *gin.Context, namespace string, edit *helpers.EditLock) (bool, error) {
	if !auth.Enabled() {
		return true, nil
	}
	p := PrincipalOf(c)
	if p == nil {
		return false, nil
	}
	if p.Identity == edit.By || p.IsAdmin() {
		return true, nil
	}
	level, err := levelFor(namespace, p)
	return auth.LevelGrants(level, auth.PermOwn), err
}
