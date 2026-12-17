# Demo

A shop backend with a product catalog, order management, stock tracking and an admin interface.

![Architecture based on source files](preview.png)

## Local walkthrough

Requirements: Go 1.26 and the dependencies in go.mod.

Use a throwaway database and localhost only. Set non-default keys before starting:

```sh
ADDR=127.0.0.1:8080 DB_PATH=portfolio-demo.db \
API_KEY=local-demo-key ADMIN_PASSWORD=local-demo-password go run .
```

1. Open http://localhost:8080/admin and sign in with the local demo password.
2. Review seeded products and orders.
3. Move a pending order to paid, then shipped. Alternatively cancel a pending or paid order to observe stock restoration.
4. Inspect the products and orders endpoints using the demo API key:

```sh
curl -H "X-API-Key: local-demo-key" http://localhost:8080/api/products
curl -H "X-API-Key: local-demo-key" http://localhost:8080/api/orders
go test ./...
```

## Verification

The diagram is based on main.go, service.go and the SQLite store. It is not a screenshot of a running deployment.

The [latest CI run inspected on 2026-12-17](https://github.com/Kouroxsh/api-admin/actions/runs/50047734703) concluded with failure; its job log was unavailable. The Go toolchain was unavailable in the local review environment, so the walkthrough and tests have not been independently executed. Do not treat this sample as production-ready.

Before a public demo: diagnose CI, confirm the build and tests, remove default credentials, use a throwaway dataset and isolate access. For a live store, also review deployment security and persistence.
