# Kanta

A karaoke machine in the browser. One computer (connected to the TV and speakers) starts a session
and becomes the **player**: it plays MIDI songs through a soundfont synthesiser and shows the lyrics
with a karaoke wipe. Everyone else **joins** from their phone, with the session code or by scanning
the QR code on the screen, then searches songs and adds them to the queue.

Songs come from the [Galaxy MIDI Dataset](https://huggingface.co/datasets/projectlosangeles/Galaxy-MIDI-Dataset),
which is licensed **CC BY-NC-SA 4.0**: non-commercial use only, with attribution.

## How it fits together

- **Go** (Gin) serves the API and the React app, which is embedded in the binary: one binary, one image.
- **MySQL** stores songs (FULLTEXT search on title and artist) and sessions with their queues.
  Every change to a queue locks the session row and raises its version.
- **Live updates**: the player and phones get the full queue state over a **WebSocket**
  (`/api/sessions/:code/ws`). If the WebSocket can't open or keeps dropping, the browser switches to
  **long-polling** (`/api/sessions/:code/poll?since=<version>`) and retries the WebSocket every 30 s.
  Every message is the full state with a version, so a client that missed messages catches up with
  the next one. Phones also resync when they come back to the foreground.
- **Redis** pub/sub tells every server replica that a session changed. Without `KANTA_REDIS_ADDR`
  an in-memory hub is used, which is only correct for a single replica.
- The **player** is the only client holding the session's player token. It reports when a song ends
  (`/finish`, idempotent per entry), and the server starts the next one.

## Run it locally

```sh
npm install && node scripts/copy-worklet.mjs   # copies the synth's audio worklet into public/
cp .env.example .env                            # settings for every make target; edit as needed
make dev-deps                                   # MySQL 8.4 + Redis in docker compose
make build
./bin/kanta migrate && ./bin/kanta seed         # tables, and four public-domain sample songs
make run                                        # http://localhost:8080
```

`make` reads `.env` on every run; a variable set in your shell wins over `.env`. The binary itself
only reads real environment variables, so `./bin/kanta` run on its own needs them exported.

You also need a **soundfont** at `KANTA_SOUNDFONT` (default `./data/soundfont.sf2`), for example
[GeneralUser GS](https://github.com/mrbumpy409/GeneralUser-GS). The dataset also ships soundfonts in
its `SoundFonts/` folder.

Without `KANTA_MYSQL_DSN`, `kanta serve` uses in-memory storage loaded with the sample songs: handy
for a quick look, but nothing survives a restart.

To run the app itself in Docker too (the image is distroless and runs as nonroot), give it this
computer's LAN address, which the container can't see:

```sh
KANTA_PUBLIC_URL=http://192.168.1.20:8080 \
  docker compose -f docker-compose.yml -f docker-compose.app.yml up --build
```

MySQL and Redis listen on 127.0.0.1 only, because guests' phones share the network.

For frontend work, run `npm run dev` (Vite on :5173, proxying `/api` to :8080) next to the Go
server.

### Things browsers insist on

- **Open the player at `http://localhost:8080`** on the computer itself (or over https). Browsers only
  allow the audio worklet on secure pages, and localhost counts as secure.
- Phones join over plain http on the LAN. That works for everything except the in-app camera scanner,
  which needs https; the phone's own camera app scans the QR code fine. The QR code uses this
  computer's LAN address automatically, or `KANTA_PUBLIC_URL` when set.

## Import the dataset

The dataset is a single 153.7 GB `.tar.gz`. The importer keeps only MIDIs with timed lyrics (lyric
`FF 05` or KAR text `FF 01` events), plus the dataset's metadata files: a few GB end up in
`KANTA_MEDIA_DIR`.

```sh
make download   # fetches the archive to data/dataset/; does nothing once it's complete
make import     # imports it once, logging to import.log; does nothing once import.done exists
```

- `make download` writes to a `.part` file and renames it only when complete, so an interrupted
  download is never mistaken for a finished one: run it again and it resumes.
- `make import` downloads first if needed, and writes `import.done` only when the import succeeds.
  Delete `import.done` to import again; re-importing updates songs, it never duplicates them.
- Both keep a Mac awake while they run. Set `DATASET_ARCHIVE` or `IMPORT_DONE` in `.env` to use other paths.
- Once imported, the archive can be deleted (`rm data/dataset/*.tar.gz`); `make import` keeps
  skipping as long as `import.done` exists.

Without keeping the archive on disk at all:

```sh
curl -L <archive URL> | ./bin/kanta ingest
./bin/kanta ingest -dir /path/to/extracted/Galaxy-MIDI-Dataset   # or from an extracted copy
./bin/kanta ingest -metadata-only                                # re-apply titles and artists only
```

The dataset doesn't document the fields of its JSONL metadata files. The importer matches rows by any
MD5 or file-path field and reads common title, artist and genre field names. Its log reports how many
rows matched; if a file matches none, adjust the field names in `internal/ingest/metadata.go`.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `KANTA_ADDR` | `:8080` | Listen address |
| `KANTA_MYSQL_DSN` | (memory) | e.g. `kanta:kanta@tcp(127.0.0.1:3306)/kanta?charset=utf8mb4&parseTime=True&loc=UTC` |
| `KANTA_REDIS_ADDR` | (memory) | Required for more than one replica |
| `KANTA_REDIS_PASSWORD` | | |
| `KANTA_MEDIA_DIR` | `./data/media` | Imported MIDI and lyrics files |
| `KANTA_SOUNDFONT` | `./data/soundfont.sf2` | SF2 for the player |
| `KANTA_PUBLIC_URL` | (guessed) | Base URL in join links and QR codes |
| `KANTA_TRUSTED_PROXIES` | (none) | Comma-separated proxy CIDRs |
| `KANTA_ALLOWED_ORIGINS` | | Extra WebSocket origin host patterns |
| `KANTA_SESSION_TTL_HOURS` | `24` | Idle sessions are deleted after this |
| `KANTA_DEV` | `false` | Console logs, allows localhost WebSocket origins |
| `KANTA_DEV_PROXY` | | Serve the Vite dev server instead of the embedded app |

MySQL should run with `innodb_ft_min_token_size=2` and `innodb_ft_enable_stopword=0` (set in
`docker-compose.yml`) so short words and words like "the" are searchable.

## Tests

```sh
make check
```

Go store tests run against the compose MySQL in a throwaway `kanta_test_*` database per test (they
skip when MySQL is down). Redis logic is tested with miniredis.
