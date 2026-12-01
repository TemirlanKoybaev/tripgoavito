package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	kafka "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
)

type commandHandler interface {
	Handle(context.Context, []byte) (bool, error)
}

type Consumer struct {
	brokers      []string
	group        *kafka.ConsumerGroup
	transport    *kafka.Transport
	dlq          *kafka.Writer
	dlqTopic     string
	handler      commandHandler
	consumed     metric.Int64Counter
	duration     metric.Float64Histogram
	log          *slog.Logger
	lag          sync.Map
	cancel       context.CancelFunc
	force        context.CancelFunc
	done         chan struct{}
	registration metric.Registration
}

func NewConsumer(ctx context.Context, brokers []string, groupID, topic, dlq string, handler commandHandler, log *slog.Logger) (*Consumer, error) {
	meter := otel.Meter("tripgo")
	consumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	lag, err := meter.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	group, err := kafka.NewConsumerGroup(kafka.ConsumerGroupConfig{
		ID: groupID, Brokers: brokers, Topics: []string{topic},
		StartOffset: kafka.FirstOffset, Timeout: time.Second, WatchPartitionChanges: true,
	})
	if err != nil {
		return nil, err
	}
	processing, force := context.WithCancel(ctx)
	intake, cancel := context.WithCancel(processing)
	transport := &kafka.Transport{}
	c := &Consumer{
		transport: transport,
		brokers:   brokers, group: group, dlqTopic: dlq, handler: handler, consumed: consumed, duration: duration, log: log,
		cancel: cancel, force: force, done: make(chan struct{}),
		dlq: &kafka.Writer{Transport: transport, Addr: kafka.TCP(brokers...), Balancer: &kafka.Hash{}, MaxAttempts: 1, BatchSize: 1, RequiredAcks: kafka.RequireAll, WriteTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second},
	}
	c.registration, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		var backlog int64
		c.lag.Range(func(_, n any) bool { backlog += n.(int64); return true })
		o.ObserveInt64(lag, backlog)
		return nil
	}, lag)
	if err != nil {
		cancel()
		force()
		return nil, errors.Join(err, group.Close(), c.dlq.Close())
	}
	go c.run(intake, processing)
	return c, nil
}

func (c *Consumer) run(intake, processing context.Context) {
	defer close(c.done)
	defer c.transport.CloseIdleConnections()
	defer c.force()
	defer func() {
		if err := errors.Join(c.group.Close(), c.dlq.Close(), c.registration.Unregister()); err != nil {
			c.log.WarnContext(intake, "close command consumer", slog.Any("error", err))
		}
	}()
	c.log.InfoContext(intake, "command consumer started")
	defer c.log.InfoContext(intake, "command consumer stopped")
	var generationDone chan struct{}
	defer func() {
		if generationDone != nil {
			<-generationDone
		}
	}()
	for intake.Err() == nil {
		gen, err := c.group.Next(intake)
		if err != nil {
			if intake.Err() != nil || errors.Is(err, kafka.ErrGroupClosed) {
				return
			}
			c.log.WarnContext(intake, "join command consumer group", slog.Any("error", err))
			continue
		}
		finished := make(chan struct{})
		generationDone = finished
		gen.Start(func(generation context.Context) {
			defer close(finished)
			c.runGeneration(intake, processing, generation, gen)
		})
	}
}

func (c *Consumer) runGeneration(intake, processing, generation context.Context, gen *kafka.Generation) {
	fetch, cancel := context.WithCancel(intake)
	defer cancel()
	stopFetch := context.AfterFunc(generation, cancel)
	defer stopFetch()
	jobCtx, abort := context.WithCancel(processing)
	defer abort()
	stopJobs := context.AfterFunc(generation, abort)
	defer stopJobs()
	slots := make(chan struct{}, 8)
	var workers sync.WaitGroup
	c.lag.Clear()
	for topic, parts := range gen.Assignments {
		for _, part := range parts {
			workers.Go(func() {
				if err := c.partition(fetch, jobCtx, gen, topic, part, slots); err != nil && fetch.Err() == nil {
					c.log.WarnContext(fetch, "consume command partition", slog.Int("partition", part.ID), slog.Any("error", err))
					cancel()
				}
			})
		}
	}
	if len(gen.Assignments) == 0 {
		<-fetch.Done()
	}
	workers.Wait()
}

