package notification

import (
	"context"
	"fmt"

	"go_home/config"
	httpmiddleware "go_home/internal/middleware"
	ws "go_home/internal/notification"
	httpserver "go_home/pkg/httpserver/server"
	"go_home/pkg/jwt"
	"go_home/pkg/kafka"
	"go_home/pkg/logger"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"
)

type Container struct {
	cfg    *config.NotificationConfig
	logger *logger.Logger
	server *httpserver.HTTPServer
	hub    *ws.Hub

	consumer *kafka.Consumer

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

	if err := c.initHTTPServer(); err != nil {
		return fmt.Errorf("init http server: %w", err)
	}

	if err := c.initConsumer(); err != nil {
		return fmt.Errorf("init kafka consumer: %w", err)
	}
	c.logger.Info("kafka consumer ready",
		zap.Strings("brokers", c.cfg.Kafka.Brokers),
		zap.String("topic", c.cfg.Kafka.Topic),
		zap.String("group_id", c.cfg.Kafka.GroupID),
	)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		c.consumer.Run(runCtx, ws.NewTransferEventHandler(c.hub, c.logger).Handle)
	}()

	err := c.server.Run(runCtx)

	cancel()
	<-consumerDone
	c.consumer.Close()
	c.hub.Close()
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

func (c *Container) initConsumer() error {
	consumer, err := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:         c.cfg.Kafka.Brokers,
		Topic:           c.cfg.Kafka.Topic,
		GroupID:         c.cfg.Kafka.GroupID,
		Timeout:         c.cfg.Kafka.Timeout,
		ShutdownTimeout: c.cfg.HTTP.ShutdownTimeout,
	}, c.logger)
	if err != nil {
		return err
	}

	c.consumer = consumer

	return nil
}

func (c *Container) initHTTPServer() error {
	verifier, err := jwt.NewVerifier(c.cfg.JWT.AccessSecret)
	if err != nil {
		return fmt.Errorf("init jwt verifier: %w", err)
	}

	c.hub = ws.NewHub()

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

	serviceAuth := httpmiddleware.NewServiceAuth(c.cfg.Internal.ServiceToken)
	ws.NewHandler(c.hub, verifier).RegisterRoutes(router, serviceAuth.Handle())
	router.GET("/metrics", gin.WrapH(promhttp.Handler()))

	c.server = server

	return nil
}
