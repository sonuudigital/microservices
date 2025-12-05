package observability_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sonuudigital/microservices/shared/observability"
	"github.com/stretchr/testify/assert"
)

const (
	testServiceName    = "test-service"
	testServiceVersion = "1.0.0"
	testEnvironment    = "test"
	testCollectorURL   = "localhost:4317"
	testTimeout        = 5 * time.Second
)

func TestInitTracerProvider(t *testing.T) {
	tests := []struct {
		name          string
		config        *observability.TracerConfig
		expectedError error
	}{
		{
			name:          "NilConfig",
			config:        nil,
			expectedError: observability.ErrConfigNil,
		},
		{
			name: "MissingServiceName",
			config: &observability.TracerConfig{
				ServiceName:    "",
				ServiceVersion: testServiceVersion,
				CollectorURL:   testCollectorURL,
				SamplingRatio:  1.0,
				Insecure:       true,
				Timeout:        testTimeout,
			},
			expectedError: observability.ErrConfigServiceName,
		},
		{
			name: "MissingCollectorURL",
			config: &observability.TracerConfig{
				ServiceName:    testServiceName,
				ServiceVersion: testServiceVersion,
				CollectorURL:   "",
				SamplingRatio:  1.0,
				Insecure:       true,
				Timeout:        testTimeout,
			},
			expectedError: observability.ErrConfigCollectorURL,
		},
		{
			name: "Success",
			config: &observability.TracerConfig{
				ServiceName:    testServiceName,
				ServiceVersion: testServiceVersion,
				Environment:    testEnvironment,
				CollectorURL:   testCollectorURL,
				SamplingRatio:  1.0,
				Insecure:       true,
				Timeout:        testTimeout,
				Attributes: map[string]string{
					"team":   "platform",
					"region": "us-east-1",
				},
			},
			expectedError: nil,
		},
		{
			name: "SuccessWithoutEnvironment",
			config: &observability.TracerConfig{
				ServiceName:    testServiceName,
				ServiceVersion: testServiceVersion,
				CollectorURL:   testCollectorURL,
				SamplingRatio:  0.5,
				Insecure:       true,
				Timeout:        testTimeout,
			},
			expectedError: nil,
		},
		{
			name: "SuccessWithoutAttributes",
			config: &observability.TracerConfig{
				ServiceName:    testServiceName,
				ServiceVersion: testServiceVersion,
				Environment:    testEnvironment,
				CollectorURL:   testCollectorURL,
				SamplingRatio:  0.1,
				Insecure:       true,
				Timeout:        testTimeout,
			},
			expectedError: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			shutdown, err := observability.InitTracerProvider(ctx, tt.config)

			if tt.expectedError != nil {
				assert.Error(t, err)
				assert.True(t, errors.Is(err, tt.expectedError),
					"expected error to wrap %v, got %v", tt.expectedError, err)
				assert.Nil(t, shutdown)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, shutdown)

				if shutdown != nil {
					shutdownErr := shutdown(ctx)
					assert.NoError(t, shutdownErr)
				}
			}
		})
	}
}

func TestInitTracerProviderWithInvalidCollector(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	config := &observability.TracerConfig{
		ServiceName:    testServiceName,
		ServiceVersion: testServiceVersion,
		CollectorURL:   "invalid-url:99999",
		SamplingRatio:  1.0,
		Insecure:       true,
		Timeout:        1 * time.Second,
	}

	shutdown, err := observability.InitTracerProvider(ctx, config)

	assert.NoError(t, err)
	assert.NotNil(t, shutdown)
	if shutdown != nil {
		shutdownErr := shutdown(ctx)
		assert.NoError(t, shutdownErr)
	}
}

func TestInitTracerProviderContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	config := &observability.TracerConfig{
		ServiceName:    testServiceName,
		ServiceVersion: testServiceVersion,
		CollectorURL:   testCollectorURL,
		SamplingRatio:  1.0,
		Insecure:       true,
		Timeout:        testTimeout,
	}

	shutdown, err := observability.InitTracerProvider(ctx, config)

	assert.NoError(t, err)
	assert.NotNil(t, shutdown)
	if shutdown != nil {
		shutdownErr := shutdown(context.Background())
		assert.NoError(t, shutdownErr)
	}
}

func TestInitTracerProviderMultipleAttributes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	config := &observability.TracerConfig{
		ServiceName:    testServiceName,
		ServiceVersion: testServiceVersion,
		Environment:    "production",
		CollectorURL:   testCollectorURL,
		SamplingRatio:  0.75,
		Insecure:       true,
		Timeout:        testTimeout,
		Attributes: map[string]string{
			"datacenter": "dc1",
			"cluster":    "prod-cluster",
			"namespace":  "default",
		},
	}

	shutdown, err := observability.InitTracerProvider(ctx, config)

	assert.NoError(t, err)
	assert.NotNil(t, shutdown)

	if shutdown != nil {
		shutdownErr := shutdown(ctx)
		assert.NoError(t, shutdownErr)
	}
}

func TestInitTracerProviderZeroSamplingRatio(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	config := &observability.TracerConfig{
		ServiceName:    testServiceName,
		ServiceVersion: testServiceVersion,
		CollectorURL:   testCollectorURL,
		SamplingRatio:  0.0,
		Insecure:       true,
		Timeout:        testTimeout,
	}

	shutdown, err := observability.InitTracerProvider(ctx, config)

	assert.NoError(t, err)
	assert.NotNil(t, shutdown)

	if shutdown != nil {
		shutdownErr := shutdown(ctx)
		assert.NoError(t, shutdownErr)
	}
}

func TestTracerErrorUnwrap(t *testing.T) {
	tests := []struct {
		name         string
		tracerErr    *observability.TracerError
		expectUnwrap bool
	}{
		{
			name: "UnwrapWithSentinelError",
			tracerErr: &observability.TracerError{
				Op:  "InitTracerProvider",
				Err: observability.ErrConfigNil,
			},
			expectUnwrap: true,
		},
		{
			name: "UnwrapWithWrappedError",
			tracerErr: &observability.TracerError{
				Op:  "createResource",
				Err: errors.New("resource creation failed"),
			},
			expectUnwrap: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unwrapped := tt.tracerErr.Unwrap()

			if tt.expectUnwrap {
				assert.NotNil(t, unwrapped)
				assert.Equal(t, tt.tracerErr.Err, unwrapped)
			} else {
				assert.Nil(t, unwrapped)
			}
		})
	}
}

func TestTracerErrorString(t *testing.T) {
	tests := []struct {
		name        string
		tracerErr   *observability.TracerError
		expectedStr string
	}{
		{
			name: "ConfigNilError",
			tracerErr: &observability.TracerError{
				Op:  "InitTracerProvider",
				Err: observability.ErrConfigNil,
			},
			expectedStr: "tracer: InitTracerProvider: tracer config cannot be nil",
		},
		{
			name: "ResourceCreationError",
			tracerErr: &observability.TracerError{
				Op:  "createResource",
				Err: errors.New("some internal error"),
			},
			expectedStr: "tracer: createResource: some internal error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errStr := tt.tracerErr.Error()
			assert.Equal(t, tt.expectedStr, errStr)
		})
	}
}

func TestTracerErrorChain(t *testing.T) {
	innerErr := observability.ErrConfigNil
	outerErr := &observability.TracerError{
		Op:  "InitTracerProvider",
		Err: innerErr,
	}

	assert.True(t, errors.Is(outerErr, innerErr), "errors.Is should recognize wrapped sentinel error")

	unwrapped := outerErr.Unwrap()
	assert.Equal(t, innerErr, unwrapped, "Unwrap should return the wrapped error")
}
