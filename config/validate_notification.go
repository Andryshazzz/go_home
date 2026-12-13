package config

import "errors"

func (c *NotificationConfig) Validate() error {
	var errs []error

	errs = append(errs, validateHTTP(c.HTTP.Addr, c.HTTP.ShutdownTimeout, "NOTIFICATION_")...)
	errs = append(errs, validateLogger(c.Logger.Level, c.Logger.Folder, "NOTIFICATION_")...)
	errs = append(errs, validateJWTAccessSecret(c.JWT.AccessSecret)...)

	return errors.Join(errs...)
}
