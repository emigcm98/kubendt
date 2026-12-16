package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ExposePodPort opens a port of a pod on the workers.
func ExposePodPort(c *gin.Context) {
	namespace := c.Param("namespace")
	// Only a lab's pods: a Service on any other namespace's is not ours to make.
	if err := helpers.ValidateNamespaceEnabled(namespace); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	podName, err := helpers.ResolvePodReference(namespace, c.Param("podName"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var req types.ExposeSpec
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	specs, err := helpers.NormalizeExpose([]types.ExposeSpec{req})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(c.Request.Context(), podName, metav1.GetOptions{})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pod " + podName + " not found"})
		return
	}
	// One more only if it is not open already.
	extra := 1
	if open, err := helpers.ExposedPorts(namespace); err == nil {
		for _, p := range open[podName] {
			if p.Port == specs[0].Port && p.Protocol == specs[0].Protocol {
				extra = 0
			}
		}
	}
	if err := mayExpose(c); err != nil {
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "EXPOSE_REFUSED"})
		return
	}
	if err := helpers.CheckExposeQuota(namespace, extra); err != nil {
		if errors.Is(err, helpers.ErrQuotaExceeded) {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "QUOTA_EXCEEDED"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	out, err := helpers.ExposePort(namespace, podName, specs[0].Port, specs[0].Protocol)
	if err != nil {
		applog.Errorf("%v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	out.Host = pod.Status.HostIP
	applog.Infof("Port %d/%s of %s/%s exposed on port %d of the workers", out.Port, out.Protocol, namespace, podName, out.NodePort)
	c.JSON(http.StatusOK, out)
}

// UnexposePodPort closes a port of a pod opened on the workers.
func UnexposePodPort(c *gin.Context) {
	namespace := c.Param("namespace")
	podName, err := helpers.ResolvePodReference(namespace, c.Param("podName"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	port, err := strconv.Atoi(c.Param("port"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "port is not a number"})
		return
	}
	if err := helpers.UnexposePort(namespace, podName, port, c.Query("protocol")); err != nil {
		applog.Errorf("%v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	applog.Infof("Port %d of %s/%s closed on the workers", port, namespace, podName)
	c.JSON(http.StatusOK, gin.H{"message": "port closed"})
}

// mayEdit says whether the request's account may edit the namespace.
func mayEdit(c *gin.Context, namespace string) bool {
	p := PrincipalOf(c)
	if !auth.Enabled() || p == nil || p.GrantsPlatform(auth.PermEdit) {
		return true
	}
	level, err := levelFor(namespace, p)
	return err == nil && auth.LevelGrants(level, auth.PermEdit)
}
