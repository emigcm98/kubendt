// pkg/handlers/drivers.go
package handlers

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"kubendt/actions"
	drivers_meta "kubendt/drivers/meta"
	helpers "kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
)

type ParamInfo struct {
	Name     string `json:"name" example:"cidr"`
	Type     string `json:"type" example:"cidr"`
	Required bool   `json:"required"`
	// Choices is the closed set the value comes from, on this driver.
	Choices []string `json:"choices,omitempty" example:"broadcast,point-to-point"`
	// Min and Max bound a number, and each number of a list.
	Min *int `json:"min,omitempty" example:"1"`
	Max *int `json:"max,omitempty" example:"65535"`
	// Hint is a line on what the value means.
	Hint string `json:"hint,omitempty" example:"seconds"`
}

type MethodInfo struct {
	Name   string      `json:"name"`
	Label  string      `json:"label"`
	Params []ParamInfo `json:"params"`
	// Undo is the action that takes this one back on this driver, absent
	// when it is replaced and never removed. IsUndo marks the ones that undo.
	Undo   string `json:"undo,omitempty" example:"remove_ip"`
	IsUndo bool   `json:"is_undo,omitempty"`
	// What the action resolves to for sample parameters, when the driver
	// plans without a pod.
	Example *ActionExampleInfo `json:"example,omitempty"`
}

type ActionExampleInfo struct {
	Params   map[string]any `json:"params"`
	Commands []string       `json:"commands"`
}

// FamilyInfo is the family a capability is listed under.
type FamilyInfo struct {
	ID    string `json:"id" example:"routing"`
	Label string `json:"label" example:"Routing protocols"`
}

type CapabilityInfo struct {
	ID          string                 `json:"id"`
	Family      FamilyInfo             `json:"family"`
	Label       string                 `json:"label"`
	Description string                 `json:"description"`
	Methods     []MethodInfo           `json:"methods"`
	Inspections []types.InspectionInfo `json:"inspections"`
	// Universal capabilities (tc, custom) run on any pod outside the driver;
	// they are listed with every driver but are not what the driver offers.
	Universal bool `json:"universal,omitempty"`
}

// InterfaceNameConstraintsInfo is the wire DTO for a driver's pod-side
// interface naming rules. Mirrors drivers_meta.InterfaceNameConstraints, but
// serialises the regexp as its source string for the JSON consumer.
type InterfaceNameConstraintsInfo struct {
	Pattern      string   `json:"pattern"`
	PatternHuman string   `json:"patternHuman"`
	Reserved     []string `json:"reserved"`
	// How the driver names its Nth interface, when not ethN: "Gi0-0-0-%d".
	Template string `json:"template,omitempty"`
	First    int    `json:"first,omitempty"`
}

// interfaceNaming is a driver's naming rules as the API gives them, nil for
// a driver that has none.
func interfaceNaming(c *drivers_meta.InterfaceNameConstraints) *InterfaceNameConstraintsInfo {
	if c == nil {
		return nil
	}
	pattern := ""
	if c.Pattern != nil {
		pattern = c.Pattern.String()
	}
	return &InterfaceNameConstraintsInfo{
		Pattern: pattern, PatternHuman: c.PatternHuman, Reserved: append([]string{}, c.Reserved...),
		Template: c.Template, First: c.First,
	}
}

type DriverWithCapabilities struct {
	Name                     string                        `json:"name"`
	Type                     string                        `json:"type"`
	Executor                 string                        `json:"executor"`
	IsDefault                bool                          `json:"isDefault"`
	Capabilities             []CapabilityInfo              `json:"capabilities"`
	InterfaceNameConstraints *InterfaceNameConstraintsInfo `json:"interfaceNameConstraints,omitempty"`
	// The tools the driver's nodes offer: trace and iperf through the toolbox
	// for a container node, what a guest VM driver declares.
	Tools []string `json:"tools"`
	// The images the driver was tried with; a node on another one deploys
	// with an image_untested warning. Empty for a driver that takes any.
	KnownImages []string `json:"knownImages"`
	// For a driver whose image each site builds: the folder of the repository
	// it is built from, and whose software it is.
	ImageSource *ImageSourceInfo `json:"imageSource,omitempty"`
	// The shells its nodes open: the pod shell, the serial console of a
	// guest VM and what the driver declares.
	Shells []ShellInfo `json:"shells"`
	// Names kept from an earlier version that resolve to this driver.
	Aliases []string `json:"aliases"`
}

type ImageSourceInfo struct {
	Built string `json:"built,omitempty"`
	Terms string `json:"terms,omitempty"`
}

type ShellInfo struct {
	Mode  string `json:"mode"`
	Label string `json:"label"`
}

