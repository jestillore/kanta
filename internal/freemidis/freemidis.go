// Package freemidis downloads the karaoke MIDIs of one page of freemidis.net,
// such as https://freemidis.net/Pilipino_Music/, into a folder the importer
// reads with `kanta ingest -dir`.
//
// Each song is served as a zip (named .rar) holding one MIDI, and the MIDIs
// carry no title of their own. So the downloader also writes a metadata file
// with each song's title, artist and genre, taken from the file name.
//
// The site answers 429 after a few dozen quick requests and doesn't say for
// how long, so downloads are paced and a 429 is retried with a growing wait.
// A rerun skips the songs already downloaded.
package freemidis

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// DefaultBaseURL is the site's address.
	DefaultBaseURL = "https://freemidis.net"
	// maxDownload is far above any song (they are well under 1 MB).
	maxDownload = 8 << 20
	// maxPage bounds an HTML page.
	maxPage = 4 << 20
)

// MetadataPrefix starts the name of the metadata file the importer applies.
const MetadataPrefix = "kanta_songs"

var (
	// ErrPermanent marks a song that will never download (gone, or a format
	// the importer can't read). The run goes on and doesn't retry it.
	ErrPermanent = errors.New("song can't be downloaded")

	pageName     = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)
	downloadLink = regexp.MustCompile(`href=['"](/midi/[^'"]+)['"]`)
)

// Song is one entry of a page's song list.
type Song struct {
	Slug  string // e.g. 2nd_Floor_-_Nina
	Label string // e.g. 2ND FLOOR - NINA
}

