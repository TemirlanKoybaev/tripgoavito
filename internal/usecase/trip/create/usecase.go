package create

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
)

type Input struct {
	UserID         uuid.UUID
	DriverID       uuid.UUID
	StartLatitude  float64
	StartLongitude float64
	EndLatitude    float64
	EndLongitude   float64
	Price          int64
}

type commandRepository interface {
	Insert(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

type UseCase struct {
	trips    tripRepository
	history  historyRepository
	tx       txManager
	metrics  tripMetrics
	log      *slog.Logger
	commands commandRepository
}

func New(trips tripRepository, history historyRepository, tx txManager, metrics tripMetrics, log *slog.Logger, commands commandRepository) *UseCase {
	return &UseCase{trips: trips, history: history, tx: tx, metrics: metrics, log: log, commands: commands}
}

func (in Input) Validate() error {
	if in.UserID == uuid.Nil || in.DriverID == uuid.Nil {
		return &trip.ValidationError{Message: "user_id and driver_id must be non-empty UUIDs"}
	}
	if in.Price < 0 {
		return &trip.ValidationError{Message: "price must be >= 0"}
	}
	for _, point := range []struct {
		name     string
		lat, lon float64
	}{{"start_point", in.StartLatitude, in.StartLongitude}, {"end_point", in.EndLatitude, in.EndLongitude}} {
		if !(point.lat >= -90 && point.lat <= 90) {
			return &trip.ValidationError{Message: point.name + ".latitude must be between -90 and 90"}
		}
		if !(point.lon >= -180 && point.lon <= 180) {
			return &trip.ValidationError{Message: point.name + ".longitude must be between -180 and 180"}
		}
	}
	return nil
}

func (u *UseCase) Create(ctx context.Context, in Input) (*trip.Trip, error) {
	return u.create(ctx, in, nil)
}

func (u *UseCase) CreateFromCommand(ctx context.Context, id uuid.UUID, in Input) (bool, error) {
	if id == uuid.Nil {
		return false, &trip.ValidationError{Message: "command_id must be a non-empty UUID"}
	}
	t, err := u.create(ctx, in, &id)
	return t == nil && err == nil, err
}

func (u *UseCase) create(ctx context.Context, in Input, commandID *uuid.UUID) (*trip.Trip, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	t := &trip.Trip{
		ID:             uuid.New(),
		UserID:         in.UserID,
		DriverID:       in.DriverID,
		StartLatitude:  in.StartLatitude,
		StartLongitude: in.StartLongitude,
		EndLatitude:    in.EndLatitude,
		EndLongitude:   in.EndLongitude,
		Price:          in.Price,
		Status:         trip.StatusActive,
		StartedAt:      time.Now().UTC().Truncate(time.Microsecond),
	}

	duplicate := false
	err := u.tx.Do(ctx, func(ctx context.Context) error {
		if commandID != nil {
			inserted, err := u.commands.Insert(ctx, *commandID, t.ID)
			if err != nil {
				return err
			}
			if !inserted {
				duplicate = true
				return nil
			}
		}
		if err := u.trips.Create(ctx, t); err != nil {
			return err
		}
		return u.history.Create(ctx, t.ID, nil, t.Status)
	})
	if err != nil {
		return nil, err
	}

	if duplicate {
		return nil, nil
	}

	// Счётчик и лог только после commit: откатанная поездка не считается созданной.
	u.metrics.TripCreated(ctx)
	u.log.InfoContext(ctx, "trip created", slog.String("trip_id", t.ID.String()))
	return t, nil
}
