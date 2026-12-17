package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// adminPassword guards /admin. Read once from env ADMIN_PASSWORD. There
// is deliberately no default: main refuses to start without it, so a
// forgotten env var can never leave the panel open with a password
// anyone can read in the README.
var adminPassword = envOr("ADMIN_PASSWORD", "")

// adminSession holds the single admin session's tokens, all behind one
// mutex — the token globals used to be rotated with no lock at all, a
// data race. This demo has exactly one admin: a successful login mints
// fresh tokens, logout clears them, so a cookie or a form copied
// before either event stops working.
type adminSession struct {
	mu           sync.Mutex
	sessionToken string               // compared against the admin_session cookie
	csrfToken    string               // checked on dashboard and logout POSTs
	loginTokens  map[string]time.Time // one-time login tokens -> expiry
}

var session = &adminSession{
	sessionToken: mustSessionToken(),
	csrfToken:    mustSessionToken(),
	loginTokens:  map[string]time.Time{},
}

// token returns the current session token.
func (s *adminSession) token() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionToken
}

// csrf returns the current session CSRF token.
func (s *adminSession) csrf() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.csrfToken
}

// rotate mints fresh session and CSRF tokens: called on login, and on
// logout (which "clears" the session by making the old tokens useless).
func (s *adminSession) rotate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionToken = mustSessionToken()
	s.csrfToken = mustSessionToken()
}

// loginTokenTTL is how long a one-time login token stays usable.
const loginTokenTTL = 10 * time.Minute

// mintLoginToken creates a one-time token for the login form: random,
// single-use, valid for 10 minutes. The login page must never carry
// the session CSRF token — anyone can fetch that page, and the token
// in it would be the same one the dashboard forms use.
func (s *adminSession) mintLoginToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLoginTokensLocked()
	tok := mustSessionToken()
	s.loginTokens[tok] = time.Now().Add(loginTokenTTL)
	return tok
}

// consumeLoginToken checks a login token and deletes it: one use only,
// whether the login that follows succeeds or not.
func (s *adminSession) consumeLoginToken(tok string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	expiry, ok := s.loginTokens[tok]
	if !ok {
		return false
	}
	delete(s.loginTokens, tok)
	return time.Now().Before(expiry)
}

// pruneLoginTokensLocked drops expired login tokens. Call with mu held.
func (s *adminSession) pruneLoginTokensLocked() {
	now := time.Now()
	for tok, expiry := range s.loginTokens {
		if now.After(expiry) {
			delete(s.loginTokens, tok)
		}
	}
}

// validCSRFToken checks a token from a dashboard or logout form
// against the current session CSRF token, in constant time.
func validCSRFToken(given string) bool {
	tok := session.csrf()
	if len(given) != len(tok) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(tok)) == 1
}

func mustSessionToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("cannot generate session token: %v", err))
	}
	return hex.EncodeToString(b)
}

const adminSessionCookie = "admin_session"

// Login rate limiting: 5 failed attempts from one IP, then a 15-minute
// lockout. Only failures count; a successful login clears the record.
const (
	maxLoginFailures = 5
	loginLockout     = 15 * time.Minute
)

type loginAttempt struct {
	failures    int
	lockedUntil time.Time
}

var (
	loginAttemptsMu sync.Mutex
	loginAttempts   = map[string]*loginAttempt{}
)

// clientIP returns the peer IP without the port. No proxy headers are
// trusted: this demo is served directly, so RemoteAddr is the client.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func loginLocked(ip string) bool {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	a, ok := loginAttempts[ip]
	return ok && time.Now().Before(a.lockedUntil)
}

func recordLoginFailure(ip string) {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	a, ok := loginAttempts[ip]
	if !ok {
		a = &loginAttempt{}
		loginAttempts[ip] = a
	}
	a.failures++
	if a.failures >= maxLoginFailures {
		a.lockedUntil = time.Now().Add(loginLockout)
	}
}

