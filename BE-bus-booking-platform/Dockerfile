# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/server ./cmd/api

# Run stage
FROM alpine:3.19

# Install ca-certificates using reliable mirrors with aggressive retry
# Using multiple mirrors for redundancy: uk.alpinelinux.org + fastly
RUN for i in 1 2 3 4 5 6 7 8 9 10; do \
        echo "Attempt $i/10: apk add ca-certificates..." && \
        apk add --no-cache \
            -X https://uk.alpinelinux.org/alpine/v3.19/main \
            -X https://uk.alpinelinux.org/alpine/v3.19/community \
            -X https://alpine.global.ssl.fastly.net/alpine/v3.19/main \
            -X https://alpine.global.ssl.fastly.net/alpine/v3.19/community \
            ca-certificates && break || \
        (echo "Retry in 5s..." && sleep 5); \
    done

WORKDIR /app
COPY --from=builder /app/server .
COPY --from=builder /app/internal/database/migrations ./migrations
COPY --from=builder /app/.env.example ./.env

EXPOSE 8080
CMD ["./server"]