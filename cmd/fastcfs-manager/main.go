package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rongzedong/FastCFS-Manager/internal/manager"
)

func main() {
	listenAddress := envOr("FCFS_MANAGER_LISTEN", "127.0.0.1:8080")
	token := os.Getenv("FCFS_MANAGER_TOKEN")
	if token != "" && len(token) < 32 {
		log.Fatal("FCFS_MANAGER_TOKEN must be at least 32 bytes")
	}
	if token == "" && !isLoopbackAddress(listenAddress) {
		log.Fatal("FCFS_MANAGER_TOKEN is required when listening on a non-loopback address")
	}
	dataPath := envOr("FCFS_MANAGER_DATA", "./data/manager.json")
	store, err := manager.OpenStore(dataPath)
	if err != nil {
		log.Fatalf("open manager state: %v", err)
	}
	if err := store.RecoverInterruptedOperations(); err != nil {
		log.Fatalf("recover interrupted operations: %v", err)
	}
	handler := manager.NewHTTPServer(store, manager.OpenSSHRunner{}, token)
	server := &http.Server{
		Addr:              listenAddress,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		log.Fatalf("listen on %s: %v", listenAddress, err)
	}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-stop.Done()
		shutdown, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := server.Shutdown(shutdown); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}()
	log.Printf("FastCFS Manager listening on http://%s", listenAddress)
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func isLoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
