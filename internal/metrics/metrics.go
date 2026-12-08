// Package metrics collects OpenTelemetry metrics and serves them in the
// Prometheus format.
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const serviceName = "potj-mcp"

// New returns a meter provider that includes the metrics of the Go runtime,
// and a handler that serves everything the provider collects.
func New() (*sdkmetric.MeterProvider, http.Handler, error) {
	// The environment (OTEL_SERVICE_NAME, OTEL_RESOURCE_ATTRIBUTES) comes last,
	// so it wins.
	res, err := resource.Merge(
		resource.NewSchemaless(semconv.ServiceName(serviceName)), resource.Environment())
	if err != nil {
		return nil, nil, err
	}
	registry := prometheus.NewRegistry()
	exporter, err := otelprometheus.New(
		otelprometheus.WithRegisterer(registry),
		otelprometheus.WithoutScopeInfo(),
		otelprometheus.WithProducer(runtime.NewProducer()),
	)
	if err != nil {
		return nil, nil, err
	}
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(exporter), sdkmetric.WithResource(res))
	if err := runtime.Start(runtime.WithMeterProvider(provider)); err != nil {
		return nil, nil, err
	}
	return provider, promhttp.HandlerFor(registry, promhttp.HandlerOpts{}), nil
}
