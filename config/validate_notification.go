package config

import (
	"errors"
	"strings"
)

func (c *NotificationConfig) Validate() error {
	var errs []error

	errs = append(errs, validateHTTP(c.HTTP.Addr, c.HTTP.ShutdownTimeout, "NOTIFICATION_")...)
	errs = append(errs, validateLogger(c.Logger.Level, c.Logger.Folder, "NOTIFICATION_")...)
	errs = append(errs, validateJWTAccessSecret(c.JWT.AccessSecret)...)
	if len(c.Internal.ServiceToken) < minJWTSecretLen {
		errs = append(errs, fieldError("internal.service_token", "NOTIFICATION_SERVICE_TOKEN",
			"must be at least %d bytes (got %d)", minJWTSecretLen, len(c.Internal.ServiceToken)))
	}
	errs = append(errs, validateKafka(c.Kafka.Brokers, c.Kafka.Topic, c.Kafka.Timeout)...)
	if strings.TrimSpace(c.Kafka.GroupID) == "" {
		errs = append(errs, fieldError("kafka.group_id", "KAFKA_GROUP_ID", "is required"))
	}

	return errors.Join(errs...)
}
