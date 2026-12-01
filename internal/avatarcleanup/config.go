package avatarcleanup

import (
	"errors"
	"fmt"
	"time"

	"github.com/robfig/cron/v3"
)

type Config struct {
	Schedule  string
	Timezone  string
	Retention time.Duration
	BatchSize int
}

func (c Config) Location() (*time.Location, error) {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return nil, fmt.Errorf("timezone %q: %w", c.Timezone, err)
	}

	return loc, nil
}

func (c Config) Validate() error {
	var errs []error

	if _, err := cron.ParseStandard(c.Schedule); err != nil {
		errs = append(errs, fmt.Errorf(`schedule %q must be a cron expression such as "0 3 * * *": %w`, c.Schedule, err))
	}
	if _, err := c.Location(); err != nil {
		errs = append(errs, err)
	}
	if c.Retention <= 0 {
		errs = append(errs, fmt.Errorf("retention must be greater than zero (got %s)", c.Retention))
	}
	if c.BatchSize < 1 || c.BatchSize > 1000 {
		errs = append(errs, fmt.Errorf("batch size must be between 1 and 1000 (got %d)", c.BatchSize))
	}

	return errors.Join(errs...)
}
