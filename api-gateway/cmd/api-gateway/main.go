package main

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"
	"github.com/sonuudigital/microservices/api-gateway/internal/clients"
	"github.com/sonuudigital/microservices/api-gateway/internal/handlers/search"
	"github.com/sonuudigital/microservices/api-gateway/internal/middlewares"
	"github.com/sonuudigital/microservices/api-gateway/internal/router"
	"github.com/sonuudigital/microservices/shared/auth"
	"github.com/sonuudigital/microservices/shared/logs"
	"github.com/sonuudigital/microservices/shared/observability"
	"github.com/sonuudigital/microservices/shared/web"

	"github.com/joho/godotenv"
)

func main() {
	logger := logs.NewSlogLogger()
	err := godotenv.Load()
	if err == nil {
		logger.Info("loaded environment variables from .env file")
	} else {
		logger.Info("no .env file found, using environment variables")
	}

	logger.Info("starting api-gateway")

	traceConfig := &observability.TracerConfig{
		ServiceName:    "api-gateway",
		ServiceVersion: os.Getenv("VERSION"),
		Environment:    os.Getenv("ENV"),
		CollectorURL:   os.Getenv("TEMPO_URL"),
		SamplingRatio:  1.0,
		Insecure:       true,
		Timeout:        5 * time.Second,
	}
	shutdownTracer, err := observability.InitTracerProvider(context.Background(), traceConfig)
	if err != nil {
		logger.Error("failed to initialize tracer provider", "error", err)
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracer(ctx); err != nil {
			logger.WithTraceContext(ctx).Error("failed to shutdown tracer provider", "error", err)
		}
	}()
	logger.Info("tracer provider initialized successfully")

	metricHandler, meterProviderShutdown, err := observability.InitMeterProvider(context.Background(), traceConfig)
	if err != nil {
		logger.Error("failed to initialize meter provider", "error", err)
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := meterProviderShutdown(ctx); err != nil {
			logger.WithTraceContext(ctx).Error("failed to shutdown meter provider", "error", err)
		}
	}()
	logger.Info("meter provider initialized successfully")

	jwtManager := initializeJWTManager(logger)
	rateLimiterMiddleware := initializeRateLimiterMiddleware(logger)

	if !verifyEnvironmentServiceURLs(logger) {
		os.Exit(1)
	}

	clients, err := clients.NewGRPCClient(clients.ClientURL{
		UserServiceURL:    os.Getenv("USER_SERVICE_GRPC_URL"),
		ProductServiceURL: os.Getenv("PRODUCT_SERVICE_GRPC_URL"),
		CartServiceURL:    os.Getenv("CART_SERVICE_GRPC_URL"),
		OrderServiceURL:   os.Getenv("ORDER_SERVICE_GRPC_URL"),
	})
	if err != nil {
		logger.Error("failed to create gRPC clients", "error", err.Error())
		os.Exit(1)
	}

	searchServiceURL, err := url.Parse(os.Getenv("SEARCH_SERVICE_URL"))
	if err != nil {
		logger.Error("failed to parse search service url", "error", err.Error())
		os.Exit(1)
	}

	searchHandler, err := search.NewSearchHandler(searchServiceURL)
	if err != nil {
		logger.Error("failed to create search handler", "error", err)
		os.Exit(1)
	}

	handler, err := router.New(logger, jwtManager, rateLimiterMiddleware, clients, searchHandler, metricHandler)
	if err != nil {
		logger.Error("failed to configure routes", "error", err)
		os.Exit(1)
	}
	logger.Info("routes configured successfully")

	srv, err := web.InitializeServer(os.Getenv("PORT"), handler, logger)
	if err != nil {
		logger.Error("failed to initialize server", "error", err)
		os.Exit(1)
	}

	logger.Info("server initialized successfully", "port", os.Getenv("PORT"))
	web.StartServerAndWaitForShutdown(srv, logger)
}

func verifyEnvironmentServiceURLs(logger logs.Logger) bool {
	requiredEnvVars := []string{
		"USER_SERVICE_GRPC_URL",
		"PRODUCT_SERVICE_GRPC_URL",
		"CART_SERVICE_GRPC_URL",
		"ORDER_SERVICE_GRPC_URL",
		"SEARCH_SERVICE_URL",
		"REDIS_URL",
		"COOKIE_AUTH_NAME",
		"ENV",
		"TEMPO_URL",
	}

	for _, envVar := range requiredEnvVars {
		if os.Getenv(envVar) == "" {
			logger.Error(envVar + " not found in environment variables")
			return false
		}
	}

	return true
}

