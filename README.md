# api-admin

Backend for a small shop in Go: an API for products and orders, a SQLite database, and an admin panel that shows orders and changes their status.

## Demo

![Actual shop admin running locally with sample data](docs/admin-desktop.png)

[Mobile screenshot](docs/admin-mobile.png) · [Walkthrough and verification](docs/DEMO.md)

## Run

Requires Go 1.26.

```bash
export API_KEY="$(openssl rand -hex 32)"
export ADMIN_PASSWORD="$(openssl rand -hex 16)"
printf "Local admin password: %s\n" "$ADMIN_PASSWORD"
go run .
```

The server starts on `http://localhost:8080` and seeds itself with three products and two sample orders. The admin panel is at `http://localhost:8080/admin` (use the password you exported).

Try changing a sample order's status in the admin panel and checking the corresponding product stock.

Tests:

```bash
go test ./...
```

With Docker:

```bash
docker compose up --build
```

## What's inside

- Full CRUD for products and orders; an order's total is calculated from product prices and stock is decremented
- Orders follow a state machine (`pending` → `paid` → `shipped`, cancellable from `pending`/`paid`); cancelling an order restores its stock, and `shipped`/`cancelled` are terminal
- API auth with an `X-API-Key` header, admin login with a password and session cookie
- Admin login is rate-limited (5 failed attempts, then a 15-minute lockout); the login form carries a one-time token, and dashboard forms carry a per-session CSRF token that is rotated on login and logout
- HTTP server timeouts (5s headers, 10s read/write, 60s idle)
- Pagination and sorting on list endpoints (`?page=` and `?sort=`)
- Request logging and a `/healthz` health endpoint
- 30 tests, including an integration test that starts a real server and hits it over real HTTP

## API

All responses share one shape: `{"ok": true, "data": ...}` or `{"ok": false, "error": "..."}`. Lists also carry a `meta` object (page, total, pages).

| Method | Path | What it does |
| --- | --- | --- |
| GET | `/healthz` | Service health |
| GET | `/api/products` | List products (`?q=` search, `?sort=name\|price\|created`, `?page=`, `?per_page=`) |
| POST | `/api/products` | Create a product |
| GET | `/api/products/{id}` | One product |
| PUT | `/api/products/{id}` | Edit a product |
| DELETE | `/api/products/{id}` | Delete a product |
| GET | `/api/orders` | List orders (`?sort=created\|total`) |
| POST | `/api/orders` | Create an order |
| GET | `/api/orders/{id}` | One order |
| POST | `/api/orders/{id}/status` | Change status (`pending`, `paid`, `shipped`, `cancelled`) — the order state machine is enforced: `pending` → `paid`/`cancelled`, `paid` → `shipped`/`cancelled`, `shipped`/`cancelled` are terminal, and cancelling restores stock |

An example:

```bash
curl -H "X-API-Key: $API_KEY" http://localhost:8080/api/products
```

```json
{"data":[{"id":1,"sku":"KB-001","name":"کیبورد مکانیکی","price":2850000,"stock":10}],"meta":{"page":1,"per_page":20,"total":3,"pages":1},"ok":true}
```

## Configuration

| Variable | Default | What it changes |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8080` | Address the server listens on |
| `DB_PATH` | `shop.db` | Path of the database file |
| `API_KEY` | Required | API key for `/api/*` |
| `ADMIN_PASSWORD` | Required | Password for the admin panel |

Credentials are required. The default listener and Docker port mapping are loopback-only. Do not expose this sample directly to the internet.

## What it's not

A sample project, not a production-ready system. One SQLite file, one admin, one fixed API key. No HTTPS. Admin login is rate-limited and dashboard forms are protected with a CSRF token. Its Docker image was not built on the machine where this sample was made (pulling the base image from Docker Hub was blocked there); the workflow is configured in GitHub Actions.
