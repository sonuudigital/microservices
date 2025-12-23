package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sonuudigital/microservices/product-service/internal/repository"
	"github.com/sonuudigital/microservices/shared/events"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

const (
	generateTraceContextErr = "failed to generate trace context: %w"
)

type ProductRepository struct {
	*repository.Queries
	db *pgxpool.Pool
}

func NewProductRepository(db *pgxpool.Pool) *ProductRepository {
	return &ProductRepository{
		db:      db,
		Queries: repository.New(db),
	}
}

func (r *ProductRepository) CreateProduct(ctx context.Context, arg repository.CreateProductParams) (repository.Product, error) {
	return r.withProductTx(ctx, func(q *repository.Queries) (repository.Product, error) {
		product, err := q.CreateProduct(ctx, arg)
		if err != nil {
			return repository.Product{}, err
		}

		payload, err := r.productToPayload(product)
		if err != nil {
			return repository.Product{}, err
		}
		traceContext, err := r.generateTraceContext(ctx)
		if err != nil {
			return repository.Product{}, fmt.Errorf(generateTraceContextErr, err)
		}

		if err := r.addOutboxEvent(ctx, q, product.ID, events.ProductCreatedEventName, payload, traceContext); err != nil {
			return repository.Product{}, err
		}

		return product, nil
	})
}

func (r *ProductRepository) UpdateProduct(ctx context.Context, arg repository.UpdateProductParams) (repository.Product, error) {
	return r.withProductTx(ctx, func(q *repository.Queries) (repository.Product, error) {
		product, err := q.UpdateProduct(ctx, arg)
		if err != nil {
			return repository.Product{}, err
		}

		payload, err := r.productToPayload(product)
		if err != nil {
			return repository.Product{}, err
		}
		traceContext, err := r.generateTraceContext(ctx)
		if err != nil {
			return repository.Product{}, fmt.Errorf(generateTraceContextErr, err)
		}

		if err := r.addOutboxEvent(ctx, q, product.ID, events.ProductUpdatedEventName, payload, traceContext); err != nil {
			return repository.Product{}, err
		}

		return product, nil
	})
}

func (r *ProductRepository) DeleteProduct(ctx context.Context, id pgtype.UUID) error {
	return r.withTx(ctx, func(q *repository.Queries) error {
		if err := q.DeleteProduct(ctx, id); err != nil {
			return err
		}

		payload, err := json.Marshal(events.Product{
			ID: id.String(),
		})
		if err != nil {
			return fmt.Errorf("failed to marshal delete product payload: %w", err)
		}
		traceContext, err := r.generateTraceContext(ctx)
		if err != nil {
			return fmt.Errorf(generateTraceContextErr, err)
		}

		return r.addOutboxEvent(ctx, q, id, events.ProductDeletedEventName, payload, traceContext)
	})
}

func (r *ProductRepository) withProductTx(ctx context.Context, fn func(q *repository.Queries) (repository.Product, error)) (repository.Product, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return repository.Product{}, err
	}
	defer tx.Rollback(ctx)

	q := r.WithTx(tx)

	product, err := fn(q)
	if err != nil {
		return repository.Product{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return repository.Product{}, err
	}

	return product, nil
}

func (r *ProductRepository) withTx(ctx context.Context, fn func(q *repository.Queries) error) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	q := r.WithTx(tx)

	if err := fn(q); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *ProductRepository) addOutboxEvent(ctx context.Context, q *repository.Queries, aggregateID pgtype.UUID, eventName string, payload, traceContxt []byte) error {
	return q.CreateOutboxEvent(ctx, repository.CreateOutboxEventParams{
		AggregateID:  aggregateID,
		EventName:    eventName,
		Payload:      payload,
		TraceContext: traceContxt,
	})
}

func (r *ProductRepository) productToPayload(p repository.Product) ([]byte, error) {
	priceJSON, err := p.Price.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("failed to marshal price: %w", err)
	}
	priceStr := string(priceJSON)
	if len(priceStr) >= 2 && priceStr[0] == '"' && priceStr[len(priceStr)-1] == '"' {
		priceStr = priceStr[1 : len(priceStr)-1]
	}

	event := events.Product{
		ID:            p.ID.String(),
		CategoryID:    p.CategoryID.String(),
		Name:          p.Name,
		Description:   p.Description.String,
		Price:         priceStr,
		StockQuantity: p.StockQuantity,
	}

	return json.Marshal(event)
}

func (r *ProductRepository) generateTraceContext(ctx context.Context) ([]byte, error) {
	traceContext := make(map[string]string)
	otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(traceContext))
	return json.Marshal(traceContext)
}
