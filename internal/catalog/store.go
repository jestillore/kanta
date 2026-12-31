package catalog

import (
	"context"
	"strings"
	"unicode"
)

// Store keeps song metadata.
type Store interface {
	// Search finds songs whose title or artist match every term of q. An empty
	// q lists songs by title.
	Search(ctx context.Context, q string, limit, offset int) ([]Song, error)
	// ByIDs returns the songs that exist among ids.
	ByIDs(ctx context.Context, ids []uint64) (map[uint64]Song, error)
	// ByHashes returns the songs that exist among hashes, by hash.
	ByHashes(ctx context.Context, hashes []string) (map[string]Song, error)
	// Upsert inserts songs, updating metadata of songs whose hash already exists.
	Upsert(ctx context.Context, songs []Song) error
	// UpdateMetadata sets title, artist and genre of the song with this hash.
	// Empty values leave the field unchanged. It reports whether the song exists.
	UpdateMetadata(ctx context.Context, hash, title, artist, genre string) (bool, error)
	// SetMetadata sets title, artist and genre of the song with this hash
	// exactly as given, empty values included. It reports whether the song exists.
	SetMetadata(ctx context.Context, hash, title, artist, genre string) (bool, error)
	// Delete removes the song with this hash. It reports whether it existed.
	Delete(ctx context.Context, hash string) (bool, error)
	// Count returns the number of songs.
	Count(ctx context.Context) (int64, error)
}

// searchTerms splits a query into lower-case words, dropping anything that
// isn't a letter or digit so user input can't inject search operators.
func searchTerms(q string) []string {
	fields := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	out := fields[:0]
	for _, f := range fields {
		f = strings.Trim(f, "'")
		if f != "" {
			out = append(out, f)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}
