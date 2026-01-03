package observability

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/sdk/metric"
)

type MeterProviderShutdown func(ctx context.Context) error

func InitMeterProvider(ctx context.Context, config *TracerConfig) (http.Handler, MeterProviderShutdown, error) {
	exporter, err := prometheus.New()
	if err != nil {
		return nil, nil, &TracerError{Op: "prometheus.New", Err: err}
	}

	res, err := createResource(ctx, config)
	if err != nil {
		return nil, nil, &TracerError{Op: "createResource", Err: err}
	}

	provider := metric.NewMeterProvider(
		metric.WithReader(exporter),
		metric.WithResource(res),
	)

	otel.SetMeterProvider(provider)

	return promhttp.Handler(), provider.Shutdown, nil
}
