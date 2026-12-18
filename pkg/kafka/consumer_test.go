package kafka

import (
	"context"
	"testing"
	"time"
)

func TestBatchContextSurvivesCancelUntilShutdownTimeout(t *testing.T) {
	c := &Consumer{shutdownTimeout: 100 * time.Millisecond}

	ctx, cancel := context.WithCancel(context.Background())
	batchCtx, release := c.batchContext(ctx)
	defer release()

	cancel()

	select {
	case <-batchCtx.Done():
		t.Fatal("batch context canceled together with parent")
	case <-time.After(30 * time.Millisecond):
	}

	select {
	case <-batchCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("batch context not canceled after shutdown timeout")
	}
}

func TestBatchContextReleaseWithoutCancel(t *testing.T) {
	c := &Consumer{shutdownTimeout: time.Hour}

	batchCtx, release := c.batchContext(context.Background())
	release()

	if batchCtx.Err() == nil {
		t.Fatal("release must cancel batch context")
	}
}
