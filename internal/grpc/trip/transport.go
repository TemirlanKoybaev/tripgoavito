package trip

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	pb "github.com/TemirlanKoybaev/tripgoavito.git/internal/generated/trip/v1"
)

type carrier metadata.MD

func (m carrier) Get(key string) string {
	values := metadata.MD(m).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
func (m carrier) Set(key, value string) { metadata.MD(m).Set(key, value) }
func (m carrier) Keys() []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

type streamContext struct {
	grpc.ServerStream
	ctx context.Context
}

func (s streamContext) Context() context.Context { return s.ctx }

func NewTransport(service *Server, log *slog.Logger) (*grpc.Server, error) {
	hist, err := otel.Meter("tripgo").Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	observe := func(ctx context.Context, method string, call func(context.Context) error) (err error) {
		md, _ := metadata.FromIncomingContext(ctx)
		ctx = otel.GetTextMapPropagator().Extract(ctx, carrier(md))
		name := strings.TrimPrefix(method, "/")
		ctx, span := otel.Tracer("tripgo/grpc").Start(ctx, name, trace.WithSpanKind(trace.SpanKindServer))
		started := time.Now()
		defer func() {
			if p := recover(); p != nil {
				log.ErrorContext(ctx, "grpc panic", slog.Any("panic", p))
				err = status.Error(grpccodes.Internal, "internal server error")
			}
			code := status.Code(err)
			attrs := []attribute.KeyValue{attribute.String("rpc.method", name), attribute.Int("rpc.grpc.status_code", int(code))}
			hist.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
			span.SetAttributes(attrs...)
			if err != nil {
				span.SetStatus(codes.Error, code.String())
			}
			log.InfoContext(ctx, "grpc request", slog.String("method", name), slog.String("code", code.String()))
			span.End()
		}()
		return call(ctx)
	}
	server := grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (res any, err error) {
			err = observe(ctx, info.FullMethod, func(ctx context.Context) error {
				var callErr error
				res, callErr = handler(ctx, req)
				return callErr
			})
			return res, err
		}),
		grpc.StreamInterceptor(func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			return observe(stream.Context(), info.FullMethod, func(ctx context.Context) error {
				return handler(srv, streamContext{ServerStream: stream, ctx: ctx})
			})
		}),
	)
	pb.RegisterTripServiceServer(server, service)
	h := health.NewServer()
	h.SetServingStatus(pb.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, h)
	reflection.Register(server)
	return server, nil
}
