package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/arpitjindal97/rtsp-go/internal/app"
	"github.com/arpitjindal97/rtsp-go/internal/config"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to the YAML configuration file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}
	application, err := app.New(cfg, log.Default())
	if err != nil {
		log.Fatalf("initialize: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	log.Printf("RTSP server listening on %s", cfg.Server.Listen)
	for _, stream := range cfg.Streams {
		log.Printf("stream=%s output=rtsp://localhost%s/%s source=%s", stream.Name, cfg.Server.Listen, stream.OutputPath, stream.Source)
	}
	if err := application.Run(ctx); err != nil {
		log.Fatalf("run: %v", err)
	}
}
