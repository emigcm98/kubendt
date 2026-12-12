package capabilities

import (
	"fmt"

	"kubendt/types"
)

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

// redistribution checks the metric of a redistribute action against the
// range of its protocol. Only OSPF tells two types of external route.
func redistribution(a types.ActionEntry, source string, minMetric, maxMetric int64, typed bool) (Redistribution, error) {
	if a.Metric != nil && (int64(*a.Metric) < minMetric || int64(*a.Metric) > maxMetric) {
		return Redistribution{}, fmt.Errorf("%s: metric must be between %d and %d, got %d", a.Type, minMetric, maxMetric, *a.Metric)
	}
	r := Redistribution{Source: source, Metric: a.Metric}
	if typed {
		if a.MetricType < 0 || a.MetricType > 2 {
			return Redistribution{}, fmt.Errorf("%s: metric_type must be 1 or 2, got %d", a.Type, a.MetricType)
		}
		r.MetricType = a.MetricType
	}
	return r, nil
}
