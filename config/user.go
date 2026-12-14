package config

import (
	"time"
)

type UserConfig struct {
	HTTP          HTTPConfig          `yaml:"http"`
	Postgres      PostgresConfig      `yaml:"postgres"`
	Logger        LoggerConfig        `yaml:"logger"`
	JWT           JWTConfig           `yaml:"jwt"`
	MinIO         MinIOConfig         `yaml:"minio"`
	Redis         RedisConfig         `yaml:"redis"`
	Kafka         KafkaConfig         `yaml:"kafka"`
	AvatarCleanup AvatarCleanupConfig `yaml:"avatar_cleanup"`
}

type HTTPConfig struct {
	Addr            string        `yaml:"addr" env:"HTTP_ADDR"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout" env:"HTTP_SHUTDOWN_TIMEOUT"`
}

type PostgresConfig struct {
	Host     string        `yaml:"host" env:"POSTGRES_HOST"`
	Port     string        `yaml:"port" env:"POSTGRES_PORT"`
	User     string        `yaml:"user" env:"POSTGRES_USER"`
	Password string        `yaml:"password" env:"POSTGRES_PASSWORD"`
	DB       string        `yaml:"db" env:"POSTGRES_DB"`
	SSLMode  string        `yaml:"sslmode" env:"POSTGRES_SSLMODE"`
	Timeout  time.Duration `yaml:"timeout" env:"POSTGRES_TIMEOUT"`
}

type LoggerConfig struct {
	Level  string `yaml:"level" env:"LOGGER_LEVEL"`
	Folder string `yaml:"folder" env:"LOGGER_FOLDER"`
}

type JWTConfig struct {
	AccessSecret      string        `yaml:"access_secret" env:"JWT_ACCESS_SECRET"`
	RefreshSecret     string        `yaml:"refresh_secret" env:"JWT_REFRESH_SECRET"`
	AccessExpiration  time.Duration `yaml:"access_expiration" env:"JWT_ACCESS_EXPIRATION"`
	RefreshExpiration time.Duration `yaml:"refresh_expiration" env:"JWT_REFRESH_EXPIRATION"`
}

type MinIOConfig struct {
	Endpoint  string        `yaml:"endpoint" env:"MINIO_ENDPOINT"`
	AccessKey string        `yaml:"access_key" env:"MINIO_ACCESS_KEY"`
	SecretKey string        `yaml:"secret_key" env:"MINIO_SECRET_KEY"`
	Bucket    string        `yaml:"bucket" env:"MINIO_BUCKET"`
	UseSSL    bool          `yaml:"use_ssl" env:"MINIO_USE_SSL"`
	Timeout   time.Duration `yaml:"timeout" env:"MINIO_TIMEOUT"`
}

type RedisConfig struct {
	Addr     string        `yaml:"addr" env:"REDIS_ADDR"`
	Password string        `yaml:"password" env:"REDIS_PASSWORD"`
	DB       int           `yaml:"db" env:"REDIS_DB"`
	TTL      time.Duration `yaml:"ttl" env:"REDIS_TTL"`
	Timeout  time.Duration `yaml:"timeout" env:"REDIS_TIMEOUT"`
}

type KafkaConfig struct {
	Brokers []string      `yaml:"brokers" env:"KAFKA_BROKERS" env-separator:","`
	Topic   string        `yaml:"topic" env:"KAFKA_TOPIC"`
	Timeout time.Duration `yaml:"timeout" env:"KAFKA_TIMEOUT"`
}

type AvatarCleanupConfig struct {
	Schedule  string        `yaml:"schedule" env:"AVATAR_CLEANUP_SCHEDULE"`
	Timezone  string        `yaml:"timezone" env:"AVATAR_CLEANUP_TIMEZONE"`
	Retention time.Duration `yaml:"retention" env:"AVATAR_CLEANUP_RETENTION"`
	BatchSize int           `yaml:"batch_size" env:"AVATAR_CLEANUP_BATCH_SIZE"`
}

func NewUserConfig(configPath string) (*UserConfig, error) {
	cfg := &UserConfig{}

	if err := load(configPath, cfg, cfg.Validate); err != nil {
		return nil, err
	}

	return cfg, nil
}