func (c *Consumer) partition(fetch, processing context.Context, gen *kafka.Generation, topic string, part kafka.PartitionAssignment, slots chan struct{}) error {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: c.brokers, Topic: topic, Partition: part.ID, ReadLagInterval: -1,
		Dialer: &kafka.Dialer{Timeout: 3 * time.Second}, QueueCapacity: 16, MaxAttempts: 1, MaxWait: 250 * time.Millisecond, ReadBatchTimeout: 500 * time.Millisecond,
	})
	defer func() { _ = reader.Close() }()
	if err := reader.SetOffset(part.Offset); err != nil {
		return err
	}
	for fetch.Err() == nil {
		msg, err := reader.FetchMessage(fetch)
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
		case <-fetch.Done():
			return fetch.Err()
		}
		if fetch.Err() != nil {
			<-slots
			return fetch.Err()
		}
		err = c.consume(processing, gen, msg)
		<-slots
		if err != nil {
			return err
		}
		c.lag.Store(part.ID, max(0, reader.Lag()))
	}
	return fetch.Err()
}

func (c *Consumer) consume(ctx context.Context, gen *kafka.Generation, msg kafka.Message) error {
	carrier := propagation.MapCarrier{}
	for _, h := range msg.Headers {
		carrier.Set(h.Key, string(h.Value))
	}
	parent := trace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(ctx, carrier))
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithNewRoot(),
		trace.WithLinks(trace.Link{SpanContext: parent}),
		trace.WithAttributes(attribute.String("messaging.destination.name", msg.Topic)))
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	duplicate, err := c.handler.Handle(ctx, msg.Value)
	result := "ok"
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return err
		}
		if err := c.sendDLQ(ctx, msg, err); err != nil {
			span.SetStatus(codes.Error, "dlq failed")
			return err
		}
		result = "dlq"
	} else if duplicate {
		result = "duplicate"
	}
	c.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return gen.CommitOffsets(map[string]map[int]int64{msg.Topic: {msg.Partition: msg.Offset + 1}})
}

func deadLetter(msg kafka.Message, topic string, err error, now time.Time) kafka.Message {
	reason := "processing_error"
	var validation *trip.ValidationError
	if errors.As(err, &validation) {
		reason = "invalid_command"
	}
	headers := append([]kafka.Header(nil), msg.Headers...)
	headers = append(headers, []kafka.Header{
		{Key: "dlq.reason", Value: []byte(reason)},
		{Key: "dlq.error", Value: []byte(err.Error())},
		{Key: "dlq.original_topic", Value: []byte(msg.Topic)},
		{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(msg.Partition))},
		{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(msg.Offset, 10))},
		{Key: "dlq.occurred_at", Value: []byte(now.UTC().Format(time.RFC3339Nano))},
	}...)
	return kafka.Message{Topic: topic, Key: msg.Key, Value: msg.Value, Headers: headers}
}

func (c *Consumer) sendDLQ(ctx context.Context, msg kafka.Message, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.destination.name", c.dlqTopic)))
	defer span.End()
	record := deadLetter(msg, c.dlqTopic, cause, time.Now())
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for key, value := range carrier {
		record.Headers = slices.DeleteFunc(record.Headers, func(h kafka.Header) bool { return h.Key == key })
		record.Headers = append(record.Headers, kafka.Header{Key: key, Value: []byte(value)})
	}
	start := time.Now()
	err := c.dlq.WriteMessages(ctx, record)
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", c.dlqTopic)))
	c.log.ErrorContext(ctx, "send command to dlq", slog.Int("partition", msg.Partition), slog.Int64("offset", msg.Offset), slog.Any("error", cause), slog.Any("publish_error", err))
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("publish command dlq: %w", err)
	}
	return nil
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.cancel()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.force()
		return ctx.Err()
	}
}
