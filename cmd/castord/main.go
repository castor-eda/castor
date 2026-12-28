package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/castor-eda/castor/internal/server"
)

var version = "2.0.0"

func main() {
	addr := flag.String("addr", ":8420", "listen address")
	dbPath := flag.String("db", "./castor.db", "SQLite database path")
	token := flag.String("token", os.Getenv("CASTOR_TOKEN"), "optional bearer token for API access")
	leadToken := flag.String("lead-token", os.Getenv("CASTOR_LEAD_TOKEN"), "optional lead token for catalog and where-used mutations")
	adminToken := flag.String("admin-token", os.Getenv("CASTOR_ADMIN_TOKEN"), "optional admin token for force unlock and lead operations")
	lockTTL := flag.Duration("lock-ttl", 0, "optional default TTL for locks (e.g. 24h); 0 disables auto-expiry")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		log.Printf("castord %s", version)
		return
	}

	store, err := server.OpenStore(*dbPath)
	if err != nil {
		log.Fatalf("open castor store: %v", err)
	}
	defer store.Close()
	if *lockTTL > 0 {
		store.SetDefaultLockTTL(*lockTTL)
	}

	srv := &http.Server{
		Addr: *addr,
		Handler: server.NewHandler(store, server.Config{
			Token:      *token,
			LeadToken:  *leadToken,
			AdminToken: *adminToken,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("castord %s listening on %s (db=%s)", version, *addr, *dbPath)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server failed: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
