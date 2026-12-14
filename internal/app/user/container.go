package user

import (
	"context"
	"fmt"
	"go_home/config"
	"go_home/internal/avatarcleanup"
	authservice "go_home/internal/domain/services/auth"
	avatarservice "go_home/internal/domain/services/avatar"
	profileservice "go_home/internal/domain/services/profile"
	transferservice "go_home/internal/domain/services/transfer"
	authhandler "go_home/internal/endpoint/controller/http/auth"
	avatarhandler "go_home/internal/endpoint/controller/http/avatar"
	profilehandler "go_home/internal/endpoint/controller/http/profile"
	transferhandler "go_home/internal/endpoint/controller/http/transfer"
	transferpublisher "go_home/internal/infrastructure/publisher/transfer"
	authrepository "go_home/internal/infrastructure/repository/auth"
	avatarrepository "go_home/internal/infrastructure/repository/avatar"
	profilerepository "go_home/internal/infrastructure/repository/profile"
	transferrepository "go_home/internal/infrastructure/repository/transfer"
	httpmiddleware "go_home/internal/middleware"
	"go_home/internal/objectstore"
	"go_home/pkg/cache"
	"go_home/pkg/database"
	httpserver "go_home/pkg/httpserver/server"
	"go_home/pkg/jwt"
	"go_home/pkg/kafka"
	"go_home/pkg/logger"

	"go_home/docs"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.uber.org/zap"
)

type Container struct {
	cfg            *config.UserConfig
	logger         *logger.Logger
	pool           *database.ConnectionPool
	server         *httpserver.HTTPServer
	jwtService     *jwt.Service
	objectStore    *objectstore.Client
	redis          *cache.Client
	avatarCleanup  *avatarcleanup.Module
	cleanupService *avatarservice.CleanupService

	authRepository *authrepository.AuthRepository
	authService    *authservice.AuthService
	authHandler    *authhandler.AuthHTTPHandler

	profileRepository *profilerepository.ProfileRepository
	profileService    *profileservice.ProfileService
	profileHandler    *profilehandler.ProfileHTTPHandler

	avatarRepository *avatarrepository.AvatarRepository
	avatarService    *avatarservice.AvatarService
	avatarHandler    *avatarhandler.AvatarHTTPHandler

	balanceRepository *transferrepository.TransferRepository
	transferService   *transferservice.TransferService
	transferPublisher *transferpublisher.TransferPublisher
	kafkaProducer     *kafka.Producer
	transferHandler   *transferhandler.TransferHTTPHandler

	profileShutdownFn func(ctx context.Context) error
	redisCloseFn      func() error
	poolCloseFn       func()
	loggerCloseFn     func()
}

func New(cfg *config.UserConfig) *Container {
	return &Container{cfg: cfg}
}

func (c *Container) Start(ctx context.Context) error {
	if err := c.initLogger(); err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	c.logger.Info("application starting",
		zap.String("http_addr", c.cfg.HTTP.Addr),
		zap.Duration("shutdown_timeout", c.cfg.HTTP.ShutdownTimeout),
	)

	if err := c.initDatabase(ctx); err != nil {
		c.logger.Error("init database failed", zap.Error(err))
		return fmt.Errorf("init database: %w", err)
	}
	c.logger.Info("database connected",
		zap.String("host", c.cfg.Postgres.Host),
		zap.String("port", c.cfg.Postgres.Port),
		zap.String("db", c.cfg.Postgres.DB),
	)

	if err := c.initObjectStore(ctx); err != nil {
		return fmt.Errorf("init object storage: %w", err)
	}
	c.logger.Info("object storage ready",
		zap.String("endpoint", c.cfg.MinIO.Endpoint),
		zap.String("bucket", c.cfg.MinIO.Bucket),
	)

	if err := c.initRedis(ctx); err != nil {
		return fmt.Errorf("init redis: %w", err)
	}
	c.logger.Info("redis ready",
		zap.String("redis_addr", c.cfg.Redis.Addr),
	)

	if err := c.initKafka(); err != nil {
		return fmt.Errorf("init kafka: %w", err)
	}
	c.logger.Info("kafka producer ready",
		zap.Strings("brokers", c.cfg.Kafka.Brokers),
		zap.String("topic", c.cfg.Kafka.Topic),
	)

	if err := c.initAvatarCleanup(); err != nil {
		c.logger.Error("init avatar cleanup failed", zap.Error(err))
		return fmt.Errorf("init avatar cleanup: %w", err)
	}

	if err := c.initHTTPServer(); err != nil {
		c.logger.Error("init HTTP server failed", zap.Error(err))
		return fmt.Errorf("init HTTP server: %w", err)
	}

	if err := c.avatarCleanup.Start(); err != nil {
		c.logger.Error("start avatar cleanup failed", zap.Error(err))
		return fmt.Errorf("start avatar cleanup: %w", err)
	}
	c.logger.Info("background worker started", zap.String("queue", avatarcleanup.Queue))

	err := c.server.Run(ctx)

	if err != nil {
		c.logger.Error("application stopped with error", zap.Error(err))
	} else {
		c.logger.Info("application stopped")
	}

	return err
}

