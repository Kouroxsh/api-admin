# Shop admin walkthrough

A small Go/SQLite shop API with a server-rendered admin panel. The screenshots are from the actual application running locally against a disposable database with sample products and orders.

- [Desktop dashboard](admin-desktop.png)
- [Mobile dashboard](admin-mobile.png)

## Reproduce

From the repository root, with Go 1.26 and Python 3:

```sh
go vet ./...
go test -count=1 ./...
go build -trimpath -o /tmp/api-admin .
python3 scripts/smoke_test.py /tmp/api-admin
```

For the admin UI, follow the credentials and startup commands in the [README](../README.md). Sign in, filter products by SKU, and change a pending order to paid or cancelled.

## Verification

- Fixed the CI source corruption: two Go source files had been stored as Base64 text rather than Go.
- All 30 Go tests passed locally after restoring source and configuring explicit test-only credentials.
- Local build, formatting and vet passed.
- A separate Python HTTP client checked health, unauthenticated rejection, product and order creation, total calculation, inventory decrement and restoration after cancellation against a freshly built process.
- Browser checks exercised real admin login, product filtering, order status changes and responsive layout.

The database and credentials used for these checks were disposable. No third-party service or production account was contacted. A provider sandbox is needed to validate a real external integration. The local verification is separate from the remote CI result.