type DriverOperationHistoryEntry struct {
	ID         int64             `json:"id"`
	PodName    string            `json:"pod_name"`
	DriverType string            `json:"driver_type"`
	ActionType string            `json:"action_type"`
	ExecutedAt string            `json:"executed_at"`
	Action     types.ActionEntry `json:"action"`
	Commands   []string          `json:"commands,omitempty"`
	// Undo is the action that takes the row back from the node, absent when
	// nothing does: such a row goes by being forgotten and its pod made again.
	Undo *types.ActionEntry `json:"undo,omitempty"`
	// Takes is the other rows that leave with this one.
	Takes []int64 `json:"takes,omitempty"`
	// UndoStays says the undo is kept as a row: the state would come back by itself.
	UndoStays bool `json:"undo_stays,omitempty"`
}

// historyCommands is what an action of the history runs on its pod, nil when
// it no longer plans.
func historyCommands(namespace, podName string, driver any, action types.ActionEntry) []string {
	_, commands, err := helpers.ResolveDriverExecutionPlanForPod(namespace, podName, driver, action)
	if err != nil || len(commands) == 0 {
		return nil
	}
	output := make([]string, 0, len(commands))
	for _, cmd := range commands {
		output = append(output, strings.Join(cmd, " "))
	}
	return output
}

// buildDriverOperationHistoryEntries is the rows as the API gives them: each
// with the commands it runs and how it is taken away, read on its pod's
// driver and on the rows of that pod. A pod with no driver to ask says
// neither.
func buildDriverOperationHistoryEntries(namespace string, ops []helpers.PersistedDriverOperation) []DriverOperationHistoryEntry {
	type pod struct {
		driver  any
		history *helpers.PodHistory
	}
	byPod := map[string][]helpers.PersistedDriverOperation{}
	for _, op := range ops {
		byPod[op.PodName] = append(byPod[op.PodName], op)
	}
	pods := map[string]pod{}
	links := helpers.DeclaredAddresses(namespace)
	for name, driver := range helpers.DriversForPods(namespace, slices.Collect(maps.Keys(byPod))) {
		pods[name] = pod{driver: driver, history: helpers.DryHistory(namespace, name, byPod[name], driver).WithLinks(links)}
	}
	entries := make([]DriverOperationHistoryEntry, 0, len(ops))
	for _, op := range ops {
		actionType := op.ActionType
		if actionType == "" {
			actionType = op.Action.Type
		}
		entry := DriverOperationHistoryEntry{
			ID:         op.ID,
			PodName:    op.PodName,
			DriverType: op.DriverType,
			ActionType: actionType,
			ExecutedAt: op.ExecutedAt,
			Action:     op.Action,
		}
		if p, ok := pods[op.PodName]; ok {
			entry.Commands = historyCommands(namespace, op.PodName, p.driver, op.Action)
			removal := p.history.Removal(p.driver, helpers.HistoryDriverType(p.driver), op)
			entry.Undo, entry.Takes, entry.UndoStays = removal.Undo, removal.Takes, removal.UndoStays
		}
		entries = append(entries, entry)
	}
	return entries
}

func driverCapsToResponse(d helpers.DriverCaps) DriverWithCapabilities {
	caps := make([]CapabilityInfo, 0, len(d.Capabilities))
	for _, cd := range d.Capabilities {
		methods := make([]MethodInfo, 0, len(cd.Actions))
		for _, act := range cd.Actions {
			params := make([]ParamInfo, 0, len(act.Params))
			for _, p := range act.Params {
				info := ParamInfo{Name: p.Name, Type: string(p.Kind), Required: p.Required, Choices: p.ChoicesFor(d.Driver), Hint: p.Hint}
				if p.Kind == actions.KindAddressFamily {
					info.Choices = []string{"4", "6"}
				}
				if p.Ranged {
					info.Min, info.Max = &p.Min, &p.Max
				}
				params = append(params, info)
			}
			m := MethodInfo{Name: act.Type, Label: act.Label, Params: params, IsUndo: act.Clears}
			if undo, ok := actions.Lookup(act.UndoType()); ok && undo.Supports(d.Driver) {
				m.Undo = undo.Type
			}
			if ex, ok := d.Examples[act.Type]; ok {
				m.Example = &ActionExampleInfo{Params: ex.Params, Commands: ex.Commands}
			}
			methods = append(methods, m)
		}
		inspections := make([]types.InspectionInfo, 0, len(cd.Inspections))
		for _, in := range cd.Inspections {
			inspections = append(inspections, types.InspectionInfo{ID: in.ID, Label: in.Label, Capability: in.Capability, Columns: columnsInfo(in.Columns)})
		}
		universal := len(cd.Actions) > 0 && cd.Actions[0].Universal
		caps = append(caps, CapabilityInfo{
			ID:          cd.ID,
			Family:      FamilyInfo{ID: cd.Family.ID, Label: cd.Family.Label},
			Label:       cd.Label,
			Description: cd.Description,
			Methods:     methods,
			Inspections: inspections,
			Universal:   universal,
		})
	}

	constraints := interfaceNaming(d.InterfaceNameConstraints)

	shells := make([]ShellInfo, 0, len(d.Shells))
	for _, s := range d.Shells {
		shells = append(shells, ShellInfo{Mode: s.Mode, Label: s.Label})
	}

	var source *ImageSourceInfo
	if d.ImageSource != nil {
		source = &ImageSourceInfo{Built: d.ImageSource.Built, Terms: d.ImageSource.Terms}
	}

	return DriverWithCapabilities{
		Name:                     d.Name,
		Type:                     d.Type,
		Executor:                 d.Executor,
		IsDefault:                d.IsDefault,
		Capabilities:             caps,
		InterfaceNameConstraints: constraints,
		Tools:                    d.Tools,
		KnownImages:              append([]string{}, d.KnownImages...),
		ImageSource:              source,
		Shells:                   shells,
		Aliases:                  append([]string{}, d.Aliases...),
	}
}

