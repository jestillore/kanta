#!/usr/bin/env python3
"""Make a karaoke-only copy of the Galaxy MIDI Dataset archive.

The full archive is 153.7 GB (330 GB of 19.9 million files once extracted).
This script downloads it, reads it as a stream (nothing is extracted to disk),
and writes a new archive with the same file name that keeps only:

  - MIDI files with timed lyrics: at least 8 lyric events (FF 05) or 8 text
    events (FF 01, how .kar files carry lyrics), up to 4 MB each
  - the dataset's karaoke, lyrics and genre metadata (.jsonl)
  - its licence, attribution and README files

Everything keeps its original path inside the archive, so Kanta's importer
reads the copy exactly like the original.

Needs Python 3.8+ and nothing else. Usage:

  python3 karaoke-subset.py              # download (resumable), then filter
  python3 karaoke-subset.py --stream     # filter while downloading; no 154 GB
                                         # copy on disk, but a dropped connection
                                         # means starting over
  python3 karaoke-subset.py --input FILE # filter an archive already on disk

Output: karaoke/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz
Each step is skipped when its file is already complete, so rerunning the
script after an interruption continues where it stopped.

The dataset is licensed CC BY-NC-SA 4.0: non-commercial use, with attribution,
and copies must keep the same licence. The licence files stay in the copy.
"""

import argparse
import io
import os
import sys
import tarfile
import time
import urllib.request

URL = (
    "https://huggingface.co/datasets/projectlosangeles/Galaxy-MIDI-Dataset"
    "/resolve/main/Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz"
)
NAME = "Galaxy-MIDI-Dataset-CC-BY-NC-SA.tar.gz"

MIDI_EXTENSIONS = (".mid", ".midi", ".kar")
MAX_MIDI_BYTES = 4 << 20  # the importer skips bigger files too
MIN_EVENTS = 8  # the importer's own threshold
METADATA = ("karaoke_midis_data", "lyrics_midis", "genres_data")
KEEP_ALWAYS = ("license", "licence", "attribution", "readme")

LYRIC = b"\xff\x05"
TEXT = b"\xff\x01"


def human(n):
    for unit in ("B", "KB", "MB", "GB", "TB"):
        if n < 1024 or unit == "TB":
            return f"{n:.1f} {unit}"
        n /= 1024


def has_lyrics(data):
    """True when a MIDI file carries timed lyrics.

    MIDI data bytes are always below 0x80, so 0xFF only starts a meta event:
    counting FF 05 / FF 01 pairs counts lyric and text events, at C speed.
    """
    return data.count(LYRIC) >= MIN_EVENTS or data.count(TEXT) >= MIN_EVENTS


def keep_other(base):
    lower = base.lower()
    if lower.endswith((".jsonl", ".json")) and any(m in lower for m in METADATA):
        return True
    return any(lower.startswith(k) for k in KEEP_ALWAYS)


def download(url, dest):
    """Downloads url to dest, resuming a partial dest.part. Skips a complete dest."""
    if os.path.exists(dest):
        print(f"Already downloaded: {dest}")
        return
    part = dest + ".part"
    os.makedirs(os.path.dirname(dest) or ".", exist_ok=True)
    for attempt in range(1, 31):
        have = os.path.getsize(part) if os.path.exists(part) else 0
        req = urllib.request.Request(url, headers={"Range": f"bytes={have}-"} if have else {})
        try:
            with urllib.request.urlopen(req, timeout=60) as resp:
                if have and resp.status != 206:
                    # The server ignored the range: start over rather than corrupt the file.
                    have = 0
                total = have + int(resp.headers.get("Content-Length", 0))
                if have:
                    print(f"Resuming at {human(have)} of {human(total)}")
                mode = "ab" if have else "wb"
                with open(part, mode) as f:
                    done, start, last = have, time.time(), 0.0
                    while True:
                        chunk = resp.read(1 << 20)
                        if not chunk:
                            break
                        f.write(chunk)
                        done += len(chunk)
                        now = time.time()
                        if now - last >= 10:
                            last = now
                            rate = (done - have) / max(now - start, 1e-9)
                            eta = (total - done) / rate if rate and total else 0
                            print(f"  {human(done)} of {human(total)} ({done / total:.1%}), "
                                  f"{human(rate)}/s, about {eta / 60:.0f} min left", flush=True)
            if total and os.path.getsize(part) < total:
                raise IOError("connection closed early")
            os.replace(part, dest)
            print(f"Downloaded: {dest}")
            return
        except urllib.error.HTTPError as e:
            if e.code == 416:  # range past the end: the .part is already complete
                os.replace(part, dest)
                print(f"Downloaded: {dest}")
                return
            if 400 <= e.code < 500:
                sys.exit(f"Download failed: {e}")
            print(f"Download interrupted ({e}); retrying in 10 s (attempt {attempt})", flush=True)
        except (OSError, IOError) as e:
            print(f"Download interrupted ({e}); retrying in 10 s (attempt {attempt})", flush=True)
        time.sleep(10)
    sys.exit("Download kept failing; run the script again to resume.")


