package notification

import "time"

type EventType string

const (
	EventNotification EventType = "notification"
)

type Event struct {
	Type      EventType `json:"type"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

func NewNotificationEvent(message string) Event {
	return Event{
		Type:      EventNotification,
		Message:   message,
		CreatedAt: time.Now().UTC(),
	}
}