// GET /drivers/: every driver with its capabilities, and the families the
// capabilities are listed under, in the order a listing shows them.
func GetDrivers(c *gin.Context) {
	all, err := helpers.ListAllDriversCaps()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	resp := make([]DriverWithCapabilities, 0, len(all))
	for _, d := range all {
		resp = append(resp, driverCapsToResponse(d))
	}

	families := make([]FamilyInfo, 0, len(actions.Families))
	for _, f := range actions.Families {
		families = append(families, FamilyInfo{ID: f.ID, Label: f.Label})
	}
	c.JSON(http.StatusOK, gin.H{"drivers": resp, "families": families})
}

// GET /drivers/:driver  -> full driver info (same per-item shape as GET /drivers/).
func GetDriver(c *gin.Context) {
	name := c.Param("driver")

	dc, err := helpers.ResolveDriverCaps(name)
	if err != nil {
		if err.Error() == `driver "`+name+`" not registered` {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, driverCapsToResponse(dc))
}

// GET /drivers/history/:namespace/:podName  -> persisted operations for one pod
func GetPodDriverOperationHistory(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")

	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ops, err := helpers.ListDriverOperationsForPod(namespace, podName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesSecrets(c, namespace) {
		ops = helpers.HideHistorySecrets(ops)
	}
	entries := buildDriverOperationHistoryEntries(namespace, ops)

	c.JSON(http.StatusOK, gin.H{
		"namespace":  namespace,
		"pod":        podName,
		"operations": entries,
	})
}

// GET /drivers/history/:namespace  -> persisted operations for all pods in namespace
func GetNamespaceDriverOperationHistory(c *gin.Context) {
	namespace := c.Param("namespace")

	ops, err := helpers.ListDriverOperationsForNamespace(namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !seesSecrets(c, namespace) {
		ops = helpers.HideHistorySecrets(ops)
	}
	c.JSON(http.StatusOK, gin.H{
		"namespace":  namespace,
		"operations": buildDriverOperationHistoryEntries(namespace, ops),
	})
}

// DELETE /drivers/history/:id  -> delete one persisted operation by operation ID
func DeleteDriverOperationHistory(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.ParseInt(idParam, 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid operation id"})
		return
	}

	err = helpers.DeleteDriverOperationHistoryByID(id)
	if err != nil {
		if errors.Is(err, helpers.ErrOperationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "operation not found"})
			return
		}
		if errors.Is(err, helpers.ErrOperationAmbiguous) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error() + ". Delete it by its pod, DELETE /drivers/history/namespace/{namespace}/pod/{pod}/{id}", "code": "HISTORY_ID_AMBIGUOUS"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "operation deleted", "id": id})
}

// DELETE /drivers/history/namespace/:namespace/pod/:podName/:id  -> delete one persisted operation of a pod
func DeletePodDriverOperationHistoryEntry(c *gin.Context) {
	namespace := c.Param("namespace")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid operation id"})
		return
	}
	podName, err := helpers.ResolvePodReference(namespace, c.Param("podName"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.DeletePodDriverOperation(namespace, podName, id); err != nil {
		if errors.Is(err, helpers.ErrOperationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "operation not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "operation deleted", "namespace": namespace, "pod": podName, "id": id})
}

// DELETE /drivers/history/namespace/:namespace/pod/:podName  -> delete persisted operations for one pod
func DeletePodDriverOperationHistory(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")

	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := helpers.DeleteDriverOperationHistoryForPod(namespace, podName); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":   "pod history deleted",
		"namespace": namespace,
		"pod":       podName,
	})
}

// DELETE /drivers/history/namespace/:namespace  -> delete persisted operations for all pods in namespace
func DeleteNamespaceDriverOperationHistory(c *gin.Context) {
	namespace := c.Param("namespace")

	if err := helpers.DeleteNamespaceDriverOperationHistory(namespace); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":   "namespace history deleted",
		"namespace": namespace,
	})
}