func initializeJWTManager(logger logs.Logger) *auth.JWTManager {
	jwtPrivateKeyPath := os.Getenv("JWT_PRIVATE_KEY_PATH")
	if jwtPrivateKeyPath == "" {
		logger.Error("jwt private key path not found in environment variables")
		os.Exit(1)
	}
	privateKey, err := os.ReadFile(jwtPrivateKeyPath)
	if err != nil {
		logger.Error("failed to read private key", "path", jwtPrivateKeyPath, "error", err)
		os.Exit(1)
	}

	jwtPublicKeyPath := os.Getenv("JWT_PUBLIC_KEY_PATH")
	if jwtPublicKeyPath == "" {
		logger.Error("jwt public key path not found in environment variables")
		os.Exit(1)
	}
	publicKey, err := os.ReadFile(jwtPublicKeyPath)
	if err != nil {
		logger.Error("failed to read public key", "path", jwtPublicKeyPath, "error", err)
		os.Exit(1)
	}

	jwtIssuer := os.Getenv("JWT_ISSUER")
	if jwtIssuer == "" {
		logger.Error("jwt issuer not found in environment variables")
		os.Exit(1)
	}
	jwtAudience := os.Getenv("JWT_AUDIENCE")
	if jwtAudience == "" {
		logger.Error("jwt audience not found in environment variables")
		os.Exit(1)
	}
	jwtExpirationMinutes := os.Getenv("JWT_TTL_MINUTES")
	if jwtExpirationMinutes == "" {
		logger.Error("jwt expiration minutes not found in environment variables")
		os.Exit(1)
	}
	jwtExpirationMinutesInt, err := strconv.Atoi(jwtExpirationMinutes)
	if err != nil {
		logger.Error("invalid jwt expiration minutes", "error", err)
		os.Exit(1)
	}

	jwtManager, err := auth.NewJWTManager(
		privateKey,
		publicKey,
		jwtIssuer,
		jwtAudience,
		time.Duration(jwtExpirationMinutesInt)*time.Minute,
	)
	if err != nil {
		logger.Error("failed to create jwt manager", "error", err)
		os.Exit(1)
	}

	return jwtManager
}

func initializeRateLimiterMiddleware(logger logs.Logger) *middlewares.RateLimiterMiddleware {
	rateLimiterEnabled, err := strconv.ParseBool(os.Getenv("RATE_LIMITER_ENABLED"))
	if err != nil {
		logger.Info("rate limiter is disabled by default")
		rateLimiterEnabled = false
	}

	unknownRPS := getEnvInt(logger, "RATE_LIMITER_UNKNOWN_RPS", 5)
	unknownBurst := getEnvInt(logger, "RATE_LIMITER_UNKNOWN_BURST", 10)
	authRPS := getEnvInt(logger, "RATE_LIMITER_AUTH_RPS", 20)
	authBurst := getEnvInt(logger, "RATE_LIMITER_AUTH_BURST", 40)

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		logger.Error("REDIS_URL is not set")
		os.Exit(1)
	}

	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		logger.Error("could not parse redis URL", "error", err)
		os.Exit(1)
	}

	client := redis.NewClient(opts)
	if err := client.Ping(context.Background()).Err(); err != nil {
		logger.Error("failed to connect to redis", "error", err)
		os.Exit(1)
	}

	logger.Info("connected to redis successfully")

	rateLimiter := redis_rate.NewLimiter(client)

	rateLimits := map[int]middlewares.RateLimitConfig{
		middlewares.UnknownClient: {
			RatePerSecond: unknownRPS,
			Burst:         unknownBurst,
		},
		middlewares.AuthenticatedClient: {
			RatePerSecond: authRPS,
			Burst:         authBurst,
		},
	}

	logger.Info(
		"rate limiter configured",
		"enabled", rateLimiterEnabled,
		"unknown_rps", unknownRPS,
		"unknown_burst", unknownBurst,
		"auth_rps", authRPS,
		"auth_burst", authBurst,
	)

	return middlewares.NewRateLimiterMiddleware(logger, rateLimits, rateLimiter, rateLimiterEnabled)
}

func getEnvInt(logger logs.Logger, key string, fallback int) int {
	val, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		logger.Info(key+" not found, using default", "default", fallback)
		return fallback
	}
	return val
}
