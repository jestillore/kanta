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
KANTA_MEDIA_DIR ?= data/media
export KANTA_MYSQL_DSN KANTA_REDIS_ADDR KANTA_DEV KANTA_MEDIA_DIR

DATASET_URL ?= https://huggingface.co/datasets/projectlosangeles/Galaxy-MIDI-Dataset/resolve/main/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz
DATASET_ARCHIVE ?= data/dataset/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz
IMPORT_DONE ?= import.done
# freemidis.net pages to download, separated by spaces: the name in the page's
# address, such as Pilipino_Music for https://freemidis.net/Pilipino_Music/
FREEMIDIS_PAGES ?= Pilipino_Music
FREEMIDIS_DIR ?= data/freemidis
FREEMIDIS_DOWNLOADED := $(FREEMIDIS_PAGES:%=$(FREEMIDIS_DIR)/%/download.done)
FREEMIDIS_IMPORTED := $(FREEMIDIS_PAGES:%=$(FREEMIDIS_DIR)/%/import.done)
TEST_DSN ?= kanta:kanta@tcp(127.0.0.1:3306)/?charset=utf8mb4&parseTime=True&loc=UTC

# Keeps a Mac awake during long downloads and imports; nothing elsewhere.
KEEP_AWAKE := $(shell command -v caffeinate >/dev/null 2>&1 && echo caffeinate -i)

.PHONY: dev-deps web build test check run tunnel logs stop serve download download-galaxy download-freemidis import import-galaxy import-freemidis reimport
# Keep the markers: make would otherwise delete them as intermediate files.
.SECONDARY: $(FREEMIDIS_DOWNLOADED)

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

APP_COMPOSE := docker compose -f docker-compose.yml -f docker-compose.app.yml

# The app and the tunnel are separate, so updating the app (make run again)
# leaves the tunnel connected: only the app restarts, in a few seconds.
run:                 ## Build and start the app (with MySQL and Redis) in the background; run again to update it
	$(APP_COMPOSE) build app
	@# The new version updates the tables first, while the running one keeps serving.
	$(APP_COMPOSE) run --rm app migrate
	$(APP_COMPOSE) up -d --wait app
	@echo "Kanta is running: http://localhost:8080 (make logs to follow it, make tunnel to put it online)"

tunnel:              ## Start the Cloudflare tunnel in the background; it keeps running while the app updates
	@test -n "$(CLOUDFLARE_TUNNEL_TOKEN)" || { echo "Set CLOUDFLARE_TUNNEL_TOKEN in .env to the token of your Cloudflare tunnel." >&2; exit 1; }
	$(APP_COMPOSE) up -d --no-deps cloudflared

logs:                ## Follow the app's and the tunnel's logs
	$(APP_COMPOSE) logs -f app cloudflared

stop:                ## Stop the app and the tunnel; MySQL and Redis keep running
	$(APP_COMPOSE) stop cloudflared app

serve: build         ## Run the server on this computer instead, with the settings from .env
	./bin/kanta serve

download: download-galaxy download-freemidis   ## Download everything; finished downloads are skipped

download-galaxy: $(DATASET_ARCHIVE)   ## Download the Galaxy dataset archive
	@echo "Dataset archive is ready: $(DATASET_ARCHIVE)"

# The download goes to a .part file that is renamed only when complete, so a
# broken download is never taken for a finished one. Rerunning resumes it.
$(DATASET_ARCHIVE):
	@mkdir -p "$(dir $@)"
	$(KEEP_AWAKE) curl -fL --retry 5 -C - -o "$@.part" "$(DATASET_URL)"
	mv "$@.part" "$@"

download-freemidis: $(FREEMIDIS_DOWNLOADED)   ## Download the freemidis.net pages in FREEMIDIS_PAGES
	@echo "freemidis.net pages are ready: $(FREEMIDIS_PAGES)"

# The downloader skips songs it already has, so an interrupted run resumes.
# The marker is written only when a run gets through the whole page.
$(FREEMIDIS_DIR)/%/download.done: | bin/kanta
	$(KEEP_AWAKE) ./bin/kanta freemidis -out "$(FREEMIDIS_DIR)" "$*"
	touch "$@"

import: import-galaxy import-freemidis   ## Import everything downloaded; finished imports are skipped

import-galaxy: $(IMPORT_DONE)   ## Import the Galaxy archive once; delete import.done to import again
	@echo "Import is done ($(IMPORT_DONE) exists). Delete it to import again."

# Order-only prerequisites: a newer archive or binary doesn't trigger a new import.
$(IMPORT_DONE): | $(DATASET_ARCHIVE) bin/kanta
	set -o pipefail; $(KEEP_AWAKE) ./bin/kanta ingest < "$(DATASET_ARCHIVE)" 2>&1 | tee import.log
	touch "$@"

import-freemidis: $(FREEMIDIS_IMPORTED)   ## Import the freemidis.net pages in FREEMIDIS_PAGES
	@echo "freemidis.net pages are imported: $(FREEMIDIS_PAGES)"

# A page downloaded again after its import is imported again; songs already
# in the catalog are updated, not duplicated.
$(FREEMIDIS_DIR)/%/import.done: $(FREEMIDIS_DIR)/%/download.done | bin/kanta
	set -o pipefail; ./bin/kanta ingest -dir "$(FREEMIDIS_DIR)/$*" 2>&1 | tee -a import.log
	touch "$@"

# Every imported song keeps its MIDI in the media folder, and the title lists
# are saved there too, so the catalog can be rebuilt without the downloads:
# after an importer change, or on a new machine with an empty database.
reimport: | bin/kanta   ## Re-import every song from KANTA_MEDIA_DIR; no downloads needed
	@test -d "$(KANTA_MEDIA_DIR)/midi" || { echo "No songs in $(KANTA_MEDIA_DIR)/midi: copy the media folder here, or run make import"; exit 1; }
	set -o pipefail; $(KEEP_AWAKE) ./bin/kanta ingest -dir "$(KANTA_MEDIA_DIR)/midi" 2>&1 | tee -a import.log
