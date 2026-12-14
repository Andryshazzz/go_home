package config

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const minJWTSecretLen = 32

var (
	allowedLogLevels = []string{"debug", "info", "warn", "error"}
	allowedSSLModes  = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}
)

var bucketNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func (c *UserConfig) Validate() error {
	var errs []error

	add := func(key, env, format string, args ...any) {
		errs = append(errs, fieldError(key, env, format, args...))
	}

	// HTTP
	errs = append(errs, validateHTTP(c.HTTP.Addr, c.HTTP.ShutdownTimeout, "")...)

	// PostgreSQL
	if strings.TrimSpace(c.Postgres.Host) == "" {
		add("postgres.host", "POSTGRES_HOST", "is required")
	}
	if err := validatePort(c.Postgres.Port); err != nil {
		add("postgres.port", "POSTGRES_PORT", "%v", err)
	}
	if strings.TrimSpace(c.Postgres.User) == "" {
		add("postgres.user", "POSTGRES_USER", "is required")
	}
	if c.Postgres.Password == "" {
		add("postgres.password", "POSTGRES_PASSWORD", "is required")
	}
	if strings.TrimSpace(c.Postgres.DB) == "" {
		add("postgres.db", "POSTGRES_DB", "is required")
	}
	if !slices.Contains(allowedSSLModes, c.Postgres.SSLMode) {
		add("postgres.sslmode", "POSTGRES_SSLMODE", "must be one of %s (got %q)",
			strings.Join(allowedSSLModes, ", "), c.Postgres.SSLMode)
	}
	if c.Postgres.Timeout <= 0 {
		add("postgres.timeout", "POSTGRES_TIMEOUT", "must be greater than zero (got %s)", c.Postgres.Timeout)
	}

	// Logger
	errs = append(errs, validateLogger(c.Logger.Level, c.Logger.Folder, "")...)

	// JWT
	errs = append(errs, validateJWTAccessSecret(c.JWT.AccessSecret)...)

	if len(c.JWT.RefreshSecret) < minJWTSecretLen {
		add("jwt.refresh_secret", "JWT_REFRESH_SECRET", "must be at least %d bytes (got %d)", minJWTSecretLen, len(c.JWT.RefreshSecret))
	}

	if c.JWT.AccessExpiration <= 0 {
		add("jwt.access_expiration", "JWT_ACCESS_EXPIRATION", "must be greater than zero (got %s)", c.JWT.AccessExpiration)
	}
	if c.JWT.RefreshExpiration <= 0 {
		add("jwt.refresh_expiration", "JWT_REFRESH_EXPIRATION", "must be greater than zero (got %s)", c.JWT.RefreshExpiration)
	}
	if c.JWT.AccessExpiration > 0 && c.JWT.RefreshExpiration > 0 &&
		c.JWT.AccessExpiration >= c.JWT.RefreshExpiration {
		errs = append(errs, fmt.Errorf(
			"jwt: access_expiration (%s) must be shorter than refresh_expiration (%s)",
			c.JWT.AccessExpiration, c.JWT.RefreshExpiration,
		))
	}

	// MinIO
	if err := validateEndpoint(c.MinIO.Endpoint); err != nil {
		add("minio.endpoint", "MINIO_ENDPOINT", "%v", err)
	}
	if c.MinIO.AccessKey == "" {
		add("minio.access_key", "MINIO_ACCESS_KEY", "is required (set it in the environment, not in git)")
	}
	if c.MinIO.SecretKey == "" {
		add("minio.secret_key", "MINIO_SECRET_KEY", "is required (set it in the environment, not in git)")
	}
	if !bucketNameRe.MatchString(c.MinIO.Bucket) {
		add("minio.bucket", "MINIO_BUCKET", "must be 3-63 chars: lowercase letters, digits, dots and hyphens (got %q)", c.MinIO.Bucket)
	}
	if c.MinIO.Timeout <= 0 {
		add("minio.timeout", "MINIO_TIMEOUT", "must be greater than zero (got %s)", c.MinIO.Timeout)
	}

	// Redis
	if err := validateEndpoint(c.Redis.Addr); err != nil {
		add("redis.addr", "REDIS_ADDR", "%v", err)
	}
	if c.Redis.Password == "" {
		add("redis.password", "REDIS_PASSWORD", "is required (set it in the environment, not in git)")
	}
	if c.Redis.DB < 0 {
		add("redis.db", "REDIS_DB", "must not be negative (got %d)", c.Redis.DB)
	}
	if c.Redis.TTL <= 0 {
		add("redis.ttl", "REDIS_TTL", "must be greater than zero (got %s)", c.Redis.TTL)
	}
	if c.Redis.Timeout <= 0 {
		add("redis.timeout", "REDIS_TIMEOUT", "must be greater than zero (got %s)", c.Redis.Timeout)
	}

	// Kafka
	errs = append(errs, validateKafka(c.Kafka.Brokers, c.Kafka.Topic, c.Kafka.Timeout)...)

	// Avatar cleanup
	if _, err := cron.ParseStandard(c.AvatarCleanup.Schedule); err != nil {
		add("avatar_cleanup.schedule", "AVATAR_CLEANUP_SCHEDULE",
			`must be a cron expression such as "0 3 * * *" (got %q): %v`, c.AvatarCleanup.Schedule, err)
	}
	if _, err := time.LoadLocation(c.AvatarCleanup.Timezone); err != nil {
		add("avatar_cleanup.timezone", "AVATAR_CLEANUP_TIMEZONE",
			"unknown time zone %q (use an IANA name such as UTC or Europe/Moscow)", c.AvatarCleanup.Timezone)
	}
	if c.AvatarCleanup.Retention <= 0 {
		add("avatar_cleanup.retention", "AVATAR_CLEANUP_RETENTION", "must be greater than zero (got %s)", c.AvatarCleanup.Retention)
	}
	if c.AvatarCleanup.BatchSize < 1 || c.AvatarCleanup.BatchSize > 1000 {
		add("avatar_cleanup.batch_size", "AVATAR_CLEANUP_BATCH_SIZE", "must be between 1 and 1000 (got %d)", c.AvatarCleanup.BatchSize)
	}

	return errors.Join(errs...)
}