func clearLoginFailures(ip string) {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	delete(loginAttempts, ip)
}

// resetLoginAttempts clears all rate-limit state. Used by tests so one
// test's failed logins cannot lock out the next test's IP.
func resetLoginAttempts() {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	loginAttempts = map[string]*loginAttempt{}
}

// requireAdmin redirects unauthenticated browsers to the login page.
// The cookie value is compared in constant time.
func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminSessionCookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(session.token())) != 1 {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

var loginTemplate = template.Must(template.New("login").Parse(`<!DOCTYPE html>
<html lang="fa" dir="rtl">
<head>
<meta charset="utf-8">
<title>ورود به پنل مدیریت</title>
<style>
  body { font-family: Tahoma, sans-serif; max-width: 420px; margin: 4rem auto; padding: 0 1rem; color: #222; }
  h1 { font-size: 1.3rem; }
  input[type=password] { padding: .5rem; width: 100%; box-sizing: border-box; margin: .5rem 0; }
  button { padding: .5rem 1rem; cursor: pointer; }
  .err { background: #fce4ec; border: 1px solid #ef9a9a; padding: .6rem; border-radius: 6px; }
</style>
</head>
<body>
<h1>ورود به پنل مدیریت</h1>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<form method="POST" action="/admin/login">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <label>رمز عبور<br><input type="password" name="password" autofocus></label><br>
  <button type="submit">ورود</button>
</form>
</body>
</html>`))

// adminLoginHandler serves the login form (GET) and checks the password
// (POST). A locked-out IP gets 429 before anything else is checked;
// a bad or reused login token gets 403; only a wrong password counts
// toward the lockout. The form carries a one-time login token, never
// the session CSRF token. On success it clears the failure record,
// mints fresh session and CSRF tokens, sets the session cookie and
// redirects to /admin.
func adminLoginHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = loginTemplate.Execute(w, map[string]string{
			"Error":     r.URL.Query().Get("err"),
			"CSRFToken": session.mintLoginToken(),
		})
	case http.MethodPost:
		ip := clientIP(r)
		if loginLocked(ip) {
			http.Error(w, "too many login attempts, try again later", http.StatusTooManyRequests)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Redirect(w, r, "/admin/login?err=فرم+خوانا+نیست", http.StatusSeeOther)
			return
		}
		if !session.consumeLoginToken(r.FormValue("csrf_token")) {
			http.Error(w, "invalid or expired login token", http.StatusForbidden)
			return
		}
		if adminPassword == "" {
			http.Error(w, "server misconfigured: ADMIN_PASSWORD is not set", http.StatusInternalServerError)
			return
		}
		given := r.FormValue("password")
		if len(given) != len(adminPassword) || subtle.ConstantTimeCompare([]byte(given), []byte(adminPassword)) != 1 {
			recordLoginFailure(ip)
			http.Redirect(w, r, "/admin/login?err=رمز+عبور+اشتباه+است", http.StatusSeeOther)
			return
		}
		clearLoginFailures(ip)
		session.rotate()
		http.SetCookie(w, &http.Cookie{
			Name:     adminSessionCookie,
			Value:    session.token(),
			Path:     "/admin",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   86400,
		})
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	default:
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// adminLogoutHandler clears the session cookie and rotates both the
// server session token and the CSRF token, so a cookie or a form copied
// before logout stops working. POST only, with a valid CSRF token.
func adminLogoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin?err=فرم+خوانا+نیست", http.StatusSeeOther)
		return
	}
	if !validCSRFToken(r.FormValue("csrf_token")) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	session.rotate()
	http.SetCookie(w, &http.Cookie{
		Name:   adminSessionCookie,
		Value:  "",
		Path:   "/admin",
		MaxAge: -1,
	})
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

