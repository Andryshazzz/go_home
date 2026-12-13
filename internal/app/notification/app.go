package notification

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"go_home/config"
)

func Run(cfg *config.NotificationConfig) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	c := New(cfg)
	defer c.Stop()

	if err := c.Start(ctx); err != nil {
		return fmt.Errorf("run notification service: %w", err)
	}

	return nil
}
