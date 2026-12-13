package notification

import (
	"context"
	"fmt"
	"net/http"

	"go_home/config"
	httpmiddleware "go_home/internal/middleware"
	httpserver "go_home/pkg/httpserver/server"
	"go_home/pkg/logger"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type Container struct {
	cfg    *config.NotificationConfig
	logger *logger.Logger
	server *httpserver.HTTPServer

	loggerCloseFn func()
}

func New(cfg *config.NotificationConfig) *Container {
	return &Container{cfg: cfg}
}

func (c *Container) Start(ctx context.Context) error {
	if err := c.initLogger(); err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	c.logger.Info("notification service starting",
		zap.String("http_addr", c.cfg.HTTP.Addr),
		zap.Duration("shutdown_timeout", c.cfg.HTTP.ShutdownTimeout),
	)

	c.initHTTPServer()

	err := c.server.Run(ctx)
	if err != nil {
		c.logger.Error("notification service stopped with error", zap.Error(err))
	} else {
		c.logger.Info("notification service stopped")
	}

	return err
}

func (c *Container) Stop() {
	loggerClose := c.loggerCloseFn
	if loggerClose == nil && c.logger != nil {
		loggerClose = c.logger.Close
	}
	if loggerClose != nil {
		loggerClose()
	}
}

func (c *Container) initLogger() error {
	log, err := logger.NewLogger(logger.Config{
		Level:  c.cfg.Logger.Level,
		Folder: c.cfg.Logger.Folder,
	})
	if err != nil {
		return err
	}

	c.logger = log

	return nil
}

func (c *Container) initHTTPServer() {
	server := httpserver.NewHTTPServer(
		httpserver.Config{
			Addr:            c.cfg.HTTP.Addr,
			ShutdownTimeout: c.cfg.HTTP.ShutdownTimeout,
		},
		c.logger,
	)

	router := server.Router()

	router.Use(gin.Recovery())
	router.Use(httpmiddleware.RequestID())
	router.Use(httpmiddleware.RequestLogger(c.logger))

	router.GET("/healthz", func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	c.server = server
}
