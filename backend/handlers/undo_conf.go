package handlers

import (
	"encoding/json"
	"net/http"

	"kubendt/applog"
	helpers "kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
)

// UndoConfRequest names rows of the namespace's histories, each by its pod
// and its id there, and whether it is to go by a restart.
type UndoConfRequest struct {
	Rows []helpers.RowAsk `json:"rows"`
}

// UndoConfResponse is what taking those rows away comes to.
type UndoConfResponse struct {
	Namespace string `json:"namespace"`
	helpers.UndoPlan
	// Configure is the request for POST /network/configure with the undos.
	Configure types.ConfigureNetworkRequest `json:"configure"`
}

// UndoConf answers how rows of the history are taken away from their nodes:
// the configure request with their undos, the rows that only go by being
// forgotten with the pods to make again, and what else leaves. It changes
// nothing.
// POST /network/undo-conf/:namespace
func UndoConf(c *gin.Context) {
	namespace := c.Param("namespace")
	var req UndoConfRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Rows) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rows names no row of the history"})
		return
	}
	// A plan is a configure to send, and that is refused there. A namespace
	// that cannot be read is said next.
	if on, err := configurationOn(namespace); err == nil && !on {
		applog.Warnf("%s: %v", namespace, helpers.ErrConfigurationOff)
		c.JSON(http.StatusForbidden, gin.H{"error": helpers.ErrConfigurationOff.Error() + ". Its owner can turn it on", "code": "CONFIGURATION_OFF"})
		return
	}
	if namespaceRefused(c, namespace) {
		return
	}
	plan, err := helpers.PlanUndo(namespace, req.Rows, func(pod string) (any, error) {
		return helpers.GetDriverForPod(namespace, pod)
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, UndoConfResponse{Namespace: namespace, UndoPlan: plan, Configure: types.ConfigureNetworkRequest{Targets: plan.Configure}})
}
