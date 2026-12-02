APP := api-admin-demo
GO  := go

.PHONY: build test vet run fmt clean

build:
	$(GO) build -o $(APP) .

test:
	$(GO) test -count=1 ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

run:
	$(GO) run .

clean:
	rm -f $(APP) shop.db shop.db-shm shop.db-wal
