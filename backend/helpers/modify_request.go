package helpers

import "kubendt/types"

// ModifyRequest is the body of a modify, which the difference between a lab
// and a topology is told as too. Positions are merged per pod, which is how a
// new node gets its spot.
type ModifyRequest struct {
	Add       ModifyAdd                     `json:"add,omitzero"`
	Delete    ModifyDelete                  `json:"delete,omitzero"`
	Update    ModifyUpdate                  `json:"update,omitzero"`
	Scale     []types.ScaleSpec             `json:"scale,omitempty"`
	Positions map[string]types.NodePosition `json:"positions,omitempty"`
}

// ModifyAdd is what a modify adds: nodes and links as the deploy takes them,
// and annotations drawn on the graph, replacing one with the same id.
type ModifyAdd struct {
	Nodes       []types.NodeSpec   `json:"nodes,omitempty"`
	Links       []types.LinkSpec   `json:"links,omitempty"`
	Annotations []types.Annotation `json:"annotations,omitempty"`
}

type ModifyDelete struct {
	Nodes       []string         `json:"nodes,omitempty"`
	Links       []types.LinkSpec `json:"links,omitempty"`
	Annotations []string         `json:"annotations,omitempty"`
}

// ModifyUpdate is what a modify changes where it is.
type ModifyUpdate struct {
	Nodes []NodeUpdate `json:"nodes,omitempty"`
	Links []LinkUpdate `json:"links,omitempty"`
}

func (r ModifyRequest) HasAdd() bool    { return len(r.Add.Nodes) > 0 || len(r.Add.Links) > 0 }
func (r ModifyRequest) HasDelete() bool { return len(r.Delete.Nodes) > 0 || len(r.Delete.Links) > 0 }

// ChangesLab says whether it touches more than the picture of the graph.
func (r ModifyRequest) ChangesLab() bool {
	return r.HasAdd() || r.HasDelete() || len(r.Update.Nodes) > 0 || len(r.Update.Links) > 0 || len(r.Scale) > 0
}

func (r ModifyRequest) ChangesLayout() bool {
	return len(r.Add.Annotations) > 0 || len(r.Delete.Annotations) > 0 || len(r.Positions) > 0
}

// Empty says whether it asks for nothing.
func (r ModifyRequest) Empty() bool { return !r.ChangesLab() && !r.ChangesLayout() }