func validateHTTP(addr string, shutdownTimeout time.Duration, envPrefix string) []error {
	var errs []error

	if err := validateAddr(addr); err != nil {
		errs = append(errs, fieldError("http.addr", envPrefix+"HTTP_ADDR", "%v", err))
	}
	if shutdownTimeout <= 0 {
		errs = append(errs, fieldError("http.shutdown_timeout", envPrefix+"HTTP_SHUTDOWN_TIMEOUT",
			"must be greater than zero (got %s)", shutdownTimeout))
	}

	return errs
}

func validateLogger(level, folder, envPrefix string) []error {
	var errs []error

	if !slices.Contains(allowedLogLevels, strings.ToLower(level)) {
		errs = append(errs, fieldError("logger.level", envPrefix+"LOGGER_LEVEL", "must be one of %s (got %q)",
			strings.Join(allowedLogLevels, ", "), level))
	}
	if strings.TrimSpace(folder) == "" {
		errs = append(errs, fieldError("logger.folder", envPrefix+"LOGGER_FOLDER", "is required"))
	}

	return errs
}

func validateKafka(brokers []string, topic string, timeout time.Duration) []error {
	var errs []error

	if len(brokers) == 0 {
		errs = append(errs, fieldError("kafka.brokers", "KAFKA_BROKERS", "at least one broker is required"))
	}
	for _, broker := range brokers {
		if err := validateAddr(broker); err != nil {
			errs = append(errs, fieldError("kafka.brokers", "KAFKA_BROKERS", "broker %q: %v", broker, err))
		}
	}
	if strings.TrimSpace(topic) == "" {
		errs = append(errs, fieldError("kafka.topic", "KAFKA_TOPIC", "is required"))
	}
	if timeout <= 0 {
		errs = append(errs, fieldError("kafka.timeout", "KAFKA_TIMEOUT", "must be greater than zero (got %s)", timeout))
	}

	return errs
}

func validateJWTAccessSecret(secret string) []error {
	if len(secret) < minJWTSecretLen {
		return []error{fieldError("jwt.access_secret", "JWT_ACCESS_SECRET",
			"must be at least %d bytes (got %d)", minJWTSecretLen, len(secret))}
	}

	return nil
}

func fieldError(key, env, format string, args ...any) error {
	return fmt.Errorf("%s (env %s): %s", key, env, fmt.Sprintf(format, args...))
}

func validateAddr(addr string) error {
	if strings.TrimSpace(addr) == "" {
		return errors.New("is required")
	}

	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf(`must be in host:port form, e.g. ":8080" (%w)`, err)
	}

	return validatePort(port)
}

func validatePort(port string) error {
	if port == "" {
		return errors.New("is required")
	}

	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("must be a number between 1 and 65535 (got %q)", port)
	}

	return nil
}

func validateEndpoint(endpoint string) error {
	if strings.TrimSpace(endpoint) == "" {
		return errors.New("is required")
	}
	if strings.Contains(endpoint, "://") {
		return errors.New(`must not contain a scheme, use host:port (e.g. "localhost:9000"); set minio.use_ssl for https`)
	}

	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" {
		return fmt.Errorf(`must be in host:port form, e.g. "localhost:9000" (got %q)`, endpoint)
	}

	return validatePort(port)
}
