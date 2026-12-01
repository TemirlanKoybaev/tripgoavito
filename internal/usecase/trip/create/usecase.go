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

type UseCase struct {
	trips   tripRepository
	history historyRepository
	tx      txManager
	metrics tripMetrics
	log     *slog.Logger
}

func New(trips tripRepository, history historyRepository, tx txManager, metrics tripMetrics, log *slog.Logger) *UseCase {
	return &UseCase{trips: trips, history: history, tx: tx, metrics: metrics, log: log}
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

	err := u.tx.Do(ctx, func(ctx context.Context) error {
		if err := u.trips.Create(ctx, t); err != nil {
			return err
		}
		return u.history.Create(ctx, t.ID, nil, t.Status)
	})
	if err != nil {
		return nil, err
	}

	// Счётчик и лог только после commit: откатанная поездка не считается созданной.
	u.metrics.TripCreated(ctx)
	u.log.InfoContext(ctx, "trip created", slog.String("trip_id", t.ID.String()))
	return t, nil
}
