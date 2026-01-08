# Variables
BINARY_NAME=gateway
MAIN_PATH=cmd/server/main.go
SDK_MODULE=git.xsenth.com/neosenth/vihi-gen-go

.PHONY: all build run tidy clean help test dev

# Default target: build the binary
all: build

build: ## Build the gateway binary
	@echo "Building $(BINARY_NAME)..."
	go build -o bin/$(BINARY_NAME) $(MAIN_PATH)

run: ## Run the gateway locally using go run
	@echo "Starting $(BINARY_NAME)..."
	go run $(MAIN_PATH)

dev: ## Run with hot reload (requires air: go install github.com/air-verse/air@latest)
	@if command -v air >/dev/null 2>&1; then \
		air; \
	else \
		echo "air not found. Install with: go install github.com/air-verse/air@latest"; \
		echo "Falling back to regular run..."; \
		$(MAKE) run; \
	fi

tidy: ## Tidy go modules
	go mod tidy

clean: ## Remove build artifacts
	@echo "Cleaning..."
	rm -rf bin/
	rm -rf tmp/

test: ## Run tests
	go test -v ./...

lint: ## Run linter (requires golangci-lint)
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not found. Install with: brew install golangci-lint"; \
		exit 1; \
	fi

fmt: ## Format code
	go fmt ./...

vet: ## Run go vet
	go vet ./...

# ==================== Docker ====================

docker-build: ## Build Docker image
	@echo "Building Docker image..."
	docker build -t vihi-gateway:latest .

docker-run: ## Run Docker container
	@echo "Running Docker container..."
	docker run -p 8080:8080 --env-file .env vihi-gateway:latest

# ==================== Environment ====================

env-setup: ## Copy env.example to .env if .env doesn't exist
	@if [ ! -f .env ]; then \
		cp env.example .env; \
		echo ".env file created from env.example"; \
		echo "Please update .env with your configuration"; \
	else \
		echo ".env already exists"; \
	fi

env-show: ## Show current environment configuration (non-sensitive)
	@echo "Current configuration:"
	@echo "  PORT:                    $${PORT:-8080}"
	@echo "  REDIS_ADDR:              $${REDIS_ADDR:-localhost:6379}"
	@echo "  RATE_LIMIT_PER_MIN:      $${RATE_LIMIT_PER_MIN:-60}"
	@echo "  RATE_LIMIT_PER_HOUR:     $${RATE_LIMIT_PER_HOUR:-1000}"
	@echo "  CIRCUIT_BREAKER_THRESHOLD: $${CIRCUIT_BREAKER_THRESHOLD:-5}"
	@echo ""
	@echo "Service URLs configured:"
	@env | grep "^SERVICE_URL_" | sort || echo "  (none - using defaults)"
	@echo ""
	@echo "Public Endpoints configured:"
	@env | grep "^PUBLIC_ENDPOINT_" | sort || echo "  (none - using defaults)"

# ==================== Help ====================

help: ## Show this help message
	@echo "Usage: make [target]"
	@echo ""
	@echo "Build & Run:"
	@grep -E '^(build|run|dev|update-sdk|update-and-run|tidy|clean|test):.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Code Quality:"
	@grep -E '^(lint|fmt|vet):.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Docker:"
	@grep -E '^docker-[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Environment:"
	@grep -E '^env-[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Examples:"
	@echo "  make build              # Build the gateway binary"
	@echo "  make run                # Run the gateway"
	@echo "  make dev                # Run with hot reload"
	@echo "  make update-sdk         # Update proto SDK"
	@echo "  make env-setup          # Create .env from example"

