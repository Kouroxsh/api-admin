# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api-admin-demo .

FROM scratch
COPY --from=build /out/api-admin-demo /api-admin-demo
VOLUME /data
ENV ADDR=:8080 DB_PATH=/data/shop.db
EXPOSE 8080
ENTRYPOINT ["/api-admin-demo"]