// Row is one line of the metadata file. MD5 is the MIDI's content hash,
// which is how the importer identifies songs that aren't named by their hash.
type Row struct {
	MD5    string `json:"md5"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Genre  string `json:"genre,omitempty"`
	Slug   string `json:"slug"`
	File   string `json:"file"`
	Source string `json:"source"`
}

// Stats counts what a run did.
type Stats struct {
	Listed     int
	Downloaded int
	Skipped    int // already downloaded
	Failed     int // permanent failures
}

// Downloader fetches songs from freemidis.net.
type Downloader struct {
	BaseURL   string
	Client    *http.Client
	UserAgent string
	// Delay is the pause before every request.
	Delay time.Duration
	// Backoff is the first wait after a 429; it doubles up to MaxBackoff.
	Backoff    time.Duration
	MaxBackoff time.Duration
	// Retries is how many times one request is retried after a 429, a 5xx or
	// a network error.
	Retries int
	// Sleep waits; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

// New returns a downloader with polite defaults.
func New() *Downloader {
	return &Downloader{
		BaseURL:    DefaultBaseURL,
		Client:     &http.Client{Timeout: time.Minute},
		UserAgent:  "Mozilla/5.0 (compatible; kanta-karaoke)",
		Delay:      3 * time.Second,
		Backoff:    time.Minute,
		MaxBackoff: 10 * time.Minute,
		Retries:    8,
		Sleep:      sleep,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run downloads every song of the page into dir/page and returns what it
// did. Songs that fail for good are logged and counted; any other failure
// stops the run with an error, and a rerun picks up where it stopped.
func (d *Downloader) Run(ctx context.Context, page, dir string) (Stats, error) {
	var st Stats
	if !pageName.MatchString(page) {
		return st, fmt.Errorf("page %q: use the name from the address, such as Pilipino_Music", page)
	}
	out := filepath.Join(dir, page)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return st, err
	}
	metaPath := filepath.Join(out, MetadataPrefix+"_freemidis_"+page+".jsonl")
	have, err := readDone(metaPath, out)
	if err != nil {
		return st, err
	}

	songs, err := d.List(ctx, page)
	if err != nil {
		return st, err
	}
	st.Listed = len(songs)
	if len(songs) == 0 {
		return st, fmt.Errorf("no songs found on %s/%s/: is the page name right?", d.BaseURL, page)
	}
	log.Info().Str("page", page).Int("songs", len(songs)).Int("already_downloaded", len(have)).Msg("downloading")

	meta, err := os.OpenFile(metaPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return st, err
	}
	defer meta.Close()

	genre := strings.ReplaceAll(page, "_", " ")
	for i, s := range songs {
		if have[s.Slug] {
			st.Skipped++
			continue
		}
		row, err := d.song(ctx, page, s, out)
		if errors.Is(err, ErrPermanent) {
			st.Failed++
			log.Warn().Err(err).Str("song", s.Slug).Msg("skipped")
			continue
		}
		if err != nil {
			return st, fmt.Errorf("%s: %w", s.Slug, err)
		}
		row.Genre = genre
		line, err := json.Marshal(row)
		if err != nil {
			return st, err
		}
		if _, err := meta.Write(append(line, '\n')); err != nil {
			return st, err
		}
		st.Downloaded++
		log.Info().Str("song", row.Title).Str("artist", row.Artist).
			Str("progress", fmt.Sprintf("%d/%d", i+1, len(songs))).Msg("downloaded")
	}
	return st, meta.Close()
}

// readDone returns the slugs already downloaded, from the metadata file of an
// earlier run. A row whose MIDI is missing doesn't count, so it's fetched again.
func readDone(metaPath, out string) (map[string]bool, error) {
	have := map[string]bool{}
	f, err := os.Open(metaPath)
	if errors.Is(err, os.ErrNotExist) {
		return have, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r Row
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.Slug == "" || r.File == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(out, r.File)); err == nil {
			have[r.Slug] = true
		}
	}
	return have, sc.Err()
}

// List returns the songs on a page, in the page's order.
func (d *Downloader) List(ctx context.Context, page string) ([]Song, error) {
	body, err := d.get(ctx, d.BaseURL+"/"+page+"/", "")
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`href=['"]/` + regexp.QuoteMeta(page) + `/([^'"/]+)/['"][^>]*>([^<]*)</a>`)
	var songs []Song
	seen := map[string]bool{}
	for _, m := range re.FindAllSubmatch(body, -1) {
		slug, err := url.PathUnescape(string(m[1]))
		if err != nil || seen[slug] {
			continue
		}
		seen[slug] = true
		songs = append(songs, Song{Slug: slug, Label: strings.TrimSpace(html.UnescapeString(string(m[2])))})
	}
	return songs, nil
}

// song downloads one song the way a visitor does: open its page, then follow
// its download link.
func (d *Downloader) song(ctx context.Context, page string, s Song, out string) (Row, error) {
	songURL := d.BaseURL + "/" + page + "/" + url.PathEscape(s.Slug) + "/"
	body, err := d.get(ctx, songURL, d.BaseURL+"/"+page+"/")
	if err != nil {
		return Row{}, err
	}
	m := downloadLink.FindSubmatch(body)
	if m == nil {
		return Row{}, fmt.Errorf("%w: no download link on its page", ErrPermanent)
	}
	fileURL := d.BaseURL + html.UnescapeString(string(m[1]))
	data, err := d.get(ctx, fileURL, songURL)
	if err != nil {
		return Row{}, err
	}
	name, mid, err := Unpack(data)
	if err != nil {
		return Row{}, err
	}

	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if stem == "" || stem == "." {
		stem = strings.ReplaceAll(s.Slug, "_", " ")
	}
	title, artist := SplitName(stem)
	file := s.Slug + strings.ToLower(path.Ext(name))
	if err := writeFile(filepath.Join(out, file), mid); err != nil {
		return Row{}, err
	}
	sum := md5.Sum(mid)
	return Row{
		MD5:    hex.EncodeToString(sum[:]),
		Title:  title,
		Artist: artist,
		Slug:   s.Slug,
		File:   file,
		Source: songURL,
	}, nil
}

// Unpack returns the MIDI inside a downloaded file: a zip holding one MIDI,
// or a bare MIDI. The name is the MIDI's name inside the zip.
func Unpack(data []byte) (string, []byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte("MThd")):
		return "song.mid", data, nil
	case bytes.HasPrefix(data, []byte("Rar!")):
		return "", nil, fmt.Errorf("%w: a real RAR archive, which isn't supported", ErrPermanent)
	case !bytes.HasPrefix(data, []byte("PK")):
		return "", nil, fmt.Errorf("%w: not a zip or a MIDI", ErrPermanent)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, fmt.Errorf("%w: broken zip: %v", ErrPermanent, err)
	}
	for _, f := range z.File {
		switch strings.ToLower(path.Ext(f.Name)) {
		case ".mid", ".midi", ".kar":
		default:
			continue
		}
		if f.UncompressedSize64 > maxDownload {
			return "", nil, fmt.Errorf("%w: MIDI too big", ErrPermanent)
		}
		rc, err := f.Open()
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", ErrPermanent, err)
		}
		mid, err := io.ReadAll(io.LimitReader(rc, maxDownload+1))
		rc.Close()
		if err != nil || len(mid) > maxDownload {
			return "", nil, fmt.Errorf("%w: unreadable MIDI in zip", ErrPermanent)
		}
		return f.Name, mid, nil
	}
	return "", nil, fmt.Errorf("%w: no MIDI in the zip", ErrPermanent)
}

// SplitName turns a file name like "Ang Iyong Pag - Ibig - Jj Ramos" into a
// title and an artist. The site writes every hyphen as " - ", so the last
// part is the artist and the hyphens before it belong to the title
// ("Pag-Ibig"). A one- or two-letter last part is the end of a hyphenated
// name ("Jay - R" is Jay-R), not an artist of its own.
func SplitName(stem string) (title, artist string) {
	parts := strings.Split(strings.Join(strings.Fields(stem), " "), " - ")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) == 1 {
		return parts[0], ""
	}
	last := len(parts) - 1
	start := last
	for start > 1 && len([]rune(parts[start])) <= 2 {
		start--
	}
	return strings.Join(parts[:start], "-"), strings.Join(parts[start:], "-")
}

// get fetches a URL, retrying 429s, 5xx and network errors with a growing
// wait. 404 and 410 are permanent.
func (d *Downloader) get(ctx context.Context, u, referer string) ([]byte, error) {
	wait := d.Backoff
	for attempt := 0; ; attempt++ {
		if err := d.Sleep(ctx, d.Delay); err != nil {
			return nil, err
		}
		body, retry, err := d.try(ctx, u, referer)
		if err == nil || !retry {
			return body, err
		}
		if attempt >= d.Retries {
			return nil, fmt.Errorf("giving up after %d tries: %w", attempt+1, err)
		}
		log.Warn().Err(err).Dur("wait", wait).Msg("server busy, waiting before trying again")
		if err := d.Sleep(ctx, wait); err != nil {
			return nil, err
		}
		wait = min(wait*2, d.MaxBackoff)
	}
}

func (d *Downloader) try(ctx context.Context, u, referer string) (body []byte, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", d.UserAgent)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	// Without the referer, the site redirects downloads to its home page;
	// following that would save HTML as a song.
	client := *d.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, true, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, true, fmt.Errorf("%s answered %s", u, resp.Status)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, false, fmt.Errorf("%w: %s answered %s", ErrPermanent, u, resp.Status)
	default:
		return nil, false, fmt.Errorf("%s answered %s", u, resp.Status)
	}
	limit := int64(maxPage)
	if strings.Contains(u, "/midi/") {
		limit = maxDownload
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, true, err
	}
	if int64(len(body)) > limit {
		return nil, false, fmt.Errorf("%w: %s is too big", ErrPermanent, u)
	}
	return body, false, nil
}

func writeFile(p string, data []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
