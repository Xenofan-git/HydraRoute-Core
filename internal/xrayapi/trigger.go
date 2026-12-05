package xrayapi

import (
	"context"
	"time"

	"fmt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/emptypb"
	"hydraroute.local/core/internal/xrayapi/command"
)

// TriggerProbe requests an extra Observatory cycle from a compatible Xray.
// Empty messages have the same wire format as the experimental RPC messages.
// Unmodified Xray returns Unimplemented; never restart it as a fallback.
func TriggerProbe(ctx context.Context, address string) error {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Invoke(ctx, "/xray.core.app.observatory.command.ObservatoryService/TriggerProbe", &emptypb.Empty{}, &emptypb.Empty{})
}

// TriggerProbeTracked returns the nonzero ticket of a concurrent round.
func TriggerProbeTracked(ctx context.Context, address string) (uint64, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	resp, err := command.NewObservatoryServiceClient(conn).TriggerProbeTracked(ctx, &command.TriggerProbeTrackedRequest{})
	if err != nil {
		return 0, err
	}
	if resp.GetTicket() == 0 {
		return 0, fmt.Errorf("invalid zero Observatory ticket")
	}
	return resp.GetTicket(), nil
}

func GetProbeProgress(ctx context.Context, address string) (uint64, []string, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return 0, nil, err
	}
	defer conn.Close()
	resp, err := command.NewObservatoryServiceClient(conn).GetProbeProgress(ctx, &command.GetProbeProgressRequest{})
	if err != nil {
		return 0, nil, err
	}
	return resp.GetCompletedTicket(), resp.GetCompletedTags(), nil
}
