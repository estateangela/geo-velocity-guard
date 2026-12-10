.PHONY: test test-integration lint vuln run up smoke cover

test:
	go test -race ./...

# Needs Postgres: `docker compose up -d db` first.
test-integration:
	TEST_DATABASE_URL=postgres://gvg:gvg@localhost:5432/gvg?sslmode=disable go test -race -run Postgres -count=1 ./internal/service/

lint:
	golangci-lint run ./...

vuln:
	govulncheck ./...

cover:
	go test -race -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1

run:
	DEMO_SIMULATE_IP=true ADMIN_TOKEN=local-admin go run ./cmd/server

up:
	docker compose up --build

smoke:
	./scripts/smoke.sh $${BASE_URL:-http://localhost:8080}
