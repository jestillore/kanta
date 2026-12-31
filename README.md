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
make run                                        # app in Docker, in the background; player at http://localhost:8080
make tunnel                                     # put it online at https://kanta.estillore.dev
```

`make` reads `.env` on every run; a variable set in your shell wins over `.env`. The binary itself
only reads real environment variables, so `./bin/kanta` run on its own needs them exported.

You also need a **soundfont** at `KANTA_SOUNDFONT` (default `./data/soundfont.sf2`), for example
[GeneralUser GS](https://github.com/mrbumpy409/GeneralUser-GS). The dataset also ships soundfonts in
its `SoundFonts/` folder.

Without `KANTA_MYSQL_DSN`, `kanta serve` uses in-memory storage loaded with the sample songs: handy
for a quick look, but nothing survives a restart.

`make run` builds the app's image and starts it in the background with MySQL and Redis, and waits
until it answers. `make tunnel` starts a Cloudflare tunnel next to it, which puts it on the internet
at `https://kanta.estillore.dev`: phones join there, so guests don't need to be on your Wi-Fi, and the
in-app camera scanner works (it needs https).

To update, pull and run `make run` again. It builds the new version and lets it update the database
tables first, while the old one keeps serving. Then only the app's container is replaced; the tunnel stays
connected, so the site is down for about a second while the new container starts, and phones
reconnect by themselves. `make logs` follows the app and the tunnel, and `make stop` stops both
(MySQL and Redis keep running). Everything restarts with Docker, for example after a reboot.

- Put the tunnel's token in `.env` as `CLOUDFLARE_TUNNEL_TOKEN` (Cloudflare dashboard: Zero Trust,
  Networks, Tunnels, your tunnel). `make tunnel` refuses to start without it.
