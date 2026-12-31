package catalog

import (
	"context"
	"strings"
	"testing"

	"kanta/internal/testdb"
)

func TestMySQLStoreSearch(t *testing.T) {
	ctx := context.Background()
	s := NewMySQLStore(testdb.Open(t))
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(ctx, []Song{
		{Hash: "h1", Title: "Bohemian Rhapsody", Artist: "Queen"},
		{Hash: "h2", Title: "Dancing Queen", Artist: "ABBA"},
		{Hash: "h3", Title: "Hey Jude", Artist: "The Beatles"},
		{Hash: "h4", Title: "Don't Stop Me Now", Artist: "Queen"},
		{Hash: "h5", Title: "Café del Mar", Artist: "Energy 52"},
	}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		q    string
		want []string
	}{
		{"jude", []string{"Hey Jude"}},
		{"que", []string{"Bohemian Rhapsody", "Dancing Queen", "Don't Stop Me Now"}}, // prefix match
		{"queen dancing", []string{"Dancing Queen"}},
		{"the beatles", []string{"Hey Jude"}},
		{"don't stop", []string{"Don't Stop Me Now"}},
		{"cafe", []string{"Café del Mar"}}, // accent-insensitive collation
		// Search operators are stripped: "-abba" is an ordinary required word.
		{`+"queen" -abba (`, []string{"Dancing Queen"}},
		{"zzz", nil},
	}
	for _, tt := range tests {
		songs, err := s.Search(ctx, tt.q, 10, 0)
		if err != nil {
			t.Fatalf("search %q: %v", tt.q, err)
		}
		var got []string
		for _, song := range songs {
			got = append(got, song.Title)
		}
		if !sameSet(got, tt.want) {
			t.Errorf("search %q = %v, want %v", tt.q, got, tt.want)
		}
	}
}

func TestMySQLStoreUpsertAndMetadata(t *testing.T) {
	ctx := context.Background()
	s := NewMySQLStore(testdb.Open(t))
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(ctx, []Song{{Hash: "h1", Title: "Old", DurationMs: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(ctx, []Song{{Hash: "h1", Title: "New", DurationMs: 2}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Count(ctx); n != 1 {
		t.Fatalf("count = %d, want 1 after upserting the same hash", n)
	}

	ok, err := s.UpdateMetadata(ctx, "h1", "", "Artist", "pop")
	if err != nil || !ok {
		t.Fatalf("UpdateMetadata = %v, %v", ok, err)
	}
	// Unchanged values still report that the song exists.
	if ok, _ := s.UpdateMetadata(ctx, "h1", "", "Artist", "pop"); !ok {
		t.Error("UpdateMetadata with unchanged values reported a missing song")
	}
	if ok, _ := s.UpdateMetadata(ctx, "nope", "T", "", ""); ok {
		t.Error("UpdateMetadata reported an unknown hash as existing")
	}
	songs, _ := s.Search(ctx, "", 10, 0)
	if len(songs) != 1 || songs[0].Title != "New" || songs[0].Artist != "Artist" || songs[0].Genre != "pop" {
		t.Errorf("songs = %+v", songs)
	}

	byHash, err := s.ByHashes(ctx, []string{"h1", "nope"})
	if err != nil || len(byHash) != 1 || byHash["h1"].Title != "New" {
		t.Errorf("ByHashes = %+v, %v", byHash, err)
	}
	if none, err := s.ByHashes(ctx, nil); err != nil || len(none) != 0 {
		t.Errorf("ByHashes(nil) = %+v, %v", none, err)
	}
}

func TestMySQLStoreSetMetadataAndDelete(t *testing.T) {
	ctx := context.Background()
	s := NewMySQLStore(testdb.Open(t))
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(ctx, []Song{{Hash: "h1", Title: "Old", Artist: "Someone", Genre: "pop"}, {Hash: "h2", Title: "Other"}}); err != nil {
		t.Fatal(err)
	}

	// Unlike UpdateMetadata, empty values clear the field.
	if ok, err := s.SetMetadata(ctx, "h1", "New", "", ""); err != nil || !ok {
		t.Fatalf("SetMetadata = %v, %v", ok, err)
	}
	if ok, _ := s.SetMetadata(ctx, "h1", "New", "", ""); !ok {
		t.Error("SetMetadata with unchanged values reported a missing song")
	}
	if ok, _ := s.SetMetadata(ctx, "nope", "T", "", ""); ok {
		t.Error("SetMetadata reported an unknown hash as existing")
	}
	got, _ := s.ByHashes(ctx, []string{"h1"})
	if song := got["h1"]; song.Title != "New" || song.Artist != "" || song.Genre != "" {
		t.Errorf("song = %+v", song)
	}

	if ok, err := s.Delete(ctx, "h1"); err != nil || !ok {
		t.Fatalf("Delete = %v, %v", ok, err)
	}
	if ok, _ := s.Delete(ctx, "h1"); ok {
		t.Error("deleting twice reported the song as existing")
	}
	if n, _ := s.Count(ctx); n != 1 {
		t.Errorf("count = %d, want 1", n)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[strings.ToLower(s)]++
	}
	for _, s := range b {
		seen[strings.ToLower(s)]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// Browsing with an empty search sorts by title; that needs a plain index,
// not only the FULLTEXT one, or MySQL sorts the whole table per request.
func TestMySQLStoreBrowseUsesTitleIndex(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t)
	s := NewMySQLStore(db)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var n int64
	err := db.Raw(`SELECT COUNT(*) FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = 'songs' AND column_name = 'title' AND index_type = 'BTREE'`).Scan(&n).Error
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Error("songs.title has no BTREE index")
	}
}
