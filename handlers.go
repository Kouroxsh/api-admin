package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// apiKey guards /api/*. Read once from env API_KEY. There is deliberately
// no default: main refuses to start without it.
var apiKey = envOr("API_KEY", "")

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// --- Response envelope ---
// Every API response looks like:
//   {"ok": true, "data": ...}        on success
//   {"ok": false, "error": "..."}    on failure
// List endpoints add a "meta" object with page / per_page / total / pages.

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"ok": true, "data": data})
}

func okList(w http.ResponseWriter, status int, data any, meta PageMeta) {
	writeJSON(w, status, map[string]any{"ok": true, "data": data, "meta": meta})
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

// failErr maps store errors to HTTP statuses: ErrNotFound becomes 404,
// everything else is a 400 for the caller-facing order flow or a 500
// for unexpected persistence failures.
func failErr(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	fail(w, http.StatusInternalServerError, "internal error")
}

// --- Middleware ---

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		fmt.Printf("%s %s %d %s\n", r.Method, r.URL.Path, rw.status, time.Since(start).Round(time.Microsecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (rw *statusWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// requireAPIKey enforces the X-API-Key header on /api/* routes.
// The comparison is constant-time so the key cannot be probed byte by byte.
func requireAPIKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Without this, an empty apiKey would match an empty (missing)
		// X-API-Key header: len 0 == len 0 and ConstantTimeCompare of
		// two empty slices returns 1.
		if apiKey == "" {
			fail(w, http.StatusInternalServerError, "server misconfigured: API_KEY is not set")
			return
		}
		given := r.Header.Get("X-API-Key")
		if len(given) != len(apiKey) || subtle.ConstantTimeCompare([]byte(given), []byte(apiKey)) != 1 {
			fail(w, http.StatusUnauthorized, "missing or invalid X-API-Key header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- Helpers ---

// maxJSONBody caps request bodies: without it a client could make the
// server buffer an unbounded body.
const maxJSONBody = 1 << 20 // 1 MiB

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	// A second value means trailing garbage after the JSON object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		fail(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// pathSegment states for idFromPath: the URL either has no id segment
// (a collection route), a valid positive id, or a bogus segment.
const (
	noIDSegment = iota
	validID
	badIDSegment
)

// idFromPath extracts the integer id from /api/products/123 style paths.
// The route is registered both with and without a trailing slash, so the
// bare collection path ("/api/products") is also "no id segment".
func idFromPath(r *http.Request, prefix string) (int, int) {
	if r.URL.Path == strings.TrimSuffix(prefix, "/") {
		return 0, noIDSegment
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return 0, noIDSegment
	}
	if strings.Contains(rest, "/") {
		return 0, badIDSegment
	}
	id, err := strconv.Atoi(rest)
	if err != nil || id <= 0 {
		return 0, badIDSegment
	}
	return id, validID
}

// parseListParams reads ?q=, ?sort=, ?page= and ?per_page=, clamping
// page/per_page to sane bounds. Bad numbers fall back to the defaults
// instead of erroring, so a typo in the query string never breaks a list.
func parseListParams(r *http.Request) ListParams {
	q := r.URL.Query()
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	perPage, err := strconv.Atoi(q.Get("per_page"))
	if err != nil || perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	return ListParams{
		Query:   q.Get("q"),
		Sort:    q.Get("sort"),
		Page:    page,
		PerPage: perPage,
	}
}

// --- Handlers ---

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ok(w, http.StatusOK, map[string]string{"status": "ok"})
}

// productsHandler routes /api/products and /api/products/{id}.
func productsHandler(svc *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			id, state := idFromPath(r, "/api/products/")
			if state == validID {
				p, err := svc.GetProduct(id)
				if err != nil {
					failErr(w, err)
					return
				}
				ok(w, http.StatusOK, p)
				return
			}
			if state == badIDSegment {
				fail(w, http.StatusNotFound, "product not found")
				return
			}
			items, meta, err := svc.ListProducts(parseListParams(r))
			if err != nil {
				failErr(w, err)
				return
			}
			okList(w, http.StatusOK, items, meta)

		case http.MethodPost:
			if _, state := idFromPath(r, "/api/products/"); state != noIDSegment {
				fail(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var p Product
			if !decodeJSON(w, r, &p) {
				return
			}
			created, err := svc.CreateProduct(p)
			if err != nil {
				if errors.Is(err, ErrDuplicateSKU) {
					fail(w, http.StatusConflict, "sku already exists")
					return
				}
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			ok(w, http.StatusCreated, created)

		case http.MethodPut:
			id, state := idFromPath(r, "/api/products/")
			if state != validID {
				fail(w, http.StatusBadRequest, "missing product id in path")
				return
			}
			var p Product
			if !decodeJSON(w, r, &p) {
				return
			}
			updated, err := svc.UpdateProduct(id, p)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					fail(w, http.StatusNotFound, "product not found")
					return
				}
				if errors.Is(err, ErrDuplicateSKU) {
					fail(w, http.StatusConflict, "sku already exists")
					return
				}
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			ok(w, http.StatusOK, updated)

		case http.MethodDelete:
			id, state := idFromPath(r, "/api/products/")
			if state != validID {
				fail(w, http.StatusBadRequest, "missing product id in path")
				return
			}
			if err := svc.DeleteProduct(id); err != nil {
				if errors.Is(err, ErrProductHasOrders) {
					fail(w, http.StatusBadRequest, err.Error())
					return
				}
				failErr(w, err)
				return
			}
			ok(w, http.StatusOK, map[string]string{"deleted": strconv.Itoa(id)})

		default:
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// ordersHandler routes /api/orders, /api/orders/{id} and
// /api/orders/{id}/status.
func ordersHandler(svc *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Status change: POST /api/orders/{id}/status {"status": "paid"}
		if strings.HasSuffix(r.URL.Path, "/status") && r.Method == http.MethodPost {
			base := strings.TrimSuffix(r.URL.Path, "/status")
			idStr := strings.TrimPrefix(base, "/api/orders/")
			id, err := strconv.Atoi(idStr)
			if err != nil || id <= 0 {
				fail(w, http.StatusBadRequest, "invalid order id")
				return
			}
			var body struct {
				Status string `json:"status"`
			}
			if !decodeJSON(w, r, &body) {
				return
			}
			o, err := svc.SetOrderStatus(id, body.Status)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					fail(w, http.StatusNotFound, "order not found")
					return
				}
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			ok(w, http.StatusOK, o)
			return
		}

		switch r.Method {
		case http.MethodGet:
			id, state := idFromPath(r, "/api/orders/")
			if state == validID {
				o, err := svc.GetOrder(id)
				if err != nil {
					failErr(w, err)
					return
				}
				ok(w, http.StatusOK, o)
				return
			}
			if state == badIDSegment {
				fail(w, http.StatusNotFound, "order not found")
				return
			}
			items, meta, err := svc.ListOrders(parseListParams(r))
			if err != nil {
				failErr(w, err)
				return
			}
			okList(w, http.StatusOK, items, meta)

		case http.MethodPost:
			if _, state := idFromPath(r, "/api/orders/"); state != noIDSegment {
				fail(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				ProductID int `json:"product_id"`
				Qty       int `json:"qty"`
			}
			if !decodeJSON(w, r, &body) {
				return
			}
			o, err := svc.CreateOrder(body.ProductID, body.Qty)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			ok(w, http.StatusCreated, o)

		default:
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}