// adminTemplate is the dashboard: plain HTML + one tiny inline script
// for the search box (filters the product table client-side).
// No JS framework, no external assets.
var adminTemplate = template.Must(template.New("admin").Parse(`<!DOCTYPE html>
<html lang="fa" dir="rtl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>پنل مدیریت فروشگاه</title>
<style>
  :root { color-scheme: dark; --bg:#11151b; --panel:#1a222d; --line:#344352; --text:#edf2f7; --muted:#a8b7c6; --accent:#55dab1; }
  * { box-sizing:border-box; }
  body { font-family:Tahoma, sans-serif; background:var(--bg); color:var(--text); max-width:1100px; margin:0 auto; padding:2rem clamp(1rem, 3vw, 2rem); line-height:1.55; }
  h1 { font-size:clamp(1.35rem, 3vw, 1.8rem); margin:0 0 .4rem; }
  h2 { font-size:1.2rem; margin:2rem 0 .65rem; }
  .stats { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:1rem; margin:1.5rem 0; }
  .stat { border:1px solid var(--line); background:var(--panel); border-radius:12px; padding:1.15rem; text-align:right; color:var(--muted); font-size:.9rem; }
  .stat b { display:block; font-size:clamp(1.35rem, 3vw, 2rem); color:var(--accent); overflow-wrap:anywhere; }
  .table-wrap { overflow-x:auto; background:var(--panel); border:1px solid var(--line); border-radius:12px; }
  table { width:100%; min-width:640px; border-collapse:collapse; }
  th, td { border-bottom:1px solid var(--line); padding:.75rem; text-align:right; white-space:nowrap; }
  th { background:#202c38; color:var(--muted); font-weight:normal; }
  tr:last-child td { border-bottom:0; }
  input[type=text], select { background:var(--panel); color:var(--text); border:1px solid var(--line); border-radius:7px; padding:.55rem .7rem; font:inherit; }
  button { background:var(--accent); color:#102820; border:0; border-radius:7px; padding:.55rem .85rem; font:inherit; cursor:pointer; font-weight:bold; }
  button:focus-visible, input:focus-visible, select:focus-visible { outline:2px solid var(--accent); outline-offset:3px; }
  .muted { color:var(--muted); font-size:.9rem; }
  .msg, .err { padding:.75rem; border-radius:8px; border:1px solid; }
  .msg { background:#17352f; border-color:#397e69; color:#b5f2db; }
  .err { background:#41242c; border-color:#a95a68; color:#ffd5dc; }
  @media(max-width:600px) { .stats {grid-template-columns:1fr 1fr;gap:.65rem;} .stat:last-child {grid-column:1/-1;} body{padding-top:1rem;} }
</style>
</head>
<body>
<h1>پنل مدیریت فروشگاه — نمونه نمایشی</h1>
<p class="muted">داده‌ها در فایل SQLite ذخیره می‌شوند؛ با خاموش شدن سرور پاک نمی‌شوند.
<form method="POST" action="/admin/logout" style="display:inline">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
  <button type="submit">خروج</button>
</form></p>

{{if .Message}}<p class="msg">{{.Message}}</p>{{end}}
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}

<div class="stats">
  <div class="stat"><b>{{.ProductCount}}</b>محصول</div>
  <div class="stat"><b>{{.OrderCount}}</b>سفارش</div>
  <div class="stat"><b>{{.Revenue}}</b>تومان درآمد (بدون لغوشده‌ها)</div>
</div>

<h2>محصولات</h2>
<input type="text" id="q" placeholder="جستجو بر اساس نام یا SKU…" oninput="filterProducts()" style="width: 100%; margin-bottom: .5rem">
<div class="table-wrap" role="region" aria-label="محصولات" tabindex="0"><table id="products">
  <tr><th>شناسه</th><th>SKU</th><th>نام</th><th>قیمت (تومان)</th><th>موجودی</th></tr>
  {{range .Products}}
  <tr><td>{{.ID}}</td><td>{{.SKU}}</td><td>{{.Name}}</td><td>{{.Price}}</td><td>{{.Stock}}</td></tr>
  {{end}}
</table></div>

<h2>سفارش‌ها</h2>
<div class="table-wrap" role="region" aria-label="سفارش‌ها" tabindex="0"><table>
  <tr><th>شناسه</th><th>محصول</th><th>تعداد</th><th>مبلغ (تومان)</th><th>وضعیت</th><th>تغییر وضعیت</th></tr>
  {{range .Orders}}
  <tr>
    <td>{{.ID}}</td><td>{{.ProductID}}</td><td>{{.Qty}}</td><td>{{.Total}}</td><td>{{.Status}}</td>
    <td>
      <form method="POST" action="/admin/orders/{{.ID}}/status" style="display:inline">
        <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}">
        <select name="status">
          <option value="pending"   {{if eq .Status "pending"}}selected{{end}}>در انتظار</option>
          <option value="paid"      {{if eq .Status "paid"}}selected{{end}}>پرداخت‌شده</option>
          <option value="shipped"   {{if eq .Status "shipped"}}selected{{end}}>ارسال‌شده</option>
          <option value="cancelled" {{if eq .Status "cancelled"}}selected{{end}}>لغوشده</option>
        </select>
        <button type="submit">ثبت</button>
      </form>
    </td>
  </tr>
  {{end}}
</table></div>

<p class="muted">API هم در دسترس است: <code>GET /healthz</code> ، <code>/api/products</code> ، <code>/api/orders</code> — با هدر <code>X-API-Key</code>. جزئیات در README.</p>

<script>
function filterProducts() {
  var q = document.getElementById('q').value.toLowerCase();
  var rows = document.querySelectorAll('#products tr');
  for (var i = 1; i < rows.length; i++) {
    rows[i].style.display = rows[i].textContent.toLowerCase().includes(q) ? '' : 'none';
  }
}
</script>
</body>
</html>`))

