FROM golang:1.24.2-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/service ./cmd/aggregator \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/catalog-loader ./cmd/catalog-loader
FROM build AS integration-test
RUN CGO_ENABLED=0 go test -c -o /ingest.test ./internal/adapter/outbound/postgres
ENTRYPOINT ["/ingest.test", "-test.v", "-test.timeout=120s"]
FROM alpine:3.21
RUN addgroup -g 10001 app && adduser -D -u 10001 -G app app
COPY --from=build /out/ /
USER app
EXPOSE 9000
ENTRYPOINT ["/service"]
