# ============================================================================
# UIGS Makefile - Unified Identity Graph System
# ============================================================================

.PHONY: help up down logs build test test-python train-links links clean dev frontend graph-engine replay rebuild-graph login-demo prod-local-up prod-local-down smoke

# Default target
help:
	@echo "UIGS - Unified Identity Graph System"
	@echo ""
	@echo "Core Commands:"
	@echo "  make up           - Start all services (docker-compose up -d)"
	@echo "  make down         - Stop all services"
	@echo "  make logs         - View all service logs"
	@echo "  make build        - Build all service images"
	@echo "  make clean        - Remove all containers and volumes"
	@echo ""
	@echo "Development:"
	@echo "  make dev          - Start infrastructure only (for local dev)"
	@echo "  make test         - Run all tests"
	@echo "  make test-e2e     - End-to-end checks against the running stack"
	@echo "  make test-api     - Test API endpoints with curl"
	@echo "  make seed         - Ingest sample credentials"
	@echo ""
	@echo "Service-Specific:"
	@echo "  make logs-ingestion     - View ingestion service logs"
	@echo "  make logs-graph-engine  - View graph engine logs"
	@echo "  make logs-frontend      - View frontend logs"
	@echo "  make test-graphql       - Test GraphQL queries"
	@echo "  make test-python        - Run the intelligence service's tests"
	@echo "  make train-links        - Retrain the link scorer and log its metrics"
	@echo "  make links              - Ask for link suggestions over GraphQL"
	@echo "  make process            - Process pending queue messages"
	@echo "  make replay             - Re-publish every stored event to the graph engine"
	@echo "  make rebuild-graph      - Wipe Neo4j and rebuild it from the Postgres audit log"
	@echo "  make login-demo         - Get a demo access token (for curl / non-anonymous setups)"
	@echo ""
	@echo "Production:"
	@echo "  make prod-local-up      - Run the Go services locally against the cloud services in .env.production"
	@echo "  make prod-local-down    - Stop them"
	@echo "  make smoke              - Smoke test a deployment (default: prod-local; set UIGS_INGEST_URL/UIGS_GRAPH_URL)"
	@echo ""

# ============================================================================
# Core Commands
# ============================================================================

# Start all services
up:
	docker compose up -d
	@echo ""
	@echo "✅ All services started. Access points:"
	@echo "  - Frontend:       http://localhost:3000"
	@echo "  - Ingestion API:  http://localhost:8081"
	@echo "  - GraphQL API:    http://localhost:8082/graphql"
	@echo "  - Neo4j Browser:  http://localhost:7474"
	@echo "  - RabbitMQ Mgmt:  http://localhost:15672"
	@echo ""

# Stop all services
down:
	docker compose down

# View all logs
logs:
	docker compose logs -f

# Build all images
build:
	docker compose build

# Clean up everything
clean:
	docker compose down -v --rmi local
	@echo "Cleaned up containers, volumes, and local images"

# ============================================================================
# Development
# ============================================================================

# Start infrastructure only (for local development)
dev:
	docker compose up -d postgres neo4j rabbitmq redis
	@echo ""
	@echo "Infrastructure started. Now run services locally:"
	@echo "  Ingestion:    cd services/ingestion && APP_ENV=development ALLOW_ANONYMOUS_DEV=true REDIS_URL=redis://localhost:6379/0 go run ./cmd/server"
	@echo "  Graph Engine: cd services/graph-engine && APP_ENV=development ALLOW_ANONYMOUS_DEV=true REDIS_URL=redis://localhost:6379/0 go run ./cmd/server"
	@echo "  Frontend:     cd services/frontend && npm run dev"
	@echo ""

# Run all tests
test: test-go test-python
	@echo "All tests completed"

# The intelligence service's tests: pure Python, no containers needed.
test-python:
	@echo "Running intelligence tests..."
	cd services/intelligence && python -m pytest -q

# Retrain the link scorer offline; the model file is what ships.
train-links:
	cd services/intelligence && python -m training.train --out model/links-v1.json

# End-to-end checks against the running stack (make up first). Stops and restarts RabbitMQ.
test-e2e:
	cd tests/e2e && UIGS_E2E=1 go test -count=1 -v ./...

# Smoke test a deployment: defaults to prod-local; override the URLs for Render.
SMOKE_INGEST_URL ?= http://localhost:18081
SMOKE_GRAPH_URL ?= http://localhost:18082
smoke:
	cd tests/e2e && UIGS_SMOKE=1 UIGS_INGEST_URL=$(SMOKE_INGEST_URL) UIGS_GRAPH_URL=$(SMOKE_GRAPH_URL) \
		go test -count=1 -v -run TestSmoke ./...

prod-local-up:
	docker compose -f docker-compose.prod-local.yml up -d --build

prod-local-down:
	docker compose -f docker-compose.prod-local.yml down

# Run Go tests
test-go:
	@echo "Running Go tests..."
	cd pkg && go test ./...
	cd services/ingestion && go test ./...
	cd services/graph-engine && go test ./...
	cd tests/e2e && go vet ./...


