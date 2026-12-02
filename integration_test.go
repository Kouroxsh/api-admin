package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// TestIntegrationRealServer starts the real server on a random port and
// exercises it over actual HTTP, exactly like a client would.
func TestIntegrationRealServer(t *testing.T) {
	svc, h := newTestServer(t)
	srv := httptest.NewServer(h)
	defer srv.Close()

	noRedirect := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	jar := &cookieJar{}
	client := &http.Client{Jar: jar}

	get := func(path string, key bool) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		if key {
			req.Header.Set("X-API-Key", testKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	postJSON := func(path string, body any, key bool) (int, []byte) {
		t.Helper()
		var buf strings.Builder
		_ = json.NewEncoder(&buf).Encode(body)
		req, err := http.NewRequest("POST", srv.URL+path, strings.NewReader(buf.String()))
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if key {
			req.Header.Set("X-API-Key", testKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	decode := func(t *testing.T, body []byte) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("not JSON: %v (body: %s)", err, body)
		}
		return m
	}

	// Health check.
	if code, body := get("/healthz", false); code != http.StatusOK || decode(t, body)["ok"] != true {
		t.Fatalf("healthz: expected 200 ok, got %d %s", code, body)
	}

	// API without a key is rejected.
	if code, _ := get("/api/products", false); code != http.StatusUnauthorized {
		t.Fatalf("no key: expected 401, got %d", code)
	}

	// Create a product.
	code, body := postJSON("/api/products", map[string]any{
		"sku": "IT-1", "name": "کالای تستی", "price": 50000, "stock": 10,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create product: expected 201, got %d %s", code, body)
	}
	if decode(t, body)["data"].(map[string]any)["id"].(float64) != 1 {
		t.Fatalf("create product: unexpected body %s", body)
	}

	// Create an order: total computed, stock decremented.
	code, body = postJSON("/api/orders", map[string]any{"product_id": 1, "qty": 3}, true)
	if code != http.StatusCreated {
		t.Fatalf("create order: expected 201, got %d %s", code, body)
	}
	order := decode(t, body)["data"].(map[string]any)
	if order["total"].(float64) != 150000 {
		t.Fatalf("order total: expected 150000, got %v", order["total"])
	}
	p, err := svc.GetProduct(1)
	if err != nil || p.Stock != 7 {
		t.Fatalf("stock after order: expected 7, got %d (err %v)", p.Stock, err)
	}

	// List with pagination meta.
	code, body = get("/api/products?page=1&per_page=5&sort=price", true)
	if code != http.StatusOK {
		t.Fatalf("list: expected 200, got %d", code)
	}
	meta := decode(t, body)["meta"].(map[string]any)
	if meta["total"].(float64) != 1 {
		t.Fatalf("list meta total: expected 1, got %v", meta)
	}

	// Admin without login redirects to the login page.
	code, _ = func() (int, []byte) {
		resp, err := noRedirect.Get(srv.URL + "/admin")
		if err != nil {
			t.Fatalf("GET /admin: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if loc := resp.Header.Get("Location"); loc != "/admin/login" {
			t.Fatalf("admin redirect: expected /admin/login, got %q", loc)
		}
		return resp.StatusCode, b
	}()
	if code != http.StatusSeeOther {
		t.Fatalf("admin without login: expected 303, got %d", code)
	}

	// Login through the form, then the dashboard loads over real HTTP.
	// First fetch the login page for its CSRF token, like a browser would.
	resp, err := noRedirect.Get(srv.URL + "/admin/login")
	if err != nil {
		t.Fatalf("login page GET: %v", err)
	}
	loginBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login page: expected 200, got %d", resp.StatusCode)
	}
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindSubmatch(loginBody)
	if m == nil {
		t.Fatal("login page: no csrf_token found")
	}
	form := url.Values{"password": {testAdminPassword}, "csrf_token": {string(m[1])}}
	resp, err = noRedirect.PostForm(srv.URL+"/admin/login", form)
	if err != nil {
		t.Fatalf("login POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: expected 303, got %d", resp.StatusCode)
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == adminSessionCookie {
			session = c
		}
	}
	if session == nil {
		t.Fatal("login: no session cookie")
	}
	req, _ := http.NewRequest("GET", srv.URL+"/admin", nil)
	req.AddCookie(session)
	resp, err = noRedirect.Do(req)
	if err != nil {
		t.Fatalf("GET /admin after login: %v", err)
	}
	adminBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin after login: expected 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(string(adminBody), "پنل مدیریت") {
		t.Fatalf("admin page missing title: %s", adminBody)
	}
}

// cookieJar is a minimal in-memory cookie jar for the integration test.
type cookieJar struct {
	cookies []*http.Cookie
}

func (j *cookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.cookies = append(j.cookies, cookies...)
}

func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie { return j.cookies }
