package worker

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sonuudigital/microservices/shared/events"
	"github.com/sonuudigital/microservices/shared/logs"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type OutboxEventRepository interface {
	GetUnpublishedOutboxEvents(ctx context.Context, limit int32) ([]events.OutboxEvent, error)
	UpdateOutboxEventStatus(ctx context.Context, eventID string) error
}

type Publisher interface {
	Publish(ctx context.Context, exchange string, body []byte) error
}

type OutboxEventMessageRelayer struct {
	logger       logs.Logger
	publisher    Publisher
	repo         OutboxEventRepository
	pollInterval time.Duration
	batchSize    int32
}

func NewOutboxEventMessageRelayer(
	logger logs.Logger,
	publisher Publisher,
	repo OutboxEventRepository,
	pollInterval time.Duration,
	batchSize int32,
) *OutboxEventMessageRelayer {
	return &OutboxEventMessageRelayer{
		logger:       logger,
		publisher:    publisher,
		repo:         repo,
		pollInterval: pollInterval,
		batchSize:    batchSize,
	}
}

func (oemr *OutboxEventMessageRelayer) Start(ctx context.Context) {
	oemr.logger.Info("starting outbox event message relayer worker")
	ticker := time.NewTicker(oemr.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := oemr.processEvents(ctx); err != nil {
				oemr.logger.Error("error processing outbox events", "error", err)
			}
		case <-ctx.Done():
			oemr.logger.Info("stopping outbox event message relayer worker")
			return
		}
	}
}

func (oemr *OutboxEventMessageRelayer) processEvents(ctx context.Context) error {
	events, err := oemr.repo.GetUnpublishedOutboxEvents(ctx, oemr.batchSize)
	if err != nil {
		return err
	}

	for _, event := range events {
		var headers map[string]string
		json.Unmarshal(event.TraceContext, &headers)
		ctx := otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(headers))

		tracer := otel.Tracer("shared/worker")
		ctx, span := tracer.Start(ctx, "relay_event "+event.EventName,
			trace.WithAttributes(
				attribute.String("event.id", event.ID),
				attribute.String("event.name", event.EventName),
				attribute.String("aggregate.id", event.AggregateID),
			),
		)

		if err := oemr.publisher.Publish(ctx, event.EventName, event.Payload); err != nil {
			oemr.logger.Error("failed to publish outbox event", "eventID", event.ID, "error", err)
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			span.End()
			continue
		}

		if err := oemr.repo.UpdateOutboxEventStatus(ctx, event.ID); err != nil {
			oemr.logger.Error("failed to update outbox event status", "eventID", event.ID, "error", err)
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			span.End()
			continue
		}

		oemr.logger.Info("successfully relayed outbox event", "eventID", event.ID)
		span.End()
	}

	return nil
}
