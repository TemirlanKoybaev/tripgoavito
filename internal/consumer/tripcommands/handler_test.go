package tripcommands

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/usecase/trip/create"
)

type callback func(context.Context, uuid.UUID, create.Input) (bool, error)

func (c callback) CreateFromCommand(ctx context.Context, id uuid.UUID, in create.Input) (bool, error) {
	return c(ctx, id, in)
}

func TestHandleCommand(t *testing.T) {
	id, user, driver := uuid.New(), uuid.New(), uuid.New()
	input := fmt.Appendf(nil, `{"command_id":"%s","user_id":"%s","driver_id":"%s","start_point":{"latitude":0,"longitude":1},"end_point":{"latitude":2,"longitude":3},"price":99,"issued_at":"2026-12-01T10:00:00Z","new_field":true}`, id, user, driver)
	seen := false
	h := New(callback(func(_ context.Context, got uuid.UUID, in create.Input) (bool, error) {
		if got != id || in.UserID != user || in.DriverID != driver || in.StartLongitude != 1 || in.EndLatitude != 2 || in.EndLongitude != 3 || in.Price != 99 {
			t.Errorf("wrong command %v %+v", got, in)
		}
		duplicate := seen
		seen = true
		return duplicate, nil
	}))
	for _, want := range []bool{false, true} {
		duplicate, err := h.Handle(t.Context(), input)
		if err != nil || duplicate != want {
			t.Fatalf("Handle = %v, %v, want %v", duplicate, err, want)
		}
	}
	if _, err := h.Handle(t.Context(), []byte("{bad")); err == nil {
		t.Error("expected invalid JSON error")
	}
}
