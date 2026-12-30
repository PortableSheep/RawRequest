package engine

import (
	"context"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

func TestGRPCOverReflection(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	h := health.NewServer()
	h.SetServingStatus("api", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, h)
	reflection.Register(srv)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	base := lis.Addr().String() + "/grpc.health.v1.Health/Check"
	out := do(t, Input{Method: "GRPC", URL: base, Body: `{"service":"api"}`})
	if out.StatusCode != 200 || !strings.Contains(string(out.ExecuteOutput.Body), "SERVING") {
		t.Fatalf("status %d body %s", out.StatusCode, out.ExecuteOutput.Body)
	}
	out = do(t, Input{Method: "GRPC", URL: base, Body: `{"service":"nope"}`})
	if out.StatusCode != 404 {
		t.Fatalf("NOT_FOUND mapped to %d (%s)", out.StatusCode, out.StatusText)
	}
	if _, err := Do(context.Background(), Input{Method: "GRPC", URL: "localhost:1"}); err == nil {
		t.Fatal("expected an error for a URL without a method")
	}
}