type adminData struct {
	Products     []Product
	Orders       []Order
	ProductCount int
	OrderCount   int
	Revenue      int
	Message      string
	Error        string
	CSRFToken    string
}

func adminHandler(svc *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		pc, oc, rev, err := svc.Stats()
		if err != nil {
			failErr(w, err)
			return
		}
		products, orders, err := svc.DashboardLists()
		if err != nil {
			failErr(w, err)
			return
		}
		data := adminData{
			Products:     products,
			Orders:       orders,
			ProductCount: pc,
			OrderCount:   oc,
			Revenue:      rev,
			Message:      r.URL.Query().Get("msg"),
			Error:        r.URL.Query().Get("err"),
			CSRFToken:    session.csrf(),
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := adminTemplate.Execute(w, data); err != nil {
			http.Error(w, "template error", http.StatusInternalServerError)
		}
	}
}

// adminOrderStatusHandler handles the dashboard form:
// POST /admin/orders/{id}/status with form field "status".
// Redirects back to /admin with a ?msg= / ?err= message.
func adminOrderStatusHandler(svc *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		idStr := strings.TrimPrefix(r.URL.Path, "/admin/orders/")
		idStr = strings.TrimSuffix(idStr, "/status")
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			http.Redirect(w, r, "/admin?err=شناسه+سفارش+نامعتبر+است", http.StatusSeeOther)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Redirect(w, r, "/admin?err=فرم+خوانا+نیست", http.StatusSeeOther)
			return
		}
		if !validCSRFToken(r.FormValue("csrf_token")) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		status := r.FormValue("status")
		if !validStatuses[status] {
			http.Redirect(w, r, "/admin?err=وضعیت+نامعتبر+است", http.StatusSeeOther)
			return
		}
		if _, err := svc.SetOrderStatus(id, status); err != nil {
			if errors.Is(err, ErrNotFound) {
				http.Redirect(w, r, "/admin?err=سفارش+یافت+نشد", http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/admin?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/admin?msg=وضعیت+سفارش+%d+به+%s+تغییر+کرد", id, status), http.StatusSeeOther)
	}
}
