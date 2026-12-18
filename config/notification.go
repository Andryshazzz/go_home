package config

import "time"

type NotificationConfig struct {
	HTTP     NotificationHTTPConfig     `yaml:"http"`
	Logger   NotificationLoggerConfig   `yaml:"logger"`
	JWT      NotificationJWTConfig      `yaml:"jwt"`
	Internal NotificationInternalConfig `yaml:"internal"`
	Kafka    NotificationKafkaConfig    `yaml:"kafka"`
}

type NotificationHTTPConfig struct {
	Addr            string        `yaml:"addr" env:"NOTIFICATION_HTTP_ADDR"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout" env:"NOTIFICATION_HTTP_SHUTDOWN_TIMEOUT"`
}

type NotificationLoggerConfig struct {
	Level  string `yaml:"level" env:"NOTIFICATION_LOGGER_LEVEL"`
	Folder string `yaml:"folder" env:"NOTIFICATION_LOGGER_FOLDER"`
}

type NotificationJWTConfig struct {
	AccessSecret string `yaml:"access_secret" env:"JWT_ACCESS_SECRET"`
}

type NotificationInternalConfig struct {
	ServiceToken string `yaml:"service_token" env:"NOTIFICATION_SERVICE_TOKEN"`
}

type NotificationKafkaConfig struct {
	Brokers []string      `yaml:"brokers" env:"KAFKA_BROKERS" env-separator:","`
	Topic   string        `yaml:"topic" env:"KAFKA_TOPIC"`
	GroupID string        `yaml:"group_id" env:"KAFKA_GROUP_ID"`
	Timeout time.Duration `yaml:"timeout" env:"KAFKA_TIMEOUT"`
}

func NewNotificationConfig(configPath string) (*NotificationConfig, error) {
	cfg := &NotificationConfig{}

	if err := load(configPath, cfg, cfg.Validate); err != nil {
		return nil, err
	}

	return cfg, nil
}
