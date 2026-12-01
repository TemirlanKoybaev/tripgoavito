//go:build integration

package container

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	kafka "github.com/segmentio/kafka-go"

	"github.com/TemirlanKoybaev/tripgoavito.git/api"
)

func TestKafkaCommandsAndEvents(t *testing.T) {
	if os.Getenv("BROKER_BROKERS") == "" {
		t.Skip("set BROKER_BROKERS to run the Kafka integration test")
	}
	cfg := integrationConfig(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	prefix := "tripgo-check-" + uuid.NewString()
	cfg.TripCommandsTopic = prefix + ".commands"
	cfg.TripCommandsDLQTopic = prefix + ".dlq"
	cfg.TripEventsTopic = prefix + ".events"
	cfg.ConsumerGroup = prefix
	addr := kafka.TCP(cfg.BrokerBrokers...)
	transport := &kafka.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	admin := &kafka.Client{Addr: addr, Timeout: 5 * time.Second, Transport: transport}
	topics := []string{cfg.TripCommandsTopic, cfg.TripCommandsDLQTopic, cfg.TripEventsTopic}
	request := &kafka.CreateTopicsRequest{}
	for _, name := range topics {
		request.Topics = append(request.Topics, kafka.TopicConfig{Topic: name, NumPartitions: 1, ReplicationFactor: 1})
	}
	result, err := admin.CreateTopics(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for topic, err := range result.Errors {
		if err != nil {
			t.Fatalf("create %s: %v", topic, err)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		if _, err := admin.DeleteTopics(ctx, &kafka.DeleteTopicsRequest{Topics: topics}); err != nil {
			t.Error(err)
		}
	})
	c := startIntegrationContainer(t, cfg, slog.New(slog.DiscardHandler))
	first, second := uuid.New(), uuid.New()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 3*time.Second)
		defer cancel()
		if _, err := c.pool.Exec(ctx, "DELETE FROM trips WHERE driver_id IN ($1, $2)", first, second); err != nil {
			t.Error(err)
		}
	})
	makeCommand := func(driver uuid.UUID) kafka.Message {
		return kafka.Message{Key: []byte(driver.String()), Value: fmt.Appendf(nil, `{"command_id":"%s","user_id":"%s","driver_id":"%s","start_point":{"latitude":1,"longitude":2},"end_point":{"latitude":3,"longitude":4},"price":99,"issued_at":"2026-12-01T10:00:00Z"}`, uuid.New(), uuid.New(), driver)}
	}
	valid := makeCommand(first)
	writer := &kafka.Writer{Transport: transport, Addr: addr, Topic: cfg.TripCommandsTopic, RequiredAcks: kafka.RequireAll, BatchSize: 1}
	t.Cleanup(func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	broken := kafka.Message{Key: valid.Key, Value: []byte("{broken")}
	if err := writer.WriteMessages(ctx, valid, valid, broken, makeCommand(second)); err != nil {
		t.Fatal(err)
	}
	dlq := kafka.NewReader(kafka.ReaderConfig{Brokers: cfg.BrokerBrokers, Topic: cfg.TripCommandsDLQTopic, ReadLagInterval: -1, MaxWait: 250 * time.Millisecond, ReadBatchTimeout: 500 * time.Millisecond})
	t.Cleanup(func() { _ = dlq.Close() })
	msg, err := dlq.FetchMessage(ctx)
	if err != nil || string(msg.Value) != string(broken.Value) {
		t.Fatalf("expected broken command in DLQ, got %q %v", msg.Value, err)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var id uuid.UUID
	for {
		var count int
		if err := c.pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id IN ($1, $2)", first, second).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
	if err := c.pool.QueryRow(ctx, "SELECT id FROM trips WHERE driver_id = $1", first).Scan(&id); err != nil {
		t.Fatal(err)
	}
	requestJSON[api.Trip](t, c.Server.Handler, http.MethodPost, "/api/v1/trips/"+id.String()+"/finish", nil, http.StatusOK)
	events := kafka.NewReader(kafka.ReaderConfig{Brokers: cfg.BrokerBrokers, Topic: cfg.TripEventsTopic, ReadLagInterval: -1, MaxWait: 250 * time.Millisecond, ReadBatchTimeout: 500 * time.Millisecond})
	t.Cleanup(func() { _ = events.Close() })
	event, err := events.FetchMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		TripID uuid.UUID `json:"trip_id"`
		Type   string    `json:"event_type"`
	}
	if err := json.Unmarshal(event.Value, &payload); err != nil || payload.TripID != id || payload.Type != "trip.completed" || string(event.Key) != id.String() {
		t.Fatalf("unexpected event: %q, decode error %v", event.Value, err)
	}
}
