package catalog

import (
	"context"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MySQLStore keeps songs in MySQL and searches them with a FULLTEXT index on
// title and artist. For short words and words like "the" to be searchable,
// run MySQL with innodb_ft_min_token_size=2 and innodb_ft_enable_stopword=OFF
// (see docker-compose.yml) before the index is created.
type MySQLStore struct {
	db *gorm.DB
}

// NewMySQLStore wraps a gorm connection.
func NewMySQLStore(db *gorm.DB) *MySQLStore {
	return &MySQLStore{db: db}
}

// Migrate creates or updates the songs table.
func (s *MySQLStore) Migrate(ctx context.Context) error {
	return s.db.WithContext(ctx).AutoMigrate(&Song{})
}

// Search implements Store. Every term must match, as a word prefix.
func (s *MySQLStore) Search(ctx context.Context, q string, limit, offset int) ([]Song, error) {
	terms := searchTerms(q)
	var songs []Song
	db := s.db.WithContext(ctx).Limit(limit).Offset(offset)
	if len(terms) == 0 {
		err := db.Order("title, id").Find(&songs).Error
		return songs, err
	}

	// Terms only contain letters, digits and apostrophes (see searchTerms), so
	// they can't carry boolean-mode operators. The expression is still bound
	// as a parameter.
	parts := make([]string, len(terms))
	for i, t := range terms {
		parts[i] = "+" + t + "*"
	}
	expr := strings.Join(parts, " ")
	err := db.
		Where("MATCH(title, artist) AGAINST (? IN BOOLEAN MODE)", expr).
		Order(clause.Expr{SQL: "MATCH(title, artist) AGAINST (? IN BOOLEAN MODE) DESC, title, id", Vars: []any{expr}}).
		Find(&songs).Error
	return songs, err
}

// ByIDs implements Store.
func (s *MySQLStore) ByIDs(ctx context.Context, ids []uint64) (map[uint64]Song, error) {
	out := make(map[uint64]Song, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var songs []Song
	if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&songs).Error; err != nil {
		return nil, err
	}
	for _, song := range songs {
		out[song.ID] = song
	}
	return out, nil
}

// ByHashes implements Store. Callers pass at most a few thousand hashes.
func (s *MySQLStore) ByHashes(ctx context.Context, hashes []string) (map[string]Song, error) {
	out := make(map[string]Song, len(hashes))
	if len(hashes) == 0 {
		return out, nil
	}
	var songs []Song
	if err := s.db.WithContext(ctx).Where("hash IN ?", hashes).Find(&songs).Error; err != nil {
		return nil, err
	}
	for _, song := range songs {
		out[song.Hash] = song
	}
	return out, nil
}

// Upsert implements Store.
func (s *MySQLStore) Upsert(ctx context.Context, songs []Song) error {
	if len(songs) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "hash"}},
		DoUpdates: clause.AssignmentColumns([]string{"title", "artist", "genre", "duration_ms", "lyrics_source", "lyric_lines"}),
	}).CreateInBatches(songs, 500).Error
}

// UpdateMetadata implements Store.
func (s *MySQLStore) UpdateMetadata(ctx context.Context, hash, title, artist, genre string) (bool, error) {
	updates := map[string]any{}
	if title != "" {
		updates["title"] = title
	}
	if artist != "" {
		updates["artist"] = artist
	}
	if genre != "" {
		updates["genre"] = genre
	}
	if len(updates) > 0 {
		res := s.db.WithContext(ctx).Model(&Song{}).Where("hash = ?", hash).Updates(updates)
		if res.Error != nil {
			return false, res.Error
		}
		if res.RowsAffected > 0 {
			return true, nil
		}
	}
	// MySQL reports 0 affected rows when the values didn't change, so check.
	var n int64
	err := s.db.WithContext(ctx).Model(&Song{}).Where("hash = ?", hash).Count(&n).Error
	return n > 0, err
}

// SetMetadata implements Store.
func (s *MySQLStore) SetMetadata(ctx context.Context, hash, title, artist, genre string) (bool, error) {
	res := s.db.WithContext(ctx).Model(&Song{}).Where("hash = ?", hash).
		Updates(map[string]any{"title": title, "artist": artist, "genre": genre})
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected > 0 {
		return true, nil
	}
	// MySQL reports 0 affected rows when the values didn't change, so check.
	var n int64
	err := s.db.WithContext(ctx).Model(&Song{}).Where("hash = ?", hash).Count(&n).Error
	return n > 0, err
}

// Delete implements Store.
func (s *MySQLStore) Delete(ctx context.Context, hash string) (bool, error) {
	res := s.db.WithContext(ctx).Where("hash = ?", hash).Delete(&Song{})
	return res.RowsAffected > 0, res.Error
}

// Count implements Store.
func (s *MySQLStore) Count(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Song{}).Count(&n).Error
	return n, err
}
