package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testKey = "test-api-key"
const testAdminPassword = "test-admin-password"

func TestMain(m *testing.M) {
	// Test-only values: production must supply both credentials.
	apiKey = testKey
	adminPassword = testAdminPassword
	os.Exit(m.Run())
}

// newTestServer builds the full mux (same as main) with a fresh
// throwaway SQLite database.
func newTestServer(t *testing.T) (*Service, http.Handler) {
	t.Helper()
	resetLoginAttempts()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	store, err := OpenStore("file:" + dbPath)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc := NewService(store)
	return svc, buildMux(svc)
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, withKey bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if withKey {
		req.Header.Set("X-API-Key", testKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func decodeBody(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON: %v (body: %s)", err, rr.Body.String())
	}
	return m
}

// csrfTokenFrom fetches a page (login form or dashboard) and extracts
// the hidden csrf_token value, the way a real browser would.
func csrfTokenFrom(t *testing.T, h http.Handler, path string, cookie *http.Cookie) string {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200, got %d", path, rr.Code)
	}
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(rr.Body.String())
	if m == nil {
		t.Fatalf("GET %s: no csrf_token in page", path)
	}
	return m[1]
}

// loginAdmin performs a real admin login and returns the session cookie.
func loginAdmin(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	token := csrfTokenFrom(t, h, "/admin/login", nil)
	form := strings.NewReader("password=" + testAdminPassword + "&csrf_token=" + token)
	req := httptest.NewRequest("POST", "/admin/login", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("login: expected 303, got %d (%s)", rr.Code, rr.Body.String())
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == adminSessionCookie {
			return c
		}
	}
	t.Fatal("login: no session cookie set")
	return nil
}

func TestHealthz(t *testing.T) {
	_, h := newTestServer(t)
	rr := doReq(t, h, "GET", "/healthz", nil, false)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if got := decodeBody(t, rr)["data"].(map[string]any)["status"]; got != "ok" {
		t.Fatalf("expected status ok, got %v", got)
	}
}

func TestProductCRUDHappyPath(t *testing.T) {
	_, h := newTestServer(t)

	// Create
	rr := doReq(t, h, "POST", "/api/products", map[string]any{
		"sku": "T-100", "name": "تست", "price": 100000, "stock": 5,
	}, true)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d (%s)", rr.Code, rr.Body.String())
	}
	created := decodeBody(t, rr)["data"].(map[string]any)
	if created["id"] == nil || created["id"].(float64) != 1 {
		t.Fatalf("expected id 1, got %v", created["id"])
	}

	// Read
	rr = doReq(t, h, "GET", "/api/products/1", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("get: expected 200, got %d", rr.Code)
	}
	if decodeBody(t, rr)["data"].(map[string]any)["sku"] != "T-100" {
		t.Fatal("get: wrong product returned")
	}

	// Update
	rr = doReq(t, h, "PUT", "/api/products/1", map[string]any{
		"sku": "T-100", "name": "تست ویرایش‌شده", "price": 120000, "stock": 4,
	}, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("update: expected 200, got %d", rr.Code)
	}
	if decodeBody(t, rr)["data"].(map[string]any)["price"].(float64) != 120000 {
		t.Fatal("update: price not changed")
	}

	// List
	rr = doReq(t, h, "GET", "/api/products", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("list: expected 200, got %d", rr.Code)
	}
	if len(decodeBody(t, rr)["data"].([]any)) != 1 {
		t.Fatal("list: expected 1 product")
	}

	// Delete
	rr = doReq(t, h, "DELETE", "/api/products/1", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("delete: expected 200, got %d", rr.Code)
	}
	rr = doReq(t, h, "GET", "/api/products/1", nil, true)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("after delete: expected 404, got %d", rr.Code)
	}
}

func TestProductValidationError(t *testing.T) {
	_, h := newTestServer(t)
	// Missing name and non-positive price.
	rr := doReq(t, h, "POST", "/api/products", map[string]any{
		"sku": "X-1", "price": -5, "stock": 1,
	}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
	body := decodeBody(t, rr)
	if body["ok"] != false || body["error"] == "" {
		t.Fatalf("expected ok=false with error message, got %v", body)
	}
}

func TestAuthRequired(t *testing.T) {
	_, h := newTestServer(t)
	rr := doReq(t, h, "GET", "/api/products", nil, false)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("no key: expected 401, got %d", rr.Code)
	}
	// Wrong key.
	req := httptest.NewRequest("GET", "/api/products", nil)
	req.Header.Set("X-API-Key", "wrong-key")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: expected 401, got %d", rr.Code)
	}
	// Correct key works.
	rr = doReq(t, h, "GET", "/api/products", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("correct key: expected 200, got %d", rr.Code)
	}
}

