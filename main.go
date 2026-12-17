package main

import (
	"fmt"
	"log"
	"net/http"
	"time"
)

// buildMux wires every route. Kept separate from main so tests can build
// the exact same handler with a throwaway database.
func buildMux(svc *Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthHandler)
	mux.HandleFunc("/admin/login", adminLoginHandler)
	mux.HandleFunc("/admin/logout", adminLogoutHandler)
	mux.HandleFunc("/admin", requireAdmin(adminHandler(svc)))
	mux.HandleFunc("/admin/orders/", requireAdmin(adminOrderStatusHandler(svc)))

	api := http.NewServeMux()
	api.HandleFunc("/api/products/", productsHandler(svc))
	api.HandleFunc("/api/products", productsHandler(svc))
	api.HandleFunc("/api/orders/", ordersHandler(svc))
	api.HandleFunc("/api/orders", ordersHandler(svc))
	mux.Handle("/api/", requireAPIKey(api))

	return withLogging(mux)
}

func main() {
	if apiKey == "" || adminPassword == "" {
		log.Fatal("API_KEY and ADMIN_PASSWORD must both be set")
	}
	addr := envOr("ADDR", "127.0.0.1:8080")
	dbPath := envOr("DB_PATH", "shop.db")

	store, err := OpenStore("file:" + dbPath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	svc := NewService(store)
	if err := svc.Seed(); err != nil {
		log.Fatalf("seed database: %v", err)
	}

	fmt.Printf("listening on http://%s\n", addr)
	fmt.Printf("dashboard: http://%s/admin\n", addr)
	fmt.Printf("health:    http://%s/healthz\n", addr)
	// Timeouts bound how long a client can hold a connection: without
	// them a slow reader can keep a handler (and, with one SQLite
	// connection, the whole store) busy forever.
	srv := &http.Server{
		Addr:              addr,
		Handler:           buildMux(svc),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
