package notification

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var websocketConnections = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "notification_websocket_connections",
	Help: "Number of active websocket connections.",
})
