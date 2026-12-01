package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	kafka "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
)

const completedType = "trip.completed"

type Publisher struct {
	transport *kafka.Transport
	writer    *kafka.Writer
	topic     string
	published metric.Int64Counter
	duration  metric.Float64Histogram
	log       *slog.Logger
}

func NewPublisher(brokers []string, topic string, log *slog.Logger) (*Publisher, error) {
	meter := otel.Meter("tripgo")
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	transport := &kafka.Transport{}
	return &Publisher{
		transport: transport,
		writer:    &kafka.Writer{Transport: transport, Addr: kafka.TCP(brokers...), Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll, MaxAttempts: 1, BatchSize: 1, WriteTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second},
		topic:     topic, published: published, duration: duration, log: log,
	}, nil
}

type completedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func completionMessage(t *trip.Trip, topic string, now time.Time) (kafka.Message, error) {
	event := completedEvent{
		EventID: uuid.New(), EventType: completedType, TripID: t.ID, UserID: t.UserID, DriverID: t.DriverID,
		Price: t.Price, StartedAt: t.StartedAt.UTC(), FinishedAt: t.FinishedAt.UTC(), OccurredAt: now.UTC(),
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return kafka.Message{}, fmt.Errorf("encode trip completion: %w", err)
	}
	return kafka.Message{Topic: topic, Key: []byte(t.ID.String()), Value: payload, Headers: []kafka.Header{
		{Key: "event_type", Value: []byte(completedType)}, {Key: "event_id", Value: []byte(event.EventID.String())}, {Key: "content-type", Value: []byte("application/json")},
	}}, nil
}

func (p *Publisher) TripCompleted(ctx context.Context, t *trip.Trip) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	defer span.End()
	start := time.Now()
	msg, err := completionMessage(t, p.topic, start)
	if err == nil {
		traceHeaders := propagation.MapCarrier{}
		otel.GetTextMapPropagator().Inject(ctx, traceHeaders)
		for key, val := range traceHeaders {
			msg.Headers = append(msg.Headers, kafka.Header{Key: key, Value: []byte(val)})
		}
		err = p.writer.WriteMessages(ctx, msg)
	}
	result := "ok"
	if err != nil {
		result = "error"
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		p.log.ErrorContext(ctx, "publish trip completed", slog.String("trip_id", t.ID.String()), slog.Any("error", err))
	}
	p.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", completedType), attribute.String("result", result)))
	p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
}

func (p *Publisher) Close() error { defer p.transport.CloseIdleConnections(); return p.writer.Close() }
