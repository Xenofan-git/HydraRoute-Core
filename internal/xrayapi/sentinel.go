package xrayapi

import (
	"context"
	"fmt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"hydraroute.local/core/internal/xrayapi/command"
	"time"
)

func TriggerSentinels(ctx context.Context, address string, tags []string) (uint64, error) {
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
	r, err := command.NewObservatoryServiceClient(conn).TriggerSentinels(ctx, &command.TriggerSentinelsRequest{Tags: tags})
	if err != nil {
		return 0, err
	}
	if r.GetTicket() == 0 {
		return 0, fmt.Errorf("invalid sentinel ticket")
	}
	return r.GetTicket(), nil
}

func GetSentinelProgress(ctx context.Context, address string) (uint64, []string, []string, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return 0, nil, nil, err
	}
	defer conn.Close()
	r, err := command.NewObservatoryServiceClient(conn).GetSentinelProgress(ctx, &command.GetSentinelProgressRequest{})
	if err != nil {
		return 0, nil, nil, err
	}
	return r.GetCompletedTicket(), r.GetMeasuredTags(), r.GetAliveTags(), nil
}
