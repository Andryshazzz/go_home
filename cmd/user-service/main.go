package main

import (
	"flag"
	"go_home/config"
	"go_home/internal/app/user"
	"log"
)

// @title           go_home API
// @version         1.0
// @description     User service API.
// @host            localhost:8080
// @BasePath        /api/v1
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
func main() {
	configPath := flag.String("config", "./config/user.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.NewUserConfig(*configPath)
	if err != nil {
		log.Fatalf("config error: %s", err)
	}

	if err := user.Run(cfg); err != nil {
		log.Fatalf("app error: %s", err)
	}
}
