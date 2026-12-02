# api-admin

A small shop backend in Go. Products and orders over a REST API, SQLite underneath, and an admin page where you can look at orders and change their status.

Needs Go 1.26.

```bash
go run .
```

It comes up on `http://localhost:8080` with three products and two orders already in it, so there's something to look at right away. The admin panel is at `/admin`, password is `admin-demo` unless you change it.

Tests:

```bash
go test ./...
```

Or with Docker:

```bash
docker compose up --build
```

Orders are the interesting bit: the total is worked out from the product prices and the stock goes down when you order. The API uses an `X-API-Key` header, the admin panel is a password plus a session cookie. Lists can be paged and sorted, every request is logged, and there's a `/healthz` endpoint. 18 tests, one of them boots a real server and talks to it over actual HTTP.

## API

All answers share one shape, `{"ok": true, "data": ...}` or an error, and lists come with a `meta` object for paging.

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
| POST | `/api/orders/{id}/status` | Change status (`pending`, `paid`, `shipped`, `cancelled`) |

An example:

```bash
curl -H "X-API-Key: demo-secret-key" http://localhost:8080/api/products
```

```json
{"data":[{"id":1,"sku":"KB-001","name":"کیبورد مکانیکی","price":2850000,"stock":10}],"meta":{"page":1,"per_page":20,"total":3,"pages":1},"ok":true}
```

You can change the address, the database file, the API key and the admin password with `ADDR`, `DB_PATH`, `API_KEY` and `ADMIN_PASSWORD`. The defaults are only for running it on your own machine.

This isn't a production system — one SQLite file, one admin, one fixed API key, no HTTPS and no rate limiting. Its Docker image was never built on the machine where this was made (pulling the base image from Docker Hub was blocked there); the build runs on GitHub Actions.
