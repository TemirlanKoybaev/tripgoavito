package trip

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
	pb "github.com/TemirlanKoybaev/tripgoavito.git/internal/generated/trip/v1"
	"github.com/TemirlanKoybaev/tripgoavito.git/internal/usecase/trip/create"
)

type tripCreator interface {
	Create(context.Context, create.Input) (*domain.Trip, error)
}
type tripGetter interface {
	Get(context.Context, uuid.UUID) (*domain.Trip, error)
}
type tripFinisher interface {
	Finish(context.Context, uuid.UUID) (*domain.Trip, error)
}
type tripPositions interface {
	Create(context.Context, domain.Position) (domain.Position, error)
	List(context.Context, uuid.UUID) ([]domain.Position, error)
}

type Server struct {
	pb.UnimplementedTripServiceServer
	creator   tripCreator
	getter    tripGetter
	finisher  tripFinisher
	positions tripPositions
}

func New(creator tripCreator, getter tripGetter, finisher tripFinisher, positions tripPositions) *Server {
	return &Server{creator: creator, getter: getter, finisher: finisher, positions: positions}
}

func (s *Server) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	user, err := parseID(r.GetUserId(), "user_id")
	if err != nil {
		return nil, err
	}
	driver, err := parseID(r.GetDriverId(), "driver_id")
	if err != nil {
		return nil, err
	}
	start, end := r.GetStartPoint(), r.GetEndPoint()
	if start == nil || end == nil {
		return nil, status.Error(codes.InvalidArgument, "start_point and end_point are required")
	}
	t, err := s.creator.Create(ctx, create.Input{UserID: user, DriverID: driver, StartLatitude: start.Latitude, StartLongitude: start.Longitude, EndLatitude: end.Latitude, EndLongitude: end.Longitude, Price: r.GetPrice()})
	return encodeTrip(t), rpcError(err)
}

func (s *Server) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	id, err := parseID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	t, err := s.getter.Get(ctx, id)
	return encodeTrip(t), rpcError(err)
}

func (s *Server) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	id, err := parseID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	t, err := s.finisher.Finish(ctx, id)
	return encodeTrip(t), rpcError(err)
}

func (s *Server) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	id, err := parseID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	point, at := r.GetCoordinates(), r.GetRecordedAt()
	if point == nil || at.CheckValid() != nil {
		return nil, status.Error(codes.InvalidArgument, "coordinates and valid recorded_at are required")
	}
	saved, err := s.positions.Create(ctx, domain.Position{TripID: id, Latitude: point.Latitude, Longitude: point.Longitude, RecordedAt: at.AsTime()})
	if err != nil {
		return nil, rpcError(err)
	}
	return encodePosition(saved), nil
}

func (s *Server) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := parseID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	from, to := r.GetFrom(), r.GetTo()
	var begin, end time.Time
	if from != nil {
		if err := from.CheckValid(); err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid from")
		}
		begin = from.AsTime()
	}
	if to != nil {
		if err := to.CheckValid(); err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid to")
		}
		end = to.AsTime()
	}
	if r.GetLimit() < 0 || (from != nil && to != nil && begin.After(end)) {
		return nil, status.Error(codes.InvalidArgument, "invalid route bounds or limit")
	}
	route, err := s.positions.List(ctx, id)
	if err != nil {
		return nil, rpcError(err)
	}
	result := &pb.ListPositionsResponse{}
	for _, p := range route {
		if (from != nil && p.RecordedAt.Before(begin)) || (to != nil && p.RecordedAt.After(end)) {
			continue
		}
		result.Positions = append(result.Positions, encodePosition(p))
		if r.GetLimit() > 0 && len(result.Positions) == int(r.GetLimit()) {
			break
		}
	}
	return result, nil
}

func parseID(raw, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, status.Errorf(codes.InvalidArgument, "%s must be a non-empty UUID", field)
	}
	return id, nil
}

func rpcError(err error) error {
	var validation *domain.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, domain.ErrTripNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, domain.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, domain.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}

func encodeTrip(t *domain.Trip) *pb.Trip {
	if t == nil {
		return nil
	}
	result := &pb.Trip{
		Id: t.ID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(), Price: t.Price,
		StartPoint: &pb.Coordinates{Latitude: t.StartLatitude, Longitude: t.StartLongitude},
		EndPoint:   &pb.Coordinates{Latitude: t.EndLatitude, Longitude: t.EndLongitude},
		StartedAt:  encodeTime(t.StartedAt),
	}
	switch t.Status {
	case domain.StatusActive:
		result.Status = pb.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		result.Status = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	if t.FinishedAt != nil {
		result.FinishedAt = encodeTime(*t.FinishedAt)
	}
	if t.LastPositionAt != nil {
		result.LastPositionAt = encodeTime(*t.LastPositionAt)
	}
	return result
}

func encodePosition(p domain.Position) *pb.Position {
	return &pb.Position{Id: p.ID, TripId: p.TripID.String(), Coordinates: &pb.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude}, RecordedAt: timestamppb.New(p.RecordedAt)}
}

func encodeTime(at time.Time) *timestamppb.Timestamp {
	if at.IsZero() {
		return nil
	}
	return timestamppb.New(at)
}
