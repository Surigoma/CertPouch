package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunListenersStopsAllWhenOneFails(t *testing.T) {
	failure := errors.New("admin listen failed")
	stopped := make(chan struct{})
	err := runListeners(context.Background(), []func(context.Context) error{
		func(ctx context.Context) error {
			<-ctx.Done()
			close(stopped)
			return nil
		},
		func(context.Context) error { return failure },
	})
	if !errors.Is(err, failure) {
		t.Fatalf("runListeners error = %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("distribution listener kept running")
	}
}

func TestRunListenersReturnsNilOnShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wait := func(ctx context.Context) error { <-ctx.Done(); return nil }
	if err := runListeners(ctx, []func(context.Context) error{wait, func(ctx context.Context) error { return ctx.Err() }}); err != nil {
		t.Fatalf("shutdown error = %v", err)
	}
}
