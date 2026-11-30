FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/catalog-service ./cmd/main.go

FROM alpine:3.20

RUN adduser -D -H -u 10001 appuser
WORKDIR /app

COPY --from=builder /out/catalog-service /app/catalog-service
COPY --from=builder /src/migrations /app/migrations

USER appuser

EXPOSE 8080 50051

ENTRYPOINT [ "/app/catalog-service" ]