func (c *Container) Stop() {
	if c.avatarCleanup != nil {
		c.avatarCleanup.Stop()
	}

	profileShutdown := c.profileShutdownFn
	if profileShutdown == nil && c.profileService != nil {
		profileShutdown = c.profileService.Shutdown
	}

	if profileShutdown != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), c.cfg.HTTP.ShutdownTimeout)
		if err := profileShutdown(shutdownCtx); err != nil {
			c.logger.Error("wait profile cache loads failed", zap.Error(err))
		}
		cancel()
	}

	redisClose := c.redisCloseFn
	if redisClose == nil && c.redis != nil {
		redisClose = c.redis.Close
	}

	if redisClose != nil {
		if err := redisClose(); err != nil {
			c.logger.Error("close redis failed", zap.Error(err))
		}
	}

	if c.kafkaProducer != nil {
		c.kafkaProducer.Close()
	}

	poolClose := c.poolCloseFn
	if poolClose == nil && c.pool != nil {
		poolClose = c.pool.Close
	}
	if poolClose != nil {
		poolClose()
	}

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

func (c *Container) initDatabase(ctx context.Context) error {
	pool, err := database.NewConnectionPool(ctx, database.Config{
		Host:     c.cfg.Postgres.Host,
		Port:     c.cfg.Postgres.Port,
		User:     c.cfg.Postgres.User,
		Password: c.cfg.Postgres.Password,
		DB:       c.cfg.Postgres.DB,
		SSLMode:  c.cfg.Postgres.SSLMode,
		Timeout:  c.cfg.Postgres.Timeout,
	})
	if err != nil {
		return err
	}
	c.pool = pool
	return nil
}

func (c *Container) initHTTPServer() error {
	server, err := c.getHTTPServer()
	if err != nil {
		return fmt.Errorf("init HTTP server: %w", err)
	}
	c.server = server

	return nil

}

func (c *Container) initObjectStore(ctx context.Context) error {
	store, err := objectstore.New(ctx, objectstore.Config{
		Endpoint:  c.cfg.MinIO.Endpoint,
		AccessKey: c.cfg.MinIO.AccessKey,
		SecretKey: c.cfg.MinIO.SecretKey,
		Bucket:    c.cfg.MinIO.Bucket,
		UseSSL:    c.cfg.MinIO.UseSSL,
		Timeout:   c.cfg.MinIO.Timeout,
	}, c.logger)
	if err != nil {
		return err
	}

	c.objectStore = store

	return nil
}

func (c *Container) initRedis(ctx context.Context) error {
	client, err := cache.New(ctx, cache.Config{
		Addr:     c.cfg.Redis.Addr,
		Password: c.cfg.Redis.Password,
		DB:       c.cfg.Redis.DB,
		Timeout:  c.cfg.Redis.Timeout,
	}, c.logger)
	if err != nil {
		return err
	}

	c.redis = client

	return nil
}

func (c *Container) initKafka() error {
	producer, err := kafka.NewProducer(kafka.ProducerConfig{
		Brokers: c.cfg.Kafka.Brokers,
		Topic:   c.cfg.Kafka.Topic,
		Timeout: c.cfg.Kafka.Timeout,
	})
	if err != nil {
		return err
	}

	c.kafkaProducer = producer

	return nil
}

