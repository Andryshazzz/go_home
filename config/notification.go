package config

import "time"

type NotificationConfig struct {
	HTTP   NotificationHTTPConfig   `yaml:"http"`
	Logger NotificationLoggerConfig `yaml:"logger"`
	JWT    NotificationJWTConfig    `yaml:"jwt"`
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

func NewNotificationConfig(configPath string) (*NotificationConfig, error) {
	cfg := &NotificationConfig{}

	if err := load(configPath, cfg, cfg.Validate); err != nil {
		return nil, err
	}

	return cfg, nil
}
