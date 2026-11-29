package xrayapi

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"hydraroute.local/core/internal/xrayapi/command"
)

type ProbeSchedule struct {
	Interval       time.Duration
	Paused         bool
	LeaseRemaining time.Duration
}

func decodeSchedule(r *command.ProbeScheduleResponse) ProbeSchedule {
	return ProbeSchedule{time.Duration(r.GetIntervalMillis()) * time.Millisecond, r.GetPaused(), time.Duration(r.GetLeaseRemainingMillis()) * time.Millisecond}
}

func SetProbeSchedule(ctx context.Context, address string, intervalSeconds uint32, paused bool, leaseSeconds uint32) (ProbeSchedule, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return ProbeSchedule{}, err
	}
	defer conn.Close()
	r, err := command.NewObservatoryServiceClient(conn).SetProbeSchedule(ctx, &command.SetProbeScheduleRequest{IntervalSeconds: intervalSeconds, Paused: paused, LeaseSeconds: leaseSeconds})
	if err != nil {
		return ProbeSchedule{}, err
	}
	return decodeSchedule(r), nil
}

func GetProbeSchedule(ctx context.Context, address string) (ProbeSchedule, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return ProbeSchedule{}, err
	}
	defer conn.Close()
	r, err := command.NewObservatoryServiceClient(conn).GetProbeSchedule(ctx, &command.GetProbeScheduleRequest{})
	if err != nil {
		return ProbeSchedule{}, err
	}
	return decodeSchedule(r), nil
}
