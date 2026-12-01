package trip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
	pb "github.com/TemirlanKoybaev/tripgoavito.git/internal/generated/trip/v1"
	"github.com/TemirlanKoybaev/tripgoavito.git/internal/usecase/trip/create"
)

type stubTrips struct {
	trip *domain.Trip
	err  error
}

func (s stubTrips) Create(context.Context, create.Input) (*domain.Trip, error) { return s.trip, s.err }

func (s stubTrips) Get(context.Context, uuid.UUID) (*domain.Trip, error) { return s.trip, s.err }

func (s stubTrips) Finish(context.Context, uuid.UUID) (*domain.Trip, error) { return s.trip, s.err }

type stubPositions struct {
	point domain.Position
	err   error
}

func (s stubPositions) Create(context.Context, domain.Position) (domain.Position, error) {
	return s.point, s.err
}

func (s stubPositions) List(context.Context, uuid.UUID) ([]domain.Position, error) {
	return []domain.Position{s.point}, s.err
}

func TestTripMethods(t *testing.T) {
	id := uuid.New()
	at := time.Now().UTC()
	for _, tc := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{"success", nil, codes.OK},
		{"invalid", &domain.ValidationError{Message: "invalid input"}, codes.InvalidArgument},
		{"missing", domain.ErrTripNotFound, codes.NotFound},
		{"completed", domain.ErrTripCompleted, codes.FailedPrecondition},
		{"busy", domain.ErrDriverBusy, codes.AlreadyExists},
		{"internal", errors.New("private database error"), codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved *domain.Trip
			if tc.err == nil {
				saved = &domain.Trip{ID: id, StartedAt: at, Status: domain.StatusActive}
			}
			trips := stubTrips{trip: saved, err: tc.err}
			s := New(trips, trips, trips, stubPositions{point: domain.Position{TripID: id, RecordedAt: at}, err: tc.err})
			ctx := t.Context()
			point := &pb.Coordinates{}
			created, e1 := s.CreateTrip(ctx, &pb.CreateTripRequest{UserId: id.String(), DriverId: id.String(), StartPoint: point, EndPoint: point})
			got, e2 := s.GetTrip(ctx, &pb.GetTripRequest{TripId: id.String()})
			finished, e3 := s.FinishTrip(ctx, &pb.FinishTripRequest{TripId: id.String()})
			pos, e4 := s.AddPosition(ctx, &pb.AddPositionRequest{TripId: id.String(), Coordinates: point, RecordedAt: timestamppb.New(at)})
			route, e5 := s.ListPositions(ctx, &pb.ListPositionsRequest{TripId: id.String()})
			for i, err := range []error{e1, e2, e3, e4, e5} {
				if status.Code(err) != tc.code {
					t.Errorf("method %d: error %v, want %v", i, err, tc.code)
				}
			}
			if tc.err != nil {
				return
			}
			for _, res := range []*pb.Trip{created, got, finished} {
				if res.GetId() != id.String() || !res.GetStartedAt().AsTime().Equal(at) || res.GetFinishedAt() != nil || res.GetLastPositionAt() != nil {
					t.Errorf("wrong trip conversion: %v", res)
				}
			}
			if pos.GetTripId() != id.String() || !pos.GetRecordedAt().AsTime().Equal(at) || len(route.GetPositions()) != 1 {
				t.Errorf("wrong position conversion: %v %v", pos, route)
			}
		})
	}
}
