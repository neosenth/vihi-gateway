# Build stage
FROM cr.xsenth.com/library/golang:1.25.6-alpine3.23 AS builder

# Install git and ca-certificates (needed for fetching dependencies)
RUN apk add --no-cache git ca-certificates tzdata

# Set working directory
WORKDIR /app

# Copy go mod files
COPY go.mod go.sum ./
COPY .netrc /root/.netrc

# Download dependencies
RUN chmod 600 /root/.netrc && \
    go env -w GOPRIVATE=git.xsenth.com GONOSUMDB=git.xsenth.com && \
    go mod download && \
    rm -f /root/.netrc

# Copy source code
COPY . .

# Build the application
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /app/bin/vihi-gateway ./cmd/server

# Final stage
FROM cr.xsenth.com/library/alpine:3.23

# Install ca-certificates for HTTPS requests
RUN apk --no-cache add ca-certificates tzdata

# Create non-root user
RUN addgroup -g 1001 -S vihi && \
    adduser -u 1001 -S vihi -G vihi

# Set working directory
WORKDIR /app

# Copy binary from builder
COPY --from=builder /app/bin/vihi-gateway .

# Change ownership to non-root user
RUN chown -R vihi:vihi /app

# Switch to non-root user
USER vihi

# Expose port
EXPOSE 8000

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8000/health || exit 1

# Run the application
ENTRYPOINT ["./vihi-gateway"]

