// Package metricstest lets tests check the metrics the code under test records.
package metricstest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Reader reads recorded metrics.
type Reader struct {
	reader *sdkmetric.ManualReader
}

// New replaces the global meter provider during a test. Call it before the code
// under test creates its instruments, and not in parallel tests.
func New(t *testing.T) Reader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(previous) })
	return Reader{reader}
}

// Counts returns how often each set of attributes was recorded for a histogram
// or counter. The keys look like "a=1,b=2", sorted by attribute name.
func (r Reader) Counts(t *testing.T, name string) map[string]int {
	t.Helper()
	var data metricdata.ResourceMetrics
	require.NoError(t, r.reader.Collect(context.Background(), &data))
	counts := map[string]int{}
	add := func(attributes attribute.Set, n int) {
		counts[attributes.Encoded(attribute.DefaultEncoder())] += n
	}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}
			switch d := m.Data.(type) {
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					add(p.Attributes, int(p.Count))
				}
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					add(p.Attributes, int(p.Value))
				}
			default:
				require.Failf(t, "unsupported metric", "%s is a %T", name, d)
			}
		}
	}
	return counts
}
