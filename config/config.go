package config

import (
	"fmt"

	"github.com/ilyakaznacheev/cleanenv"
)

func load(configPath string, cfg any, validate func() error) error {
	if err := cleanenv.ReadConfig(configPath, cfg); err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	if err := validate(); err != nil {
		return fmt.Errorf("invalid config %q:\n%w", configPath, err)
	}

	return nil
}
