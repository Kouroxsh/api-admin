package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginRateLimit(t *testing.T) {
	_, h := newTestServer(t)
	// Login tokens are one-time: fetch a fresh one for every attempt,
	// the way a browser loading the form each time would.
	post := func(password string) int {
		token := csrfTokenFrom(t, h, "/admin/login", nil)
		form := strings.NewReader("password=" + password + "&csrf_token=" + token)
		req := httptest.NewRequest("POST", "/admin/login", form)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	// Five wrong passwords: plain redirects, no lockout yet.
	for i := 0; i < 5; i++ {
		if code := post("wrong"); code != http.StatusSeeOther {
			t.Fatalf("attempt %d: expected 303, got %d", i+1, code)
		}
	}
	// Sixth attempt while locked out: 429.
	if code := post("wrong"); code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt: expected 429, got %d", code)
	}
	// Even the right password is refused while locked out.
	if code := post(testAdminPassword); code != http.StatusTooManyRequests {
		t.Fatalf("locked login with right password: expected 429, got %d", code)
	}
}

func TestAdminStatusRequiresCSRF(t *testing.T) {
	svc, h := newTestServer(t)
	if err := svc.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cookie := loginAdmin(t, h)

	// Order 2 is the seeded pending order (order 1 is already paid).
	// Status POST without a token is rejected and changes nothing.
	form := strings.NewReader("status=paid")
	req := httptest.NewRequest("POST", "/admin/orders/2/status", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status without token: expected 403, got %d", rr.Code)
	}
	if o, _ := svc.GetOrder(2); o.Status != "pending" {
		t.Fatalf("status without token must not change the order, got %s", o.Status)
	}

	// A wrong token is rejected too.
	form = strings.NewReader("status=paid&csrf_token=not-a-real-token")
	req = httptest.NewRequest("POST", "/admin/orders/2/status", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status with bad token: expected 403, got %d", rr.Code)
	}

	// With the token from the dashboard it works (pending -> paid is a
	// legal transition).
	token := csrfTokenFrom(t, h, "/admin", cookie)
	form = strings.NewReader("status=paid&csrf_token=" + token)
	req = httptest.NewRequest("POST", "/admin/orders/2/status", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("status with token: expected 303, got %d", rr.Code)
	}
	if o, _ := svc.GetOrder(2); o.Status != "paid" {
		t.Fatalf("expected order 2 paid, got %s", o.Status)
	}
}

func TestLogoutRequiresPOSTAndCSRF(t *testing.T) {
	_, h := newTestServer(t)
	cookie := loginAdmin(t, h)

	// GET logout is not allowed any more (a link or an image cannot log
	// the admin out).
	req := httptest.NewRequest("GET", "/admin/logout", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET logout: expected 405, got %d", rr.Code)
	}

	// POST without a token is rejected and the session survives.
	req = httptest.NewRequest("POST", "/admin/logout", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("logout without token: expected 403, got %d", rr.Code)
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin after rejected logout: expected 200, got %d", rr.Code)
	}

	// POST with the token logs out.
	token := csrfTokenFrom(t, h, "/admin", cookie)
	req = httptest.NewRequest("POST", "/admin/logout", strings.NewReader("csrf_token="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("logout with token: expected 303, got %d", rr.Code)
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("admin after logout: expected 303, got %d", rr.Code)
	}
}

func TestLoginRequiresCSRF(t *testing.T) {
	_, h := newTestServer(t)
	// Correct password but no token: rejected, no cookie.
	form := strings.NewReader("password=" + testAdminPassword)
	req := httptest.NewRequest("POST", "/admin/login", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("login without token: expected 403, got %d", rr.Code)
	}
	if len(rr.Result().Cookies()) != 0 {
		t.Fatal("login without token must not set a session cookie")
	}
}

func TestLoginTokenSingleUse(t *testing.T) {
	_, h := newTestServer(t)
	token := csrfTokenFrom(t, h, "/admin/login", nil)
	post := func() int {
		form := strings.NewReader("password=" + testAdminPassword + "&csrf_token=" + token)
		req := httptest.NewRequest("POST", "/admin/login", form)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	// First use works.
	if code := post(); code != http.StatusSeeOther {
		t.Fatalf("first login with token: expected 303, got %d", code)
	}
	// The same token a second time is rejected, even with the right password.
	if code := post(); code != http.StatusForbidden {
		t.Fatalf("reused login token: expected 403, got %d", code)
	}
}

func TestDashboardRejectsLoginToken(t *testing.T) {
	svc, h := newTestServer(t)
	if err := svc.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cookie := loginAdmin(t, h)
	// A one-time login token is not the session CSRF token: using it on
	// a dashboard form must fail and change nothing.
	loginToken := csrfTokenFrom(t, h, "/admin/login", nil)
	form := strings.NewReader("status=paid&csrf_token=" + loginToken)
	req := httptest.NewRequest("POST", "/admin/orders/2/status", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status with login token: expected 403, got %d", rr.Code)
	}
	if o, _ := svc.GetOrder(2); o.Status != "pending" {
		t.Fatalf("status with login token must not change the order, got %s", o.Status)
	}
}
