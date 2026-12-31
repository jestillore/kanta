SHELL := /bin/bash

# Settings come from .env (copy .env.example). A variable already set in the
# shell wins over .env. The binary itself never reads .env: only make does.
# .env is read on every run (no cached copy), so edits always apply. This
# works with the GNU Make 3.81 that macOS ships.
define NEWLINE


endef
ifneq ($(wildcard .env),)
$(eval $(subst <<NL>>,$(NEWLINE),$(shell awk -f scripts/env2mk.awk .env | sed 's/$$/<<NL>>/' | tr -d '\n')))
endif

KANTA_MYSQL_DSN ?= kanta:kanta@tcp(127.0.0.1:3306)/kanta?charset=utf8mb4&parseTime=True&loc=UTC
KANTA_REDIS_ADDR ?= 127.0.0.1:6379
KANTA_DEV ?= true
export KANTA_MYSQL_DSN KANTA_REDIS_ADDR KANTA_DEV

DATASET_URL ?= https://huggingface.co/datasets/projectlosangeles/Galaxy-MIDI-Dataset/resolve/main/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz
DATASET_ARCHIVE ?= data/dataset/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz
IMPORT_DONE ?= import.done
TEST_DSN ?= kanta:kanta@tcp(127.0.0.1:3306)/?charset=utf8mb4&parseTime=True&loc=UTC

# Keeps a Mac awake during long downloads and imports; nothing elsewhere.
KEEP_AWAKE := $(shell command -v caffeinate >/dev/null 2>&1 && echo caffeinate -i)

.PHONY: dev-deps web build test check run download import

dev-deps:            ## Start MySQL and Redis
	docker compose up -d --wait mysql redis

web:                 ## Build the React app into internal/webui/dist
	node scripts/copy-worklet.mjs
	npm run build

build: web          ## Build the single binary
	go build -trimpath -o bin/kanta .

bin/kanta:
	$(MAKE) build

test:                ## Go tests (MySQL store tests run when MySQL is up) and frontend tests
	KANTA_TEST_MYSQL_DSN='$(TEST_DSN)' go test -race -coverprofile=coverage.out ./...
	npm test

check: test         ## Everything CI runs
	test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...
	go tool govulncheck ./...
	npm run lint
	npx tsc -b

run: build           ## Run the server with the settings from .env
	./bin/kanta serve

download: $(DATASET_ARCHIVE)   ## Download the dataset archive; does nothing once it's complete
	@echo "Dataset archive is ready: $(DATASET_ARCHIVE)"

# The download goes to a .part file that is renamed only when complete, so a
# broken download is never taken for a finished one. Rerunning resumes it.
$(DATASET_ARCHIVE):
	@mkdir -p "$(dir $@)"
	$(KEEP_AWAKE) curl -fL --retry 5 -C - -o "$@.part" "$(DATASET_URL)"
	mv "$@.part" "$@"

import: $(IMPORT_DONE)   ## Import songs from the archive once; delete import.done to import again
	@echo "Import is done ($(IMPORT_DONE) exists). Delete it to import again."

# Order-only prerequisites: a newer archive or binary doesn't trigger a new import.
$(IMPORT_DONE): | $(DATASET_ARCHIVE) bin/kanta
	set -o pipefail; $(KEEP_AWAKE) ./bin/kanta ingest < "$(DATASET_ARCHIVE)" 2>&1 | tee import.log
	touch "$@"
