// Package state is the daemon's SQLite database: every bounce file it has
// seen, and the queue of bounces still on their way to the phone. A bounce
// is recorded in the same transaction that takes it off the watcher's
// hands, so a crash or failure at any later step leaves it queued, never
// dropped.
package state

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go: no cgo needed to build the daemon

	"bouncebox/internal/watch"
)

// Status is where a bounce is. Pending, Uploaded and Cataloged are queued;
// the rest are final.
type Status string

const (
	Baseline  Status = "baseline"  // in the folder before the first run; never uploaded
	Twin      Status = "twin"      // skipped in favor of a same-name twin
	Pending   Status = "pending"   // ready, not uploaded yet
	Uploaded  Status = "uploaded"  // the song is in S3 at S3Key, not in the catalog yet
	Cataloged Status = "cataloged" // in the local catalog; publishing or notifying is left
	Done      Status = "done"
	Gone      Status = "gone" // the file changed or vanished before it was uploaded
)

// Queued reports whether the bounce still has work left.
func (s Status) Queued() bool { return s == Pending || s == Uploaded || s == Cataloged }

const queued = "('pending', 'uploaded', 'cataloged')"

// Job is one bounce's row.
type Job struct {
	Key    watch.Key
	Status Status

	// S3Key is chosen and saved before the upload, so a retry overwrites
	// the same object instead of leaving an orphan.
	S3Key     string
	VersionID string
	Duration  float64
	Bytes     int64
	Uploaded  time.Time // the catalog's "added"; zero until uploaded

	Published bool // the catalog was published after this bounce was added
	Notified  bool

	Attempts  int       // failures in a row since the last restart or wake
	NextTry   time.Time // zero: due now
	LastError string
	Created   time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS bounces (
	key        TEXT PRIMARY KEY, -- path|size|mtime: a re-bounce is a new row
	path       TEXT NOT NULL,
	size       INTEGER NOT NULL,
	mtime      INTEGER NOT NULL, -- UnixNano
	status     TEXT NOT NULL,
	s3_key     TEXT NOT NULL DEFAULT '',
	version_id TEXT NOT NULL DEFAULT '',
	duration   REAL NOT NULL DEFAULT 0,
	bytes      INTEGER NOT NULL DEFAULT 0,
	uploaded   TEXT NOT NULL DEFAULT '',
	published  INTEGER NOT NULL DEFAULT 0,
	notified   INTEGER NOT NULL DEFAULT 0,
	attempts   INTEGER NOT NULL DEFAULT 0,
	next_try   TEXT NOT NULL DEFAULT '', -- '' sorts first: due now
	last_error TEXT NOT NULL DEFAULT '',
	created    TEXT NOT NULL,
	updated    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS bounces_queue ON bounces (status, next_try);
CREATE TABLE IF NOT EXISTS deletions ( -- replaced songs to delete from S3
	s3_key TEXT PRIMARY KEY,
	due    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS meta (name TEXT PRIMARY KEY, value TEXT NOT NULL);
PRAGMA user_version = 1;
`

// DB is the state database. It isn't safe for concurrent use; the daemon
// uses it from its one poll loop.
type DB struct {
	db       *sql.DB
	keys     map[watch.Key]bool // every row, so Has never touches the disk
	firstRun bool
	now      func() time.Time
}

// Open opens or creates the database at path.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// WAL lets `sqlite3 state.db` read while the daemon writes, and
	// busy_timeout makes a write wait out such a reader instead of failing.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &DB{db: db, keys: make(map[watch.Key]bool), now: time.Now}
	if err := s.init(); err != nil {
		db.Close()
		return nil, fmt.Errorf("state %s: %w", path, err)
	}
	return s, nil
}

func (s *DB) init() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 1 {
		return fmt.Errorf("schema version %d is newer than this build", version)
	}
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM meta WHERE name = 'baselined'").Scan(&n); err != nil {
		return err
	}
	s.firstRun = n == 0

	rows, err := s.db.Query("SELECT path, size, mtime FROM bounces")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k watch.Key
		if err := rows.Scan(&k.Path, &k.Size, &k.ModTime); err != nil {
			return err
		}
		s.keys[k] = true
	}
	return rows.Err()
}

func (s *DB) Close() error { return s.db.Close() }

// FirstRun reports whether the folder hasn't been baselined yet.
func (s *DB) FirstRun() bool { return s.firstRun }

// Has reports whether the watcher has already handled k.
func (s *DB) Has(k watch.Key) bool { return s.keys[k] }

// Baseline records files that were in the folder before the first run, so
// they're never uploaded. It's one transaction that also ends the first
// run, so an empty folder is remembered too.
func (s *DB) Baseline(keys []watch.Key) error {
	err := s.tx(func(tx *sql.Tx) error {
		for _, k := range keys {
			if err := s.insert(tx, k, Baseline); err != nil {
				return err
			}
		}
		_, err := tx.Exec("INSERT OR REPLACE INTO meta (name, value) VALUES ('baselined', ?)", fmtTime(s.now()))
		return err
	})
	if err != nil {
		return err
	}
	for _, k := range keys {
		s.keys[k] = true
	}
	s.firstRun = false
	return nil
}

// Release queues a ready bounce and records the twins skipped in its favor,
// in one transaction.
func (s *DB) Release(ready watch.Key, twins []watch.Key) error {
	err := s.tx(func(tx *sql.Tx) error {
		if err := s.insert(tx, ready, Pending); err != nil {
			return err
		}
		for _, k := range twins {
			if err := s.insert(tx, k, Twin); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.keys[ready] = true
	for _, k := range twins {
		s.keys[k] = true
	}
	return nil
}

func (s *DB) insert(tx *sql.Tx, k watch.Key, st Status) error {
	now := fmtTime(s.now())
	_, err := tx.Exec(`INSERT OR IGNORE INTO bounces (key, path, size, mtime, status, created, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, k.String(), k.Path, k.Size, k.ModTime, string(st), now, now)
	return err
}

func (s *DB) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

const jobColumns = `path, size, mtime, status, s3_key, version_id, duration, bytes, uploaded,
	published, notified, attempts, next_try, last_error, created`

// Due returns the queued bounces whose next try is at or before now,
// oldest first.
func (s *DB) Due(now time.Time) ([]Job, error) {
	return s.query("WHERE status IN "+queued+" AND next_try <= ? ORDER BY created, key", fmtTime(now))
}

// Queued returns every queued bounce, oldest first.
func (s *DB) Queued() ([]Job, error) {
	return s.query("WHERE status IN " + queued + " ORDER BY created, key")
}

// Get returns one bounce's row, or nil if there's none.
func (s *DB) Get(k watch.Key) (*Job, error) {
	jobs, err := s.query("WHERE key = ?", k.String())
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	return &jobs[0], nil
}

func (s *DB) query(where string, args ...any) ([]Job, error) {
	rows, err := s.db.Query("SELECT "+jobColumns+" FROM bounces "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var j Job
		var status, uploaded, nextTry, created string
		if err := rows.Scan(&j.Key.Path, &j.Key.Size, &j.Key.ModTime, &status, &j.S3Key, &j.VersionID,
			&j.Duration, &j.Bytes, &uploaded, &j.Published, &j.Notified, &j.Attempts, &nextTry,
			&j.LastError, &created); err != nil {
			return nil, err
		}
		j.Status = Status(status)
		var errs []error
		for _, t := range []struct {
			dst *time.Time
			src string
		}{{&j.Uploaded, uploaded}, {&j.NextTry, nextTry}, {&j.Created, created}} {
			var err error
			*t.dst, err = parseTime(t.src)
			errs = append(errs, err)
		}
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// Save writes back everything about a job except its identity.
func (s *DB) Save(j *Job) error {
	res, err := s.db.Exec(`UPDATE bounces SET status = ?, s3_key = ?, version_id = ?, duration = ?,
		bytes = ?, uploaded = ?, published = ?, notified = ?, attempts = ?, next_try = ?, last_error = ?,
		updated = ? WHERE key = ?`,
		string(j.Status), j.S3Key, j.VersionID, j.Duration, j.Bytes, fmtTime(j.Uploaded), j.Published,
		j.Notified, j.Attempts, fmtTime(j.NextTry), j.LastError, fmtTime(s.now()), j.Key.String())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("state: no row for %s", j.Key.Path)
	}
	return nil
}

// RetryNow makes every queued bounce due immediately, for a restart or a
// wake from sleep, and starts its backoff over. Wi-Fi often isn't back yet
// when the first retry after a wake runs; resuming the old backoff would
// then make the next try wait minutes instead of 30s. It returns how many
// are queued.
func (s *DB) RetryNow() (int, error) {
	res, err := s.db.Exec("UPDATE bounces SET next_try = '', attempts = 0 WHERE status IN " + queued)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// DeleteLater queues replaced songs for deletion from S3 once due. A key
// that's already queued keeps its time.
func (s *DB) DeleteLater(s3Keys []string, due time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, k := range s3Keys {
			if _, err := tx.Exec("INSERT OR IGNORE INTO deletions (s3_key, due) VALUES (?, ?)", k, fmtTime(due)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ToDelete returns the S3 keys whose deletion is due, oldest first.
func (s *DB) ToDelete(now time.Time) ([]string, error) {
	rows, err := s.db.Query("SELECT s3_key FROM deletions WHERE due <= ? ORDER BY due, s3_key", fmtTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// DeletionDone takes a key off the deletion queue.
func (s *DB) DeletionDone(s3Key string) error {
	_, err := s.db.Exec("DELETE FROM deletions WHERE s3_key = ?", s3Key)
	return err
}

// Fixed width, so stored times sort as strings; SQLite's date functions
// read this format too.
const timeFormat = "2006-01-02 15:04:05.000000000"

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeFormat)
}

func parseTime(s string) (time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, nil
	}
	return time.ParseInLocation(timeFormat, s, time.UTC)
}
