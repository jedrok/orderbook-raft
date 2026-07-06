.PHONY: help proto build test tidy run-node clean

help:
	@echo "Targets:"
	@echo "  make tidy       - resolve/download Go module dependencies"
	@echo "  make proto      - regenerate Go code from api/orderbook.proto"
	@echo "  make build      - build all packages"
	@echo "  make test       - run all tests"
	@echo "  make run-node   - run the node binary"
	@echo "  make clean      - remove generated proto files"
	@echo "  make run-client - run the client binary"
	

proto:
	protoc --go_out=. --go_opt=paths=source_relative \
	       --go-grpc_out=. --go-grpc_opt=paths=source_relative \
	       api/orderbook.proto

tidy:
	go mod tidy

build:
	go build ./...

test:
	go test ./... -count=1

run-node:
	go run ./cmd/node/main.go 

run-client:
	go run ./client/main.go	

clean:
	rm -f api/orderbook.pb.go api/orderbook_grpc.pb.go
	