package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func watchSnapshots(ctx context.Context, interval time.Duration, stderr io.Writer, save func() error) error {
	if interval <= 0 {
		return fmt.Errorf("save interval must be positive")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := save(); err != nil {
			fmt.Fprintln(stderr, "tmux-revive: save:", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}
