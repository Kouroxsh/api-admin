package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// adminPassword guards /admin. Read once from env ADMIN_PASSWORD; the
// default is only for local demo runs and is documented in the README.
var adminPassword = envOr("ADMIN_PASSWORD", "admin-demo")

// adminSessionToken is a random token minted at startup. A successful
// login sets it as an HttpOnly cookie; the server never stores a password
// in a cookie and never keeps a user table — this demo has one admin.
var adminSessionToken = mustSessionToken()

func mustSessionToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("cannot generate session token: %v", err))
	}
	return hex.EncodeToString(b)
}

const adminSessionCookie = "admin_session"

// requireAdmin redirects unauthenticated browsers to the login page.
// The cookie value is compared in constant time.
func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(adminSessionCookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(adminSessionToken)) != 1 {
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
  <label>رمز عبور<br><input type="password" name="password" autofocus></label><br>
  <button type="submit">ورود</button>
</form>
</body>
</html>`))

// adminLoginHandler serves the login form (GET) and checks the password
// (POST). On success it sets the session cookie and redirects to /admin.
func adminLoginHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = loginTemplate.Execute(w, map[string]string{"Error": r.URL.Query().Get("err")})
	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			http.Redirect(w, r, "/admin/login?err=فرم+خوانا+نیست", http.StatusSeeOther)
			return
		}
		given := r.FormValue("password")
		if len(given) != len(adminPassword) || subtle.ConstantTimeCompare([]byte(given), []byte(adminPassword)) != 1 {
			http.Redirect(w, r, "/admin/login?err=رمز+عبور+اشتباه+است", http.StatusSeeOther)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     adminSessionCookie,
			Value:    adminSessionToken,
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

// adminLogoutHandler clears the session cookie and rotates the server
// token, so a cookie copied before logout stops working.
func adminLogoutHandler(w http.ResponseWriter, r *http.Request) {
	adminSessionToken = mustSessionToken()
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
<title>پنل مدیریت فروشگاه</title>
<style>
  body { font-family: Tahoma, sans-serif; max-width: 900px; margin: 2rem auto; padding: 0 1rem; color: #222; }
  h1 { font-size: 1.4rem; }
  .stats { display: flex; gap: 1rem; margin: 1rem 0; }
  .stat { border: 1px solid #ccc; border-radius: 8px; padding: .8rem 1.2rem; flex: 1; text-align: center; }
  .stat b { display: block; font-size: 1.5rem; }
  table { width: 100%; border-collapse: collapse; margin: 1rem 0; }
  th, td { border: 1px solid #ddd; padding: .5rem; text-align: right; }
  th { background: #f2f2f2; }
  input[type=text], select { padding: .4rem; }
  button { padding: .4rem .8rem; cursor: pointer; }
  .muted { color: #666; font-size: .85rem; }
  .msg { background: #e8f5e9; border: 1px solid #a5d6a7; padding: .6rem; border-radius: 6px; }
  .err { background: #fce4ec; border: 1px solid #ef9a9a; padding: .6rem; border-radius: 6px; }
</style>
</head>
<body>
<h1>پنل مدیریت فروشگاه — نمونه نمایشی</h1>
<p class="muted">داده‌ها در فایل SQLite ذخیره می‌شوند؛ با خاموش شدن سرور پاک نمی‌شوند. <a href="/admin/logout">خروج</a></p>

{{if .Message}}<p class="msg">{{.Message}}</p>{{end}}
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}

<div class="stats">
  <div class="stat"><b>{{.ProductCount}}</b>محصول</div>
  <div class="stat"><b>{{.OrderCount}}</b>سفارش</div>
  <div class="stat"><b>{{.Revenue}}</b>تومان درآمد (بدون لغوشده‌ها)</div>
</div>

<h2>محصولات</h2>
<input type="text" id="q" placeholder="جستجو بر اساس نام یا SKU…" oninput="filterProducts()" style="width: 100%; margin-bottom: .5rem">
<table id="products">
  <tr><th>شناسه</th><th>SKU</th><th>نام</th><th>قیمت (تومان)</th><th>موجودی</th></tr>
  {{range .Products}}
  <tr><td>{{.ID}}</td><td>{{.SKU}}</td><td>{{.Name}}</td><td>{{.Price}}</td><td>{{.Stock}}</td></tr>
  {{end}}
</table>

<h2>سفارش‌ها</h2>
<table>
  <tr><th>شناسه</th><th>محصول</th><th>تعداد</th><th>مبلغ (تومان)</th><th>وضعیت</th><th>تغییر وضعیت</th></tr>
  {{range .Orders}}
  <tr>
    <td>{{.ID}}</td><td>{{.ProductID}}</td><td>{{.Qty}}</td><td>{{.Total}}</td><td>{{.Status}}</td>
    <td>
      <form method="POST" action="/admin/orders/{{.ID}}/status" style="display:inline">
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
</table>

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
		status := r.FormValue("status")
		if !validStatuses[status] {
			http.Redirect(w, r, "/admin?err=وضعیت+نامعتبر+است", http.StatusSeeOther)
			return
		}
		if _, err := svc.SetOrderStatus(id, status); err != nil {
			http.Redirect(w, r, "/admin?err=سفارش+یافت+نشد", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/admin?msg=وضعیت+سفارش+%d+به+%s+تغییر+کرد", id, status), http.StatusSeeOther)
	}
}
