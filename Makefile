.PHONY: build test test-integration up down

build:
	go build ./cmd/api
	go build ./cmd/ss
	go build ./cmd/ssd
	go build ./cmd/sscollect
	go build ./cmd/ssingest
	go build ./cmd/ssbackup

test:
	go vet ./...
	go test ./...

test-integration:
	go test -tags=integration -count=1 ./...

up:
	docker compose up -d --wait

down:
	docker compose down
