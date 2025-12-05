package observability

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

var (
	ErrConfigNil          = errors.New("tracer config cannot be nil")
	ErrConfigServiceName  = errors.New("service name is required")
	ErrConfigCollectorURL = errors.New("collector URL is required")
)

type TracerError struct {
	Op  string
	Err error
}

func (e *TracerError) Error() string {
	return fmt.Sprintf("tracer: %s: %v", e.Op, e.Err)
}

func (e *TracerError) Unwrap() error {
	return e.Err
}

type TracerProviderShutdown func(ctx context.Context) error
type TracerConfig struct {
	ServiceName    string
	ServiceVersion string
	Environment    string
	CollectorURL   string
	SamplingRatio  float64
	Insecure       bool
	Timeout        time.Duration
	Attributes     map[string]string
}

func InitTracerProvider(ctx context.Context, config *TracerConfig) (TracerProviderShutdown, error) {
	if config == nil {
		return nil, &TracerError{Op: "InitTracerProvider", Err: ErrConfigNil}
	}

	if config.ServiceName == "" {
		return nil, &TracerError{Op: "InitTracerProvider", Err: ErrConfigServiceName}
	}

	if config.CollectorURL == "" {
		return nil, &TracerError{Op: "InitTracerProvider", Err: ErrConfigCollectorURL}
	}

	res, err := createResource(ctx, config)
	if err != nil {
		return nil, &TracerError{Op: "createResource", Err: err}
	}

	traceExporter, err := createTraceExporter(ctx, config)
	if err != nil {
		return nil, &TracerError{Op: "createTraceExporter", Err: err}
	}

	tracerProvider := createTracerProvider(res, traceExporter, config)

	otel.SetTracerProvider(tracerProvider)
	otel.SetTextMapPropagator(createPropagator())

	return tracerProvider.Shutdown, nil
}

func createResource(ctx context.Context, config *TracerConfig) (*resource.Resource, error) {
	attributes := []resource.Option{
		resource.WithAttributes(
			semconv.ServiceName(config.ServiceName),
			semconv.ServiceVersion(config.ServiceVersion),
		),
	}

	if config.Environment != "" {
		attributes = append(attributes, resource.WithAttributes(
			semconv.DeploymentEnvironment(config.Environment),
		))
	}

	customAttrs := make([]attribute.KeyValue, 0, len(config.Attributes))
	for key, value := range config.Attributes {
		customAttrs = append(customAttrs, attribute.String(key, value))
	}

	if len(customAttrs) > 0 {
		attributes = append(attributes, resource.WithAttributes(customAttrs...))
	}

	return resource.New(ctx, attributes...)
}

func createTraceExporter(ctx context.Context, config *TracerConfig) (sdktrace.SpanExporter, error) {
	ctx, cancel := context.WithTimeout(ctx, config.Timeout)
	defer cancel()

	dialOptions := []grpc.DialOption{}
	if config.Insecure {
		dialOptions = append(dialOptions, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}

	conn, err := grpc.NewClient(config.CollectorURL, dialOptions...)
	if err != nil {
		return nil, &TracerError{Op: "grpc.NewClient", Err: err}
	}

	return otlptracegrpc.New(ctx, otlptracegrpc.WithGRPCConn(conn))
}

func createTracerProvider(res *resource.Resource, exporter sdktrace.SpanExporter, config *TracerConfig) *sdktrace.TracerProvider {
	sampler := sdktrace.ParentBased(
		sdktrace.TraceIDRatioBased(config.SamplingRatio),
	)

	bsp := sdktrace.NewBatchSpanProcessor(exporter)

	return sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sampler),
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(bsp),
	)
}

func createPropagator() propagation.TextMapPropagator {
	return propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	)
}