func (c *Container) initAvatarCleanup() error {
	module, err := avatarcleanup.New(avatarcleanup.Config{
		Schedule:  c.cfg.AvatarCleanup.Schedule,
		Timezone:  c.cfg.AvatarCleanup.Timezone,
		Retention: c.cfg.AvatarCleanup.Retention,
		BatchSize: c.cfg.AvatarCleanup.BatchSize,
	}, avatarcleanup.Deps{
		Redis: asynq.RedisClientOpt{
			Addr:     c.cfg.Redis.Addr,
			Password: c.cfg.Redis.Password,
			DB:       c.cfg.Redis.DB,
		},
		Repo:    c.getAvatarRepository(),
		Storage: c.objectStore,
		Log:     c.logger,
	})
	if err != nil {
		return err
	}

	c.avatarCleanup = module

	return nil
}

func (c *Container) getJWTService() (*jwt.Service, error) {
	if c.jwtService == nil {
		service, err := jwt.NewJWTService(jwt.Config{
			AccessSecret:      c.cfg.JWT.AccessSecret,
			RefreshSecret:     c.cfg.JWT.RefreshSecret,
			AccessExpiration:  c.cfg.JWT.AccessExpiration,
			RefreshExpiration: c.cfg.JWT.RefreshExpiration,
		})
		if err != nil {
			return nil, fmt.Errorf("create JWT service: %w", err)
		}

		c.jwtService = service
	}

	return c.jwtService, nil
}

func (c *Container) getLogger() *logger.Logger {
	if c.logger == nil {
		log, err := logger.NewLogger(logger.Config{
			Level:  c.cfg.Logger.Level,
			Folder: c.cfg.Logger.Folder,
		})
		if err != nil {
			panic(fmt.Errorf("failed to create logger: %w", err))
		}
		c.logger = log
	}
	return c.logger
}

func (c *Container) getPool() *database.ConnectionPool {
	if c.pool == nil {
		pool, err := database.NewConnectionPool(context.Background(), database.Config{
			Host:     c.cfg.Postgres.Host,
			Port:     c.cfg.Postgres.Port,
			User:     c.cfg.Postgres.User,
			Password: c.cfg.Postgres.Password,
			DB:       c.cfg.Postgres.DB,
			SSLMode:  c.cfg.Postgres.SSLMode,
			Timeout:  c.cfg.Postgres.Timeout,
		})
		if err != nil {
			panic(fmt.Errorf("failed to create database pool: %w", err))
		}
		c.pool = pool
	}
	return c.pool
}

func (c *Container) getHTTPServer() (*httpserver.HTTPServer, error) {
	if c.server != nil {
		return c.server, nil
	}

	log := c.getLogger()

	jwtService, err := c.getJWTService()
	if err != nil {
		return nil, fmt.Errorf("get JWT service: %w", err)
	}

	server := httpserver.NewHTTPServer(
		httpserver.Config{
			Addr:            c.cfg.HTTP.Addr,
			ShutdownTimeout: c.cfg.HTTP.ShutdownTimeout,
		},
		log,
	)

	router := server.Router()

	router.Use(gin.Recovery())
	router.Use(httpmiddleware.RequestID())
	router.Use(httpmiddleware.RequestLogger(log))

	c.registerSwagger(router)

	apiV1 := router.Group("/api/v1")

	c.getAuthHandler().RegisterRoutes(apiV1)

	protected := apiV1.Group("")
	protected.Use(httpmiddleware.NewJWTAuth(jwtService).Handle())

	c.getProfileHandler().RegisterRoutes(protected)
	c.getAvatarHandler().RegisterRoutes(protected)
	c.getTransferHandler().RegisterRoutes(protected)

	c.server = server

	return c.server, nil
}

func (c *Container) getAuthRepository() *authrepository.AuthRepository {
	if c.authRepository == nil {
		c.authRepository = authrepository.NewAuthRepository(
			c.getPool(),
		)
	}

	return c.authRepository
}

