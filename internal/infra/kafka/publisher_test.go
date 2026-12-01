package kafka

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
)

func TestCompletionMessage(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Microsecond)
	end := start.Add(time.Minute)
	input := &trip.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 100, StartedAt: start, FinishedAt: &end}
	msg, err := completionMessage(input, "trip.events.v1", end)
	if err != nil {
		t.Fatal(err)
	}
	var event completedEvent
	if err := json.Unmarshal(msg.Value, &event); err != nil {
		t.Fatal(err)
	}
	if event.TripID != input.ID || event.EventType != completedType || event.UserID != input.UserID || event.DriverID != input.DriverID ||
		event.Price != input.Price || !event.StartedAt.Equal(start) || !event.FinishedAt.Equal(end) || !event.OccurredAt.Equal(end) || event.EventID == uuid.Nil {
		t.Fatalf("unexpected event: %+v", event)
	}
	headers := map[string]string{}
	for _, h := range msg.Headers {
		headers[h.Key] = string(h.Value)
	}
	if string(msg.Key) != input.ID.String() || headers["event_id"] != event.EventID.String() || headers["event_type"] != completedType || headers["content-type"] != "application/json" {
		t.Fatalf("wrong key or headers: %s %v", msg.Key, headers)
	}
}
