package capabilities

import "kubendt/types"

// Redistribution is a route source taken into a protocol and the metric its
// routes get there. A driver renders it whole, so a metric left out of a
// second call goes. MetricType is OSPF's external type, 0 for the default.
type Redistribution struct {
	Source     string
	Metric     *int
	MetricType int
}

// The metric ranges FRR and VyOS both take.
const (
	maxOSPFMetric int64 = 1<<24 - 2
	maxRIPMetric  int64 = 16
	maxISISMetric int64 = 1<<24 - 1
)

// redistribution is what a redistribute action asks for. Only OSPF tells two
// types of external route.
func redistribution(a types.ActionEntry, typed bool) Redistribution {
	r := Redistribution{Source: a.Redistribute, Metric: a.Metric}
	if typed {
		r.MetricType = a.MetricType
	}
	return r
}