class CountingReader(io.RawIOBase):
    """Counts bytes read, for progress."""

    def __init__(self, raw):
        self.raw = raw
        self.count = 0

    def readable(self):
        return True

    def readinto(self, b):
        n = self.raw.readinto(b)
        self.count += n or 0
        return n


def filter_archive(source, total, dest):
    """Copies karaoke members of the .tar.gz stream source into dest."""
    part = dest + ".part"
    os.makedirs(os.path.dirname(dest) or ".", exist_ok=True)
    counter = CountingReader(source)
    stats = {"files": 0, "midi": 0, "kept_midi": 0, "kept_other": 0, "bytes_kept": 0}
    start, last = time.time(), 0.0
    with open(part, "wb") as out_file, \
            tarfile.open(fileobj=out_file, mode="w|gz") as out, \
            tarfile.open(fileobj=io.BufferedReader(counter, 1 << 20), mode="r|gz") as tar:
        for member in tar:
            if not member.isfile():
                continue
            stats["files"] += 1
            base = os.path.basename(member.name)
            lower = base.lower()
            keep = False
            data = None
            if base.startswith("._"):
                pass  # macOS metadata, not a song
            elif lower.endswith(MIDI_EXTENSIONS):
                stats["midi"] += 1
                if member.size <= MAX_MIDI_BYTES:
                    data = tar.extractfile(member).read()
                    keep = has_lyrics(data)
                    stats["kept_midi"] += keep
            elif keep_other(base):
                data = tar.extractfile(member).read()
                keep = True
                stats["kept_other"] += 1
            if keep:
                out.addfile(member, io.BytesIO(data))
                stats["bytes_kept"] += len(data)

            now = time.time()
            if now - last >= 10:
                last = now
                pct = f" ({counter.count / total:.1%} of the archive)" if total else ""
                print(f"  read {human(counter.count)}{pct}: {stats['files']:,} files, "
                      f"kept {stats['kept_midi']:,} karaoke MIDIs, "
                      f"{(now - start) / 60:.0f} min so far", flush=True)
    os.replace(part, dest)
    print(f"\nDone in {(time.time() - start) / 60:.0f} min: kept {stats['kept_midi']:,} of "
          f"{stats['midi']:,} MIDIs and {stats['kept_other']} metadata/licence files "
          f"({human(stats['bytes_kept'])} before compression).")
    print(f"Karaoke archive: {dest} ({human(os.path.getsize(dest))})")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--url", default=URL, help="where to download the dataset archive")
    parser.add_argument("--input", help="filter this archive instead of downloading")
    parser.add_argument("--stream", action="store_true", help="filter while downloading, without saving the full archive")
    parser.add_argument("--download-dir", default="download", help="where the full archive is saved (default: download)")
    parser.add_argument("--output-dir", default="karaoke", help="where the karaoke archive goes (default: karaoke)")
    args = parser.parse_args()

    dest = os.path.join(args.output_dir, NAME)
    if os.path.exists(dest):
        print(f"Karaoke archive already exists: {dest}")
        return

    if args.stream:
        print(f"Streaming {args.url}")
        with urllib.request.urlopen(args.url, timeout=60) as resp:
            filter_archive(resp, int(resp.headers.get("Content-Length", 0)), dest)
        return

    src = args.input or os.path.join(args.download_dir, NAME)
    if not args.input:
        download(args.url, src)
    print(f"Filtering {src}")
    with open(src, "rb", buffering=0) as f:
        filter_archive(f, os.path.getsize(src), dest)
    if not args.input:
        print(f"The full archive can now be deleted: {src}")


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit("\nStopped. Run the script again to continue.")
