package main

import (
	"flag"
	"log"

	"go_home/config"
	"go_home/internal/app/notification"
)

func main() {
	configPath := flag.String("config", "./config/notification.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.NewNotificationConfig(*configPath)
	if err != nil {
		log.Fatalf("config error: %s", err)
	}

	if err := notification.Run(cfg); err != nil {
		log.Fatalf("app error: %s", err)
	}
}