func (c *Container) getAuthService() *authservice.AuthService {
	if c.authService == nil {
		jwtService, err := c.getJWTService()
		if err != nil {
			panic(fmt.Errorf("get JWT service: %w", err))
		}

		c.authService = authservice.NewAuthService(
			c.getAuthRepository(),
			jwtService,
		)
	}

	return c.authService
}

func (c *Container) getAuthHandler() *authhandler.AuthHTTPHandler {
	if c.authHandler == nil {
		c.authHandler = authhandler.NewAuthHTTPHandler(
			c.getAuthService(),
		)
	}

	return c.authHandler
}

func (c *Container) getProfileHandler() *profilehandler.ProfileHTTPHandler {
	if c.profileHandler == nil {
		c.profileHandler = profilehandler.NewProfileHTTPHandler(
			c.getProfileService(),
		)
	}

	return c.profileHandler
}

func (c *Container) getProfileService() *profileservice.ProfileService {
	if c.profileService == nil {
		if c.objectStore == nil || c.redis == nil {
			panic("object store and redis must be initialized before building the HTTP server")
		}

		c.profileService = profileservice.NewProfileService(
			c.getProfileRepository(),
			c.objectStore,
			c.redis,
			c.cfg.Redis.TTL,
		)
	}

	return c.profileService
}

func (c *Container) getProfileRepository() *profilerepository.ProfileRepository {
	if c.profileRepository == nil {
		c.profileRepository = profilerepository.NewProfileRepository(c.getPool())
	}

	return c.profileRepository
}

func (c *Container) getAvatarRepository() *avatarrepository.AvatarRepository {
	if c.avatarRepository == nil {
		c.avatarRepository = avatarrepository.NewAvatarRepository(c.getPool())
	}

	return c.avatarRepository
}

func (c *Container) getAvatarService() *avatarservice.AvatarService {
	if c.avatarService == nil {
		if c.objectStore == nil {
			panic("object store is not initialized: call initObjectStore before building the HTTP server")
		}

		c.avatarService = avatarservice.NewAvatarService(
			c.getAvatarRepository(),
			c.objectStore,
			c.getLogger(),
		)
	}

	return c.avatarService
}

func (c *Container) getAvatarHandler() *avatarhandler.AvatarHTTPHandler {
	if c.avatarHandler == nil {
		c.avatarHandler = avatarhandler.NewAvatarHTTPHandler(c.getAvatarService(), c.getCleanupService())
	}

	return c.avatarHandler
}

func (c *Container) getBalanceRepository() *transferrepository.TransferRepository {
	if c.balanceRepository == nil {
		c.balanceRepository = transferrepository.NewTransferRepository(c.getPool())
	}

	return c.balanceRepository
}

func (c *Container) getTransferPublisher() *transferpublisher.TransferPublisher {
	if c.transferPublisher == nil {
		if c.kafkaProducer == nil {
			panic("kafka producer is not initialized: call initKafka before building the HTTP server")
		}

		c.transferPublisher = transferpublisher.NewTransferPublisher(c.kafkaProducer)
	}

	return c.transferPublisher
}

func (c *Container) getTransferService() *transferservice.TransferService {
	if c.transferService == nil {
		c.transferService = transferservice.NewTransferService(
			c.getPool(),
			c.getBalanceRepository(),
			c.getTransferPublisher(),
			c.getLogger(),
		)
	}

	return c.transferService
}

func (c *Container) getTransferHandler() *transferhandler.TransferHTTPHandler {
	if c.transferHandler == nil {
		c.transferHandler = transferhandler.NewTransferHTTPHandler(c.getTransferService())
	}

	return c.transferHandler
}

func (c *Container) getCleanupService() *avatarservice.CleanupService {
	if c.cleanupService == nil {
		if c.avatarCleanup == nil {
			panic("avatar cleanup is not initialized: call initAvatarCleanup before building the HTTP server")
		}

		c.cleanupService = avatarservice.NewCleanupService(c.avatarCleanup.Queue, c.getLogger())
	}

	return c.cleanupService
}

func (c *Container) registerSwagger(router gin.IRoutes) {
	if docs.SwaggerInfo.ReadDoc() == "" {
		c.getLogger().Warn("Swagger documentation is empty, skipping registration")

		return
	}

	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
}
