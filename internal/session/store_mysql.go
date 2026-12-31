package session

import (
	"context"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MySQLStore keeps sessions and queues in MySQL. Changes lock the session row
// (SELECT ... FOR UPDATE), so replicas never interleave changes to one queue.
type MySQLStore struct {
	db *gorm.DB
}

// NewMySQLStore wraps a gorm connection.
func NewMySQLStore(db *gorm.DB) *MySQLStore {
	return &MySQLStore{db: db}
}

// Migrate creates or updates the session tables.
func (s *MySQLStore) Migrate(ctx context.Context) error {
	return s.db.WithContext(ctx).AutoMigrate(&Session{}, &Entry{})
}

// Create implements Store.
func (s *MySQLStore) Create(ctx context.Context, sess Session) (Session, error) {
	err := s.db.WithContext(ctx).Create(&sess).Error
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) && myErr.Number == 1062 { // duplicate key
		return Session{}, ErrCodeTaken
	}
	return sess, err
}

func load(tx *gorm.DB, code string, lock bool) (*Data, error) {
	q := tx
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var sess Session
	if err := q.Where("code = ?", code).First(&sess).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	d := &Data{Session: sess}
	err := tx.Where("session_id = ? AND status IN ?", sess.ID, []string{StatusQueued, StatusPlaying}).
		Find(&d.Entries).Error
	if err != nil {
		return nil, err
	}
	sortEntries(d.Entries)
	return d, nil
}

// Load implements Store.
func (s *MySQLStore) Load(ctx context.Context, code string) (*Data, error) {
	return load(s.db.WithContext(ctx), code, false)
}

// Update implements Store.
func (s *MySQLStore) Update(ctx context.Context, code string, fn func(*Data) error) (*Data, error) {
	var out *Data
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		d, err := load(tx, code, true)
		if err != nil {
			return err
		}
		if err := fn(d); err != nil {
			return err
		}

		d.Session.Version++
		if err := tx.Model(&d.Session).Updates(map[string]any{
			"version":    d.Session.Version,
			"paused":     d.Session.Paused,
			"updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}
		if len(d.removed) > 0 {
			if err := tx.Where("session_id = ? AND id IN ?", d.Session.ID, d.removed).Delete(&Entry{}).Error; err != nil {
				return err
			}
		}
		for i := range d.Entries {
			e := &d.Entries[i]
			e.Position = int64(i)
			e.SessionID = d.Session.ID
			if e.ID == 0 {
				if err := tx.Create(e).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Model(e).Updates(map[string]any{
				"status":   e.Status,
				"position": e.Position,
			}).Error; err != nil {
				return err
			}
		}
		d.removed = nil
		out = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteIdle implements Store.
func (s *MySQLStore) DeleteIdle(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		idle := tx.Model(&Session{}).Select("id").Where("updated_at < ?", before)
		if err := tx.Where("session_id IN (?)", idle).Delete(&Entry{}).Error; err != nil {
			return err
		}
		res := tx.Where("updated_at < ?", before).Delete(&Session{})
		n = res.RowsAffected
		return res.Error
	})
	return n, err
}
