package user

import (
	"context"
	"fmt"
	"go_home/config"

	"os"
	"os/signal"
	"syscall"
)

func Run(cfg *config.UserConfig) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	c := New(cfg)
	defer c.Stop()

	if err := c.Start(ctx); err != nil {
		return fmt.Errorf("run user service: %w", err)
	}

	return nil
}
