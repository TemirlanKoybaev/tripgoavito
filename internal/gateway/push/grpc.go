package push

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "github.com/TemirlanKoybaev/tripgoavito.git/internal/generated/push/v1"
)

type GRPCClient struct {
	conn     *grpc.ClientConn
	client   pb.PushServiceClient
	timeout  time.Duration
	duration metric.Float64Histogram
}

func NewGRPC(addr string, timeout time.Duration) (*GRPCClient, error) {
	if addr == "" || timeout <= 0 {
		return nil, fmt.Errorf("push grpc address and positive timeout are required")
	}
	hist, err := otel.Meter("tripgo").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}
	return &GRPCClient{conn: conn, client: pb.NewPushServiceClient(conn), timeout: timeout, duration: hist}, nil
}

func (c *GRPCClient) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	method := pb.PushService_SendPush_FullMethodName
	ctx, span := otel.Tracer("tripgo/push").Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	headers := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, headers)
	for key, value := range headers {
		ctx = metadata.AppendToOutgoingContext(ctx, key, value)
	}
	started := time.Now()
	_, err := c.client.SendPush(ctx, &pb.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pb.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	attrs := []attribute.KeyValue{attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code))}
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if err != nil {
		span.SetStatus(codes.Error, code.String())
		return fmt.Errorf("send push grpc request: %w", err)
	}
	return nil
}

func (c *GRPCClient) Close() error { return c.conn.Close() }
