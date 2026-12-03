.PHONY: build run test

build:
	cd server && go generate ./internal/source && go build -trimpath -o bin/jagent-server ./cmd/jagent-server

run: build
	./server/bin/jagent-server

test:
	cd server && go test -race ./... && go vet ./...
