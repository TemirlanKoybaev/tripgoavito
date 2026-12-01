-include .env

.PHONY: generate migrate migrate-down run test

generate:
	go tool oapi-codegen \
		-generate types,chi-server \
		-include-operation-ids createTrip,getTrip,finishTrip,createTripPosition,listTripPositions,health,ready \
		-package api \
		-o api/api.gen.go \
		contracts/openapi/trip-service.openapi.yaml
	tools_dir=$$(mktemp -d) && trap 'rm -rf "$$tools_dir"' EXIT && \
		go build -o "$$tools_dir/protoc-gen-go" google.golang.org/protobuf/cmd/protoc-gen-go && \
		go build -o "$$tools_dir/protoc-gen-go-grpc" google.golang.org/grpc/cmd/protoc-gen-go-grpc && \
		mkdir -p internal/generated && \
		PATH="$$tools_dir:$$PATH" protoc -I contracts/proto \
			--go_out=internal/generated --go_opt=paths=source_relative \
			--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
			contracts/proto/trip/v1/trip_service.proto

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

run:
	go run ./cmd/trip-service

test:
	go test -race -cover $$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...)
lint:
	golangci-lint run ./...
test-integration:
	set -a; . ./.env; set +a; go test -tags=integration -race -count=1 ./internal/repository/... ./internal/container