- On the tunnel, add the public hostname `kanta.estillore.dev` with service `HTTP` and URL
  `app:8080` (the app's name inside docker compose).
- The image is distroless and runs as nonroot. It mounts `data/` read-only, except `data/media`,
  where the admin panel saves uploads and edits; imports run on the host (`make import`, `make reimport`).
- Another address: set `KANTA_PUBLIC_URL` (the full URL) and `KANTA_PUBLIC_HOST` (the hostname
  alone, allowed to open WebSockets) in `.env`.

`make serve` runs the server on this computer instead, without Docker or the tunnel, with the
settings from `.env`; phones then join over the LAN.

MySQL and Redis listen on 127.0.0.1 only, because guests' phones share the network.

For frontend work, run `npm run dev` (Vite on :5173, proxying `/api` to :8080) next to
`make serve`.

### Things browsers insist on

- **Open the player at `http://localhost:8080`** on the computer itself (or over https). Browsers only
  allow the audio worklet on secure pages, and localhost counts as secure.
- With `make serve`, phones join over plain http on the LAN. That works for everything except the
  in-app camera scanner, which needs https; the phone's own camera app scans the QR code fine. The
  QR code uses this computer's LAN address automatically, or `KANTA_PUBLIC_URL` when set.

## Import the dataset

The dataset is a single 153.7 GB `.tar.gz`. The importer keeps only MIDIs with timed lyrics (lyric
`FF 05` or KAR text `FF 01` events), plus the dataset's metadata files: a few GB end up in
`KANTA_MEDIA_DIR`.

```sh
make download   # fetches the archive and the freemidis.net songs; skips what's complete
make import     # imports both once, logging to import.log; skips what's imported
```

Each source also has its own targets: `make download-galaxy` / `make import-galaxy` for the
dataset, `make download-freemidis` / `make import-freemidis` for freemidis.net (see below).

- `make download` writes to a `.part` file and renames it only when complete, so an interrupted
  download is never mistaken for a finished one: run it again and it resumes.
- `make import` downloads first if needed, and writes `import.done` only when the import succeeds.
  Delete `import.done` to import again; re-importing updates songs, it never duplicates them.
- Both keep a Mac awake while they run. Set `DATASET_ARCHIVE` or `IMPORT_DONE` in `.env` to use other paths.
- Once imported, the archive can be deleted (`rm data/dataset/*.tar.gz`); `make import` keeps
  skipping as long as `import.done` exists.

### Re-import without the downloads

Every imported song keeps its MIDI in `KANTA_MEDIA_DIR/midi`, and the title lists are saved in
`KANTA_MEDIA_DIR/meta`, so the archive and `data/freemidis/` can be deleted after importing.

```sh
make reimport   # rebuilds every song, its lyrics and its title from the media folder
```

Use it after a change to the importer (to re-read the lyrics), or on another machine: copy
`data/media/` and `data/soundfont.sf2`, then `make dev-deps reimport run`. It works on an empty
database and never downloads anything. Songs the first import skipped aren't in the media folder,
so only a fresh `make import` can pick those up.

### A karaoke-only copy from a faster connection

`scripts/karaoke-subset.py` (Python 3, standard library only) downloads the archive and writes a
copy with the same file name that keeps only the karaoke MIDIs, the metadata lists and the licence
files: a few GB instead of 153.7 GB. Whoever has the fast connection runs:

```sh
python3 karaoke-subset.py            # resumable; --stream skips saving the full archive
```

and sends back `karaoke/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz`. Put it in `data/dataset/`, and
`make import` imports it (`make download` sees the file and skips).

### Songs from freemidis.net

`kanta freemidis PAGE` downloads every song of a freemidis.net page, such as
`https://freemidis.net/Pilipino_Music/`, into `data/freemidis/PAGE/`. The make targets download
and import the pages listed in `FREEMIDIS_PAGES` (default `Pilipino_Music`); to add more, list
them in `.env`, separated by spaces, using the name from the page's address:

```sh
FREEMIDIS_PAGES=Pilipino_Music Abba
```

- The site answers "too many requests" after a few dozen quick downloads and blocks for several
  minutes, so the downloader waits 3 s before each request and backs off up to 10 minutes when
  blocked. Expect roughly 15 to 30 minutes for a page of 200 songs.
- A rerun skips songs already downloaded. `download.done` and `import.done` in the page's folder
  mark a finished download and import; a page downloaded again is imported again.
- The MIDIs carry no titles, so the downloader writes `kanta_songs_freemidis_PAGE.jsonl` with each
  song's title and artist (from its file name) and the page name as genre; the importer applies it.
- The files are for your own use: many are commercial sequences, so don't redistribute them.

Without keeping the archive on disk at all:

```sh
curl -L <archive URL> | ./bin/kanta ingest
./bin/kanta ingest -dir /path/to/extracted/Galaxy-MIDI-Dataset   # or from an extracted copy
./bin/kanta ingest -metadata-only                                # re-apply titles and artists only
```

The dataset doesn't document the fields of its JSONL metadata files. The importer matches rows by any
MD5 or file-path field and reads common title, artist and genre field names. Its log reports how many
rows matched; if a file matches none, adjust the field names in `internal/ingest/metadata.go`.

## Admin panel

Set `KANTA_ADMIN_PASSWORD` in `.env` and restart Kanta, then open `/admin` (for example
https://kanta.estillore.dev/admin). Without the password the panel is off. There you can:

- **Add songs:** pick or drop `.mid`, `.midi` or `.kar` files. Each one needs timed lyrics, like the
  importer requires. A file without a title of its own is named after the file
  (`2nd_Floor_-_Nina.mid` becomes "2nd Floor - Nina").
- **Edit** a song's title, artist and genre, or **delete** it with its files.

Edits, deletions and file-name titles are also written to
`data/media/meta/kanta_admin_edits.jsonl`. Imports replay that file last, so `make reimport` on
another machine keeps them, and a full `make import` doesn't bring deleted songs back. Uploaded files
are in `data/media/midi` like every other song, so copying `data/media` takes them along.

The sign-in lasts 7 days. Changing the password signs everyone out. The site is public, so use a long
password: wrong guesses are slowed to about one a second, but nothing else stops them.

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
| `KANTA_ADMIN_PASSWORD` | (off) | Turns on the admin panel at `/admin` |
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
