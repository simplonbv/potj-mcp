package metrics

import (
	"context"
	"errors"
	"net"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const meterName = "promptsonthejob.nl/mcp"

// NewDurationHistogram returns a histogram of durations in seconds. It uses the
// global meter provider, so call it after that is set.
func NewDurationHistogram(name, description string, buckets ...float64) metric.Float64Histogram {
	histogram, err := otel.Meter(meterName).Float64Histogram(name,
		metric.WithDescription(description),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(buckets...))
	if err != nil {
		otel.Handle(err)
	}
	return histogram
}

// NewCounter returns a counter. It uses the global meter provider, so call it
// after that is set.
func NewCounter(name, description string) metric.Int64Counter {
	counter, err := otel.Meter(meterName).Int64Counter(name, metric.WithDescription(description))
	if err != nil {
		otel.Handle(err)
	}
	return counter
}

// ErrorType returns the value of the error.type attribute for err: "timeout",
// "canceled" or, for all other errors, "_OTHER".
func ErrorType(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	}
	return semconv.ErrorTypeOther.Value.AsString()
}
