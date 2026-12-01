package tripcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
	"github.com/TemirlanKoybaev/tripgoavito.git/internal/usecase/trip/create"
)

type creator interface {
	CreateFromCommand(context.Context, uuid.UUID, create.Input) (bool, error)
}

type Handler struct{ creator creator }

func New(creator creator) *Handler { return &Handler{creator: creator} }

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (h *Handler) Handle(ctx context.Context, payload []byte) (bool, error) {
	var cmd struct {
		CommandID uuid.UUID `json:"command_id"`
		UserID    uuid.UUID `json:"user_id"`
		DriverID  uuid.UUID `json:"driver_id"`
		Start     point     `json:"start_point"`
		End       point     `json:"end_point"`
		Price     *int64    `json:"price"`
		IssuedAt  time.Time `json:"issued_at"`
	}
	if err := json.Unmarshal(payload, &cmd); err != nil {
		return false, &trip.ValidationError{Message: fmt.Sprintf("invalid command JSON: %v", err)}
	}
	if cmd.Price == nil || cmd.IssuedAt.IsZero() || cmd.Start.Latitude == nil || cmd.Start.Longitude == nil ||
		cmd.End.Latitude == nil || cmd.End.Longitude == nil {
		return false, &trip.ValidationError{Message: "price, issued_at and all coordinate fields are required"}
	}
	return h.creator.CreateFromCommand(ctx, cmd.CommandID, create.Input{
		UserID: cmd.UserID, DriverID: cmd.DriverID, StartLatitude: *cmd.Start.Latitude, StartLongitude: *cmd.Start.Longitude,
		EndLatitude: *cmd.End.Latitude, EndLongitude: *cmd.End.Longitude, Price: *cmd.Price,
	})
}
