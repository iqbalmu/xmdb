.PHONY: build run install clean test lint docker-build docker-run demo demo-down

# Binary name
BINARY_NAME=xmdb
DOCKER_IMAGE=xmdb:latest

# Build the binary
build:
	@echo "Building $(BINARY_NAME)..."
	go build -o bin/$(BINARY_NAME) ./cmd/xmdb

# Run the application
run: build
	@./bin/$(BINARY_NAME)

# Install to system
install: build
	@echo "Installing $(BINARY_NAME) to /usr/local/bin..."
	sudo cp bin/$(BINARY_NAME) /usr/local/bin/
	@echo "Done! Run '$(BINARY_NAME)' to use"

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -rf bin/
	go clean

# Run tests
test:
	go test -v ./...

# Lint (config in .golangci.yml; install: https://golangci-lint.run)
lint:
	golangci-lint run

# Build Docker image
docker-build:
	@echo "Building Docker image $(DOCKER_IMAGE)..."
	docker build -t $(DOCKER_IMAGE) .

# Run in Docker. --network host is required on Linux: xmdb talks to the
# databases over the host's loopback ports, and root matches /root/.xmdb in
# the image.
docker-run: docker-build
	docker run --rm -it \
		--network host \
		-v /var/run/docker.sock:/var/run/docker.sock \
		-v ${HOME}/.xmdb:/root/.xmdb \
		$(DOCKER_IMAGE)

# Development mode
dev:
	go run ./cmd/xmdb

# Format code
fmt:
	go fmt ./...

# Tidy dependencies
tidy:
	go mod tidy

# Download dependencies
deps:
	go mod download

# Create one seeded demo database per engine (skip instances that already exist)
demo:
	@bash examples/seed/run-all.sh up

# Remove only the demo databases created by `make demo`
demo-down:
	@bash examples/seed/run-all.sh down

# Test a release build locally (no upload; requires goreleaser)
release-snapshot:
	goreleaser release --snapshot --clean

# Check the release configuration
release-check:
	goreleaser check

