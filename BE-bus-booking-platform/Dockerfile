# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/server ./cmd/api

# Run stage
FROM alpine:3.19

# Install ca-certificates using explicit mirrors with retry (no apk update needed)
RUN for i in 1 2 3 4 5; do \
        echo "Attempt $i/5: apk add ca-certificates..." && \
        apk add --no-cache \
            -X https://mirrors.edge.kernel.org/alpine/v3.19/main \
            -X https://mirrors.edge.kernel.org/alpine/v3.19/community \
            ca-certificates && break || \
        (echo "Retry in 10s..." && sleep 10); \
    done

WORKDIR /app
COPY --from=builder /app/server .
COPY --from=builder /app/internal/database/migrations ./migrations
COPY --from=builder /app/.env.example ./.env

EXPOSE 8080
CMD ["./server"]