func TestNotFoundUnknownID(t *testing.T) {
	_, h := newTestServer(t)
	rr := doReq(t, h, "GET", "/api/products/999", nil, true)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("product 999: expected 404, got %d", rr.Code)
	}
	rr = doReq(t, h, "GET", "/api/orders/999", nil, true)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("order 999: expected 404, got %d", rr.Code)
	}
}

func TestOrderFlowAndStatusChange(t *testing.T) {
	svc, h := newTestServer(t)
	if _, err := svc.CreateProduct(Product{SKU: "A-1", Name: "کالا", Price: 50000, Stock: 10}); err != nil {
		t.Fatalf("seed product: %v", err)
	}

	// Create order: total must be computed (2 × 50000) and stock decremented.
	rr := doReq(t, h, "POST", "/api/orders", map[string]any{
		"product_id": 1, "qty": 2,
	}, true)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create order: expected 201, got %d (%s)", rr.Code, rr.Body.String())
	}
	order := decodeBody(t, rr)["data"].(map[string]any)
	if order["total"].(float64) != 100000 {
		t.Fatalf("expected total 100000, got %v", order["total"])
	}
	if order["status"] != "pending" {
		t.Fatalf("expected status pending, got %v", order["status"])
	}
	if p, err := svc.GetProduct(1); err != nil || p.Stock != 8 {
		t.Fatalf("expected stock 8 after order, got %d (err %v)", p.Stock, err)
	}

	// Change status via the API.
	rr = doReq(t, h, "POST", "/api/orders/1/status", map[string]any{"status": "paid"}, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("status change: expected 200, got %d (%s)", rr.Code, rr.Body.String())
	}
	if decodeBody(t, rr)["data"].(map[string]any)["status"] != "paid" {
		t.Fatal("status was not changed to paid")
	}

	// Invalid status → 400.
	rr = doReq(t, h, "POST", "/api/orders/1/status", map[string]any{"status": "flying"}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid status: expected 400, got %d", rr.Code)
	}

	// Order for a missing product → 400.
	rr = doReq(t, h, "POST", "/api/orders", map[string]any{
		"product_id": 999, "qty": 1,
	}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("unknown product: expected 400, got %d", rr.Code)
	}

	// Order exceeding stock → 400.
	rr = doReq(t, h, "POST", "/api/orders", map[string]any{
		"product_id": 1, "qty": 99,
	}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("over stock: expected 400, got %d", rr.Code)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	_, h := newTestServer(t)
	rr := doReq(t, h, "PATCH", "/api/products", nil, true)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rr.Code)
	}
}

func TestAdminDashboard(t *testing.T) {
	svc, h := newTestServer(t)
	if err := svc.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Without login, /admin redirects to the login page.
	req := httptest.NewRequest("GET", "/admin", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("admin without login: expected 303, got %d", rr.Code)
	}
	if loc := rr.Header().Get("Location"); loc != "/admin/login" {
		t.Fatalf("admin without login: expected redirect to /admin/login, got %q", loc)
	}

	// Wrong password does not log in.
	form := strings.NewReader("password=wrong&csrf_token=" + csrfTokenFrom(t, h, "/admin/login", nil))
	req = httptest.NewRequest("POST", "/admin/login", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if len(rr.Result().Cookies()) != 0 {
		t.Fatal("wrong password must not set a session cookie")
	}

	// After login, the dashboard renders with seeded data and stats.
	cookie := loginAdmin(t, h)
	req = httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin: expected 200, got %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"کیبورد مکانیکی", "MS-002", "پنل مدیریت"} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin page missing %q", want)
		}
	}

	// Change order status through the dashboard form (POST, session cookie,
	// CSRF token from the dashboard).
	token := csrfTokenFrom(t, h, "/admin", cookie)
	form = strings.NewReader("status=shipped&csrf_token=" + token)
	req = httptest.NewRequest("POST", "/admin/orders/1/status", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("admin status POST: expected 303, got %d", rr.Code)
	}
	if o, err := svc.GetOrder(1); err != nil || o.Status != "shipped" {
		t.Fatalf("expected order 1 shipped, got %s (err %v)", o.Status, err)
	}

	// Logout clears the session: /admin redirects again.
	token = csrfTokenFrom(t, h, "/admin", cookie)
	req = httptest.NewRequest("POST", "/admin/logout", strings.NewReader("csrf_token="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("logout: expected 303, got %d", rr.Code)
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("admin after logout: expected 303, got %d", rr.Code)
	}
}

