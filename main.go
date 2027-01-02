package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/joho/godotenv/autoload"
)

// shutdownTimeout bounds draining in-flight requests and flushing telemetry,
// half each. Cloud Run sends SIGTERM and kills the container 10 seconds later.
const shutdownTimeout = 8 * time.Second

type TabroomConfig struct {
	hostname string
	// apiHostname is Tabroom's separate JSON API, which only starting a section
	// needs; empty disables that.
	apiHostname string
	username    string
	password    string
}
type Config struct {
	addr               string
	tabroomConfig      *TabroomConfig
	dbConnectionString string
}

// run serves until ctx is cancelled (SIGTERM/SIGINT), then stops accepting
// connections, waits for in-flight requests, and flushes telemetry.
func run(ctx context.Context, config *Config) error {
	shutdownTelemetry, err := setupTelemetry(ctx)
	if err != nil {
		return err
	}
	// Flush on every exit path, including NewServer failing at startup, so
	// that failure's telemetry is not lost.
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout/2)
		defer cancel()
		if err := shutdownTelemetry(flushCtx); err != nil {
			log.Printf("error flushing telemetry: %v", err)
		}
	}()

	srv, err := NewServer(config)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr:    config.addr,
		Handler: srv,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("listening on %s\n", httpServer.Addr)
		serveErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("error listening and serving: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	log.Printf("shutting down")
	drainCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout/2)
	defer cancel()
	if err := httpServer.Shutdown(drainCtx); err != nil {
		log.Printf("error draining requests: %v", err)
	}
	return nil
}

func getAddr() string {
	addr := ":8080"
	if port := os.Getenv("PORT"); port != "" {
		addr = ":" + port
	}
	return addr
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, &Config{
		addr: getAddr(),
		tabroomConfig: &TabroomConfig{
			hostname:    os.Getenv("TABROOM_HOSTNAME"),
			apiHostname: os.Getenv("TABROOM_API_HOSTNAME"),
			username:    os.Getenv("TABROOM_USERNAME"),
			password:    os.Getenv("TABROOM_PASSWORD"),
		},
		dbConnectionString: os.Getenv("DB_CONNECTION_STRING"),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
}