# ============================================================================
# API Testing
# ============================================================================

# Test ingestion API
test-api:
	@echo "Testing ingestion health..."
	@curl -s http://localhost:8081/health | jq .
	@echo ""
	@echo "Testing graph-engine health..."
	@curl -s http://localhost:8082/health | jq .
	@echo ""
	@echo "Testing ingest endpoint..."
	@curl -s -X POST http://localhost:8081/api/v1/ingest \
		-H "Content-Type: application/json" \
		-d '{"source_type": "VC", "payload": {"@context": ["https://www.w3.org/2018/credentials/v1"], "type": ["VerifiableCredential"], "issuer": "did:example:test", "issuanceDate": "2024-01-01T00:00:00Z", "credentialSubject": {"name": "Test User"}}}' | jq .
	@echo ""

# Test GraphQL queries
test-graphql:
	@echo "Testing GraphQL identity graph query..."
	@curl -s -X POST http://localhost:8082/graphql \
		-H "Content-Type: application/json" \
		-d '{"query":"{ identityGraph { nodeCount edgeCount } }"}' | jq .
	@echo ""
	@echo "Testing GraphQL conflicts query..."
	@curl -s -X POST http://localhost:8082/graphql \
		-H "Content-Type: application/json" \
		-d '{"query":"{ conflicts { attribute claimAValue claimBValue } }"}' | jq .
	@echo ""

# Phase 4: suggested links between the caller's credentials
links:
	@curl -s -X POST http://localhost:8082/graphql \
		-H "Content-Type: application/json" \
		-d '{"query":"{ linkSuggestions(limit: 5) { pairId score contributions { feature weight } } }"}' | jq .

# Process pending queue messages
process:
	@echo "Processing pending events..."
	@curl -s -X POST http://localhost:8082/process | jq .

# Seed sample data
seed:
	@echo "Ingesting sample credentials..."
	@for file in data/samples/*.json; do \
		echo "Ingesting: $$file"; \
		curl -s -X POST http://localhost:8081/api/v1/ingest \
			-H "Content-Type: application/json" \
			-d "{\"source_type\": \"VC\", \"payload\": $$(cat $$file)}" | jq .; \
	done
	@echo ""
	@echo "Processing events..."
	@curl -s -X POST http://localhost:8082/process | jq .

# ============================================================================
# Service-Specific Logs
# ============================================================================

logs-ingestion:
	docker logs -f uigs-ingestion

logs-graph-engine:
	docker logs -f uigs-graph-engine

logs-frontend:
	docker logs -f uigs-frontend

logs-neo4j:
	docker logs -f uigs-neo4j

logs-rabbitmq:
	docker logs -f uigs-rabbitmq

# ============================================================================
# Neo4j Queries
# ============================================================================

# Show graph stats in Neo4j
neo4j-stats:
	@echo "Node counts:"
	@docker exec uigs-neo4j cypher-shell -u neo4j -p neo4j_password_2024 \
		"MATCH (n) RETURN labels(n)[0] AS Type, count(*) AS Count ORDER BY Count DESC;"
	@echo ""
	@echo "Edge counts:"
	@docker exec uigs-neo4j cypher-shell -u neo4j -p neo4j_password_2024 \
		"MATCH ()-[r]->() RETURN type(r) AS Type, count(*) AS Count ORDER BY Count DESC;"

# Clear all Neo4j data
neo4j-clear:
	@echo "Clearing all Neo4j data..."
	@docker exec uigs-neo4j cypher-shell -u neo4j -p neo4j_password_2024 \
		"MATCH (n) DETACH DELETE n;"
	@# Drop cached graphs too, or the API serves the wiped graph until the cache expires.
	@docker exec uigs-redis sh -c "redis-cli --scan --pattern 'graph:*' | xargs -r redis-cli DEL" >/dev/null
	@echo "Done"

# ============================================================================
# Initialize/Setup
# ============================================================================

# Initialize Go modules
go-init:
	cd services/ingestion && go mod tidy
	cd services/graph-engine && go mod tidy
	go work init ./pkg ./services/ingestion ./services/graph-engine 2>/dev/null || true

# Initialize Frontend
npm-init:
	cd services/frontend && npm install

# Open frontend in browser
open:
	@xdg-open http://localhost:3000 2>/dev/null || open http://localhost:3000 2>/dev/null || echo "Open http://localhost:3000 in your browser"

# ============================================================================
# Auth and replay
# ============================================================================

# Prints a demo access token; use it as `-H "Authorization: Bearer <token>"`.
login-demo:
	@curl -s -X POST http://localhost:8081/api/v1/auth/demo | jq -r .access_token

# Re-publish every stored event; the graph engine skips ones it already applied.
replay:
	docker exec uigs-ingestion ./main replay

# Neo4j is a projection of the audit log, so it can be rebuilt from scratch.
rebuild-graph: neo4j-clear replay
	@echo "Graph rebuild queued; the graph engine is applying the events now."