func TestProductSearch(t *testing.T) {
	svc, h := newTestServer(t)
	if _, err := svc.CreateProduct(Product{SKU: "KB-1", Name: "کیبورد", Price: 1000, Stock: 1}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := svc.CreateProduct(Product{SKU: "MS-1", Name: "ماوس", Price: 1000, Stock: 1}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rr := doReq(t, h, "GET", "/api/products?q=kb-1", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("search: expected 200, got %d", rr.Code)
	}
	items := decodeBody(t, rr)["data"].([]any)
	if len(items) != 1 {
		t.Fatalf("search kb-1: expected 1 result, got %d", len(items))
	}
}

func TestPaginationAndSorting(t *testing.T) {
	svc, h := newTestServer(t)
	for _, p := range []Product{
		{SKU: "C-1", Name: "کالای سی", Price: 3000, Stock: 1},
		{SKU: "A-1", Name: "کالای ای", Price: 1000, Stock: 1},
		{SKU: "B-1", Name: "کالای بی", Price: 2000, Stock: 1},
	} {
		if _, err := svc.CreateProduct(p); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	// Sort by price ascending.
	rr := doReq(t, h, "GET", "/api/products?sort=price", nil, true)
	items := decodeBody(t, rr)["data"].([]any)
	if len(items) != 3 {
		t.Fatalf("sort=price: expected 3 items, got %d", len(items))
	}
	if items[0].(map[string]any)["price"].(float64) != 1000 || items[2].(map[string]any)["price"].(float64) != 3000 {
		t.Fatalf("sort=price: wrong order: %v", items)
	}

	// Pagination: page 2 of 2-per-page returns the last item, meta is right.
	rr = doReq(t, h, "GET", "/api/products?sort=price&page=2&per_page=2", nil, true)
	body := decodeBody(t, rr)
	items = body["data"].([]any)
	if len(items) != 1 {
		t.Fatalf("page 2: expected 1 item, got %d", len(items))
	}
	meta := body["meta"].(map[string]any)
	if meta["total"].(float64) != 3 || meta["pages"].(float64) != 2 || meta["page"].(float64) != 2 {
		t.Fatalf("pagination meta wrong: %v", meta)
	}

	// Unknown sort falls back to the default instead of erroring.
	rr = doReq(t, h, "GET", "/api/products?sort=bogus", nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("unknown sort: expected 200, got %d", rr.Code)
	}
	if len(decodeBody(t, rr)["data"].([]any)) != 3 {
		t.Fatal("unknown sort: expected all 3 items")
	}
}

func TestDuplicateSKUConflict(t *testing.T) {
	_, h := newTestServer(t)
	body := map[string]any{"sku": "DUP-1", "name": "a", "price": 1000, "stock": 5}
	if rr := doReq(t, h, "POST", "/api/products", body, true); rr.Code != http.StatusCreated {
		t.Fatalf("first create: expected 201, got %d", rr.Code)
	}
	// Same SKU again: 409 with a clean message, no raw DB error text.
	rr := doReq(t, h, "POST", "/api/products", body, true)
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate create: expected 409, got %d (%s)", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "UNIQUE constraint") {
		t.Fatalf("duplicate create: raw DB error leaked: %s", rr.Body.String())
	}
	// Updating another product to the taken SKU is also a 409.
	rr = doReq(t, h, "POST", "/api/products", map[string]any{
		"sku": "DUP-2", "name": "b", "price": 1000, "stock": 1,
	}, true)
	if rr.Code != http.StatusCreated {
		t.Fatalf("second product: expected 201, got %d", rr.Code)
	}
	rr = doReq(t, h, "PUT", "/api/products/2", map[string]any{
		"sku": "DUP-1", "name": "b", "price": 1000, "stock": 1,
	}, true)
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate update: expected 409, got %d (%s)", rr.Code, rr.Body.String())
	}
}

func TestInvalidIDSegment(t *testing.T) {
	_, h := newTestServer(t)
	for _, path := range []string{
		"/api/products/abc", "/api/products/-3", "/api/products/1/extra",
		"/api/orders/abc", "/api/orders/-1",
	} {
		rr := doReq(t, h, "GET", path, nil, true)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("GET %s: expected 404, got %d", path, rr.Code)
		}
	}
	// POST to an item path is not a create.
	rr := doReq(t, h, "POST", "/api/products/abc", map[string]any{
		"sku": "X", "name": "x", "price": 100, "stock": 1,
	}, true)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/products/abc: expected 405, got %d", rr.Code)
	}
}

func TestSearchEscapesWildcards(t *testing.T) {
	svc, h := newTestServer(t)
	for _, p := range []Product{
		{SKU: "KB-1", Name: "کیبورد", Price: 1000, Stock: 1},
		{SKU: "MS-1", Name: "ماوس", Price: 1000, Stock: 1},
	} {
		if _, err := svc.CreateProduct(p); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// "%" and "_" are LIKE wildcards: searching for them literally must
	// not match every row. (Values are URL-encoded: %25 is "%", %5F is "_".)
	for _, q := range []string{"%25", "%5F", "%25%25"} {
		rr := doReq(t, h, "GET", "/api/products?q="+q, nil, true)
		if rr.Code != http.StatusOK {
			t.Fatalf("search %q: expected 200, got %d", q, rr.Code)
		}
		if n := len(decodeBody(t, rr)["data"].([]any)); n != 0 {
			t.Fatalf("search %q: expected 0 results, got %d", q, n)
		}
	}
	// A normal substring search still works.
	rr := doReq(t, h, "GET", "/api/products?q=kb-1", nil, true)
	if len(decodeBody(t, rr)["data"].([]any)) != 1 {
		t.Fatal("search kb-1: expected 1 result")
	}
}

// doRawReq posts a raw string body (for malformed-body tests).
func doRawReq(t *testing.T, h http.Handler, method, path, raw string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	req.Header.Set("X-API-Key", testKey)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestRequestBodyLimits(t *testing.T) {
	_, h := newTestServer(t)
	// Trailing garbage after a valid JSON object is rejected.
	rr := doRawReq(t, h, "POST", "/api/products",
		`{"sku":"TR-1","name":"t","price":100,"stock":1} GARBAGE`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("trailing garbage: expected 400, got %d (%s)", rr.Code, rr.Body.String())
	}
	// A body over the 1 MiB cap is rejected.
	big := `{"sku":"BIG-1","name":"` + strings.Repeat("x", 2<<20) + `","price":100,"stock":1}`
	rr = doRawReq(t, h, "POST", "/api/products", big)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("oversized body: expected 400, got %d", rr.Code)
	}
	// Neither bad request created a product.
	rr = doReq(t, h, "GET", "/api/products", nil, true)
	if len(decodeBody(t, rr)["data"].([]any)) != 0 {
		t.Fatal("bad requests must not create products")
	}
}

func TestOrderTotalOverflow(t *testing.T) {
	_, h := newTestServer(t)
	// A price that would overflow price*qty is rejected at validation.
	rr := doReq(t, h, "POST", "/api/products", map[string]any{
		"sku": "BIG-1", "name": "big", "price": 4611686018427387904, "stock": 10,
	}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("huge price: expected 400, got %d (%s)", rr.Code, rr.Body.String())
	}
	// A huge qty is rejected too.
	rr = doReq(t, h, "POST", "/api/products", map[string]any{
		"sku": "OK-1", "name": "ok", "price": 1000, "stock": 10,
	}, true)
	if rr.Code != http.StatusCreated {
		t.Fatalf("seed product: expected 201, got %d", rr.Code)
	}
	rr = doReq(t, h, "POST", "/api/orders", map[string]any{
		"product_id": 1, "qty": 1000001,
	}, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("huge qty: expected 400, got %d (%s)", rr.Code, rr.Body.String())
	}
}

func TestDeleteProductWithOrders(t *testing.T) {
	svc, h := newTestServer(t)
	p, err := svc.CreateProduct(Product{SKU: "A-1", Name: "کالا", Price: 50000, Stock: 10})
	if err != nil {
		t.Fatalf("seed product: %v", err)
	}
	if _, err := svc.CreateOrder(p.ID, 1); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	// Deleting a product that has orders is refused, not silently orphaning.
	rr := doReq(t, h, "DELETE", "/api/products/1", nil, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("delete with orders: expected 400, got %d (%s)", rr.Code, rr.Body.String())
	}
	if _, err := svc.GetProduct(1); err != nil {
		t.Fatalf("product must still exist, got err %v", err)
	}
	if o, err := svc.GetOrder(1); err != nil || o.ProductID != 1 {
		t.Fatalf("order must still reference its product, got %v (err %v)", o, err)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	_, h := newTestServer(t)
	cookie := loginAdmin(t, h)
	// The cookie works before logout.
	req := httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin before logout: expected 200, got %d", rr.Code)
	}
	// Logout, then the same cookie must no longer work.
	token := csrfTokenFrom(t, h, "/admin", cookie)
	req = httptest.NewRequest("POST", "/admin/logout", strings.NewReader("csrf_token="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("logout: expected 303, got %d", rr.Code)
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("admin after logout with old cookie: expected 303, got %d", rr.Code)
	}
}
