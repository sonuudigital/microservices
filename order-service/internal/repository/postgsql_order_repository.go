package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	cartv1 "github.com/sonuudigital/microservices/gen/cart/v1"
	orderv1 "github.com/sonuudigital/microservices/gen/order/v1"
	"github.com/sonuudigital/microservices/shared/events"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	orderCreatedEventName = "order_created_exchange"
)

type PostgreSQLOrderRepository struct {
	*Queries
	db *pgxpool.Pool
}

func NewPostgreSQLOrderRepository(db *pgxpool.Pool) *PostgreSQLOrderRepository {
	return &PostgreSQLOrderRepository{
		db:      db,
		Queries: New(db),
	}
}

func (s *PostgreSQLOrderRepository) execTx(ctx context.Context, fn func(*Queries) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	q := New(tx)
	err = fn(q)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (s *PostgreSQLOrderRepository) CreateOrder(ctx context.Context, userID, userEmail string, totalAmount float64, products []*cartv1.CartProduct) (*orderv1.Order, error) {
	var createdOrder *orderv1.Order
	err := s.execTx(ctx, func(q *Queries) error {
		dbOrder, err := s.createOrderInDB(ctx, q, userID, totalAmount)
		if err != nil {
			return err
		}

		if err := s.createOrderOutboxEvent(ctx, q, dbOrder, userEmail, products); err != nil {
			return err
		}

		grpcOrder, err := s.getGRPCOrderWithStatus(ctx, q, dbOrder)
		if err != nil {
			return err
		}

		createdOrder = grpcOrder
		return nil
	})
	if err != nil {
		return nil, err
	}
	return createdOrder, nil
}

func (s *PostgreSQLOrderRepository) createOrderInDB(ctx context.Context, q *Queries, userID string, totalAmount float64) (*Order, error) {
	userUUID, err := mapStringToPgUUID(userID)
	if err != nil {
		return nil, err
	}

	pgTotalAmount, err := mapFloatToPgNumeric(totalAmount)
	if err != nil {
		return nil, err
	}

	dbOrder, err := q.CreateOrder(ctx, CreateOrderParams{
		UserID:      userUUID,
		TotalAmount: pgTotalAmount,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create order: %w", err)
	}

	return &dbOrder, nil
}

func (s *PostgreSQLOrderRepository) createOrderOutboxEvent(ctx context.Context, q *Queries, dbOrder *Order, userEmail string, products []*cartv1.CartProduct) error {
	encodedEvent, err := generateOrderCreatedEventPayload(dbOrder.ID.String(), dbOrder.UserID.String(), userEmail, products)
	if err != nil {
		return fmt.Errorf("failed to generate order created event payload: %w", err)
	}

	traceContext, err := generateTraceContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to generate trace context: %w", err)
	}

	err = q.CreateOutboxEvent(ctx, CreateOutboxEventParams{
		AggregateID:  dbOrder.ID,
		EventName:    orderCreatedEventName,
		Payload:      encodedEvent,
		TraceContext: traceContext,
	})
	if err != nil {
		return fmt.Errorf("failed to create outbox event: %w", err)
	}

	return nil
}

func (s *PostgreSQLOrderRepository) getGRPCOrderWithStatus(ctx context.Context, q *Queries, dbOrder *Order) (*orderv1.Order, error) {
	orderStatus, err := q.GetOrderStatusByName(ctx, "CREATED")
	if err != nil {
		return nil, fmt.Errorf("failed to get CREATED status: %w", err)
	}

	grpcOrder, err := mapRepositoryToGRPC(dbOrder, orderStatus.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to map order to gRPC model: %w", err)
	}

	return grpcOrder, nil
}

func (s *PostgreSQLOrderRepository) CancelOrder(ctx context.Context, orderID string) error {
	return s.execTx(ctx, func(q *Queries) error {
		orderUUID, err := mapStringToPgUUID(orderID)
		if err != nil {
			return err
		}

		canceledStatus, err := q.GetOrderStatusByName(ctx, "CANCELED")
		if err != nil {
			return fmt.Errorf("failed to get CANCELED status: %w", err)
		}

		_, err = q.UpdateOrderStatus(ctx, UpdateOrderStatusParams{
			ID:     orderUUID,
			Status: canceledStatus.ID,
		})
		if err != nil {
			return fmt.Errorf("failed to update order status to CANCELED: %w", err)
		}

		if err = q.CancelOutboxEventStatusByAggregateID(ctx, orderUUID); err != nil {
			return fmt.Errorf("failed to cancel outbox event status: %w", err)
		}

		return nil
	})
}

func generateOrderCreatedEventPayload(orderID, userID, userEmail string, products []*cartv1.CartProduct) ([]byte, error) {
	eventProducts := make([]events.OrderItem, len(products))
	for i, p := range products {
		eventProducts[i] = events.OrderItem{
			ProductID: p.ProductId,
			Quantity:  p.Quantity,
		}
	}

	orderCreatedEvent := events.OrderCreatedEvent{
		OrderID:   orderID,
		UserID:    userID,
		UserEmail: userEmail,
		Products:  eventProducts,
	}

	encodedEvent, err := json.Marshal(orderCreatedEvent)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal OrderCreatedEvent: %w", err)
	}

	return encodedEvent, nil
}

func generateTraceContext(ctx context.Context) ([]byte, error) {
	headers := make(map[string]string)
	otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(headers))
	return json.Marshal(headers)
}

func mapStringToPgUUID(value string) (pgtype.UUID, error) {
	var pgUUID pgtype.UUID
	if err := pgUUID.Scan(value); err != nil {
		return pgtype.UUID{}, fmt.Errorf("invalid UUID: %w", err)
	}
	return pgUUID, nil
}

func mapFloatToPgNumeric(value float64) (pgtype.Numeric, error) {
	var pgNumeric pgtype.Numeric
	if err := pgNumeric.Scan(fmt.Sprintf("%.2f", value)); err != nil {
		return pgtype.Numeric{}, fmt.Errorf("failed to parse numeric: %w", err)
	}
	return pgNumeric, nil
}

func mapRepositoryToGRPC(o *Order, statusName string) (*orderv1.Order, error) {
	totalAmount, err := o.TotalAmount.Float64Value()
	if err != nil {
		return nil, err
	}

	return &orderv1.Order{
		Id:          o.ID.String(),
		UserId:      o.UserID.String(),
		TotalAmount: totalAmount.Float64,
		Status:      statusName,
		CreatedAt:   timestamppb.New(o.CreatedAt.Time),
	}, nil
}
