package kafka

import (
	"testing"
	"time"

	kafka "github.com/segmentio/kafka-go"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
)

func TestDeadLetterKeepsRecordAndSetsHeaders(t *testing.T) {
	msg := kafka.Message{Topic: "trip.commands.v1", Partition: 2, Offset: 31, Key: []byte("driver"), Value: []byte("{broken")}
	at := time.Now()
	result := deadLetter(msg, "trip.commands.v1.dlq", &trip.ValidationError{Message: "invalid JSON"}, at)
	if result.Topic != "trip.commands.v1.dlq" || string(result.Key) != string(msg.Key) || string(result.Value) != string(msg.Value) {
		t.Fatal(result)
	}
	headers := map[string]string{}
	for _, h := range result.Headers {
		headers[h.Key] = string(h.Value)
	}
	for k, v := range map[string]string{
		"dlq.reason": "invalid_command", "dlq.error": "invalid JSON", "dlq.original_topic": msg.Topic,
		"dlq.original_partition": "2", "dlq.original_offset": "31", "dlq.occurred_at": at.UTC().Format(time.RFC3339Nano),
	} {
		if headers[k] != v {
			t.Errorf("%s = %q, want %q", k, headers[k], v)
		}
	}
}
