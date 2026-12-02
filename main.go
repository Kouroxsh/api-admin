package main

import (
	"fmt"
	"log"
	"net/http"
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
	addr := envOr("ADDR", ":8080")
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

	fmt.Printf("listening on http://localhost%s\n", addr)
	fmt.Printf("dashboard: http://localhost%s/admin\n", addr)
	fmt.Printf("health:    http://localhost%s/healthz\n", addr)
	log.Fatal(http.ListenAndServe(addr, buildMux(svc)))
}
