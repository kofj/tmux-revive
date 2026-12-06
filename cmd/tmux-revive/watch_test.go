package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWatchRetriesAfterSaveError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var stderr bytes.Buffer
	saves := 0
	err := watchSnapshots(ctx, time.Millisecond, &stderr, func() error {
		saves++
		if saves == 1 {
			return errors.New("snapshot failed")
		}
		cancel()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if saves != 2 {
		t.Fatalf("got %d saves, want 2", saves)
	}
	if !strings.Contains(stderr.String(), "snapshot failed") {
		t.Fatalf("missing save error in %q", stderr.String())
	}
}
