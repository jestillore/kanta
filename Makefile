TEST_DSN ?= kanta:kanta@tcp(127.0.0.1:3306)/?charset=utf8mb4&parseTime=True&loc=UTC

.PHONY: dev-deps web build test check run

dev-deps:            ## Start MySQL and Redis
	docker compose up -d --wait mysql redis

web:                 ## Build the React app into internal/webui/dist
	node scripts/copy-worklet.mjs
	npm run build

build: web          ## Build the single binary
	go build -trimpath -o bin/kanta .

test:                ## Go tests (MySQL store tests run when MySQL is up) and frontend tests
	KANTA_TEST_MYSQL_DSN='$(TEST_DSN)' go test -race -coverprofile=coverage.out ./...
	npm test

check: test         ## Everything CI runs
	test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...
	go tool govulncheck ./...
	npm run lint
	npx tsc -b

run: build           ## Run against the docker compose MySQL and Redis
	KANTA_MYSQL_DSN='kanta:kanta@tcp(127.0.0.1:3306)/kanta?charset=utf8mb4&parseTime=True&loc=UTC' \
	KANTA_REDIS_ADDR=127.0.0.1:6379 KANTA_DEV=true ./bin/kanta serve
