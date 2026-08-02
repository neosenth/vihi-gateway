# Variables
BINARY_NAME=gateway
MAIN_PATH=cmd/server/main.go
SDK_MODULE=github.com/neosenth/vihi-gen-go
# The gen-go MODULE PATH above is correct and must not change, but it is hosted
# in neosenth/pivot-vihi-gen-go (the un-prefixed neosenth/vihi-gen-go repo on
# GitHub is a STALE duplicate that stops at v0.0.189). SDK_GIT_REWRITE injects
# the rewrite per-invocation so `make update-sdk` never needs — or silently
# depends on — a machine-local `git config --global url.*.insteadOf`.
SDK_GIT_REWRITE=GIT_CONFIG_COUNT=1 \
  GIT_CONFIG_KEY_0=url.https://github.com/neosenth/pivot-vihi-gen-go.insteadOf \
  GIT_CONFIG_VALUE_0=https://github.com/neosenth/vihi-gen-go

.PHONY: all build run generate-registry verify-registry update-sdk update-and-run tidy clean help test dev tag tag-patch tag-minor tag-major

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

generate-registry: ## Regenerate static service registry from vihi-gen-go
	@echo "Generating gateway static registry..."
	go run ./tools/registrygen
	@echo "Registry generated successfully."

verify-registry: ## Fail if generated registry is stale
	@echo "Verifying generated gateway static registry..."
	go run ./tools/registrygen
	@git diff --quiet -- internal/gateway/static_registry_gen.go || ( \
		echo "ERROR: internal/gateway/static_registry_gen.go is stale."; \
		echo "Run 'make generate-registry' (or 'make update-sdk') and commit the result."; \
		git --no-pager diff -- internal/gateway/static_registry_gen.go; \
		exit 1 \
	)
	@echo "Registry is up to date."

update-sdk: ## Update the VIHI Gen-Go SDK to the latest version
	@echo "Updating SDK $(SDK_MODULE)..."
	$(SDK_GIT_REWRITE) go get -u $(SDK_MODULE)
	go mod tidy
	$(MAKE) generate-registry
	@echo "SDK updated successfully."

update-and-run: update-sdk run ## Update the SDK and then run the service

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
	@grep -E '^(build|run|dev|generate-registry|verify-registry|update-sdk|update-and-run|tidy|clean|test):.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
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
	@echo "  make generate-registry  # Regenerate static routes from SDK"
	@echo "  make verify-registry    # Ensure generated routes are current"
	@echo "  make update-sdk         # Update proto SDK"
	@echo "  make env-setup          # Create .env from example"

# ==================== Version Control ====================

tag: tag-patch ## Tag and push a new version (defaults to patch)

tag-patch: ## Increment patch version (v1.0.0 -> v1.0.1)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	PATCH=$$(echo $$LATEST | sed 's/v//' | cut -d. -f3); \
	NEW_PATCH=$$((PATCH + 1)); \
	NEW_TAG="v$$MAJOR.$$MINOR.$$NEW_PATCH"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-minor: ## Increment minor version (v1.0.3 -> v1.1.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	NEW_MINOR=$$((MINOR + 1)); \
	NEW_TAG="v$$MAJOR.$$NEW_MINOR.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-major: ## Increment major version (v1.2.3 -> v2.0.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	NEW_MAJOR=$$((MAJOR + 1)); \
	NEW_TAG="v$$NEW_MAJOR.0.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG


