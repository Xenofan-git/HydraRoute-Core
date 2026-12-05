package xrayapi

import (
	"context"
	"fmt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"hydraroute.local/core/internal/xrayapi/command"
	"time"
)

type RoundStatus struct {
	Sequence                          uint64
	Running, Paused, Queued           bool
	RunningSince, CompletedAt, NextAt time.Time
	Duration                          time.Duration
	Measured, Alive                   []string
}

func GetRoundStatus(ctx context.Context, address string) (RoundStatus, error) {
	if address == "" {
		address = DefaultAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, e := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if e != nil {
		return RoundStatus{}, e
	}
	defer conn.Close()
	r, e := command.NewObservatoryServiceClient(conn).GetRoundStatus(ctx, &command.GetRoundStatusRequest{})
	if e != nil {
		return RoundStatus{}, e
	}
	if r.DurationMillis < 0 || r.DurationMillis > int64((24*time.Hour)/time.Millisecond) || r.CompletedAtMillis < 0 || r.RunningSinceMillis < 0 || r.NextAtMillis < 0 {
		return RoundStatus{}, fmt.Errorf("invalid Observatory timing")
	}
	ts := func(ms int64) time.Time {
		if ms == 0 {
			return time.Time{}
		}
		return time.UnixMilli(ms)
	}
	return RoundStatus{Sequence: r.Sequence, Running: r.Running, Paused: r.Paused, Queued: r.Queued, RunningSince: ts(r.RunningSinceMillis), CompletedAt: ts(r.CompletedAtMillis), NextAt: ts(r.NextAtMillis), Duration: time.Duration(r.DurationMillis) * time.Millisecond, Measured: r.MeasuredTags, Alive: r.AliveTags}, nil
}
