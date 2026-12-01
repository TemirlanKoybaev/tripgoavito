package push_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/TemirlanKoybaev/tripgoavito.git/internal/gateway/push"
	pb "github.com/TemirlanKoybaev/tripgoavito.git/internal/generated/push/v1"
)

type pushServer struct {
	pb.UnimplementedPushServiceServer
	requests chan *pb.SendPushRequest
}

func (s pushServer) SendPush(ctx context.Context, r *pb.SendPushRequest) (*pb.SendPushResponse, error) {
	s.requests <- r
	if _, ok := ctx.Deadline(); !ok {
		return nil, status.Error(codes.Internal, "missing deadline")
	}
	return nil, status.Error(codes.ResourceExhausted, "busy")
}

func TestGRPCRequestPosition(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	requests := make(chan *pb.SendPushRequest, 1)
	pb.RegisterPushServiceServer(server, pushServer{requests: requests})
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	c, err := push.NewGRPC(listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	driver, trip := uuid.New(), uuid.New()
	if err := c.RequestPosition(t.Context(), driver, trip); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("request error = %v", err)
	}
	r := <-requests
	if r.GetRequestId() == "" || r.GetRecipientId() != driver.String() || r.GetKind() != pb.PushKind_PUSH_KIND_REQUEST_POSITION || r.GetData()["trip_id"] != trip.String() {
		t.Errorf("unexpected request %v", r)
	}
}
