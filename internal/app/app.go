// Package app contains FlyArcade's domain logic: library, import, play
// sessions, saves, invitations, backup. It has no HTTP dependencies so the
// same services can back the web UI, REST API and (later) an MCP server.
package app

import (
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"flyarcade"
)

// Common domain errors, mapped to HTTP status codes by the transport layer.
var (
	ErrNotFound   = errors.New("not found")
	ErrForbidden  = errors.New("forbidden")
	ErrInvalid    = errors.New("invalid input")
	ErrConflict   = errors.New("conflict")
	ErrRateLimit  = errors.New("too many attempts, try again later")
	ErrTooLarge   = errors.New("too large")
	ErrGone       = errors.New("no longer available")
	ErrBadRequest = ErrInvalid
)

// Invalid wraps ErrInvalid with a user-facing explanation.
func Invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

type App struct {
	Cfg Config
	Log *slog.Logger

	// Maint is held for reading by every request and background job, and for
	// writing while a restore swaps the database and game files.
	Maint sync.RWMutex

	db         *sql.DB
	secret     []byte
	tokens     *playTokens
	limiter    *rateLimiter
	setupToken string
	importMu   sync.Mutex
}

var idEnc = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID returns a random lowercase identifier with n*8 bits of entropy.
func NewID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return idEnc.EncodeToString(b)
}

func now() int64 { return time.Now().Unix() }

func (a *App) dir(parts ...string) string {
	return filepath.Join(append([]string{a.Cfg.DataDir}, parts...)...)
}

func (a *App) dbPath() string { return a.dir("flyarcade.db") }

// Open prepares the data directory, opens the database and runs migrations.
func Open(cfg Config, log *slog.Logger) (*App, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	abs, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.DataDir = abs
	a := &App{Cfg: cfg, Log: log, tokens: newPlayTokens(), limiter: newRateLimiter()}
	// A data directory FlyArcade creates is private to the account running it.
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	for _, d := range []string{"games", "covers", "backups", "staging"} {
		if err := os.MkdirAll(a.dir(d), 0o750); err != nil {
			return nil, fmt.Errorf("data dir: %w", err)
		}
	}
	if err := a.openDB(); err != nil {
		return nil, err
	}
	a.CleanStaging(0)
	return a, nil
}

func (a *App) openDB() error {
	// The database holds password and token hashes: owner-only, also for the
	// -wal and -shm files, which SQLite creates with the mode of the main file.
	if f, err := os.OpenFile(a.dbPath(), os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return fmt.Errorf("database file: %w", err)
	} else {
		f.Close()
	}
	os.Chmod(a.dbPath(), 0o600)
	dsn := "file:" + filepath.ToSlash(a.dbPath()) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(8)
	if err := db.Ping(); err != nil {
		db.Close()
		return fmt.Errorf("open database: %w", err)
	}
	a.db = db
	if err := a.migrate(); err != nil {
		db.Close()
		return err
	}
	sec, err := a.Setting("secret_key")
	if err != nil {
		return err
	}
	if sec == "" {
		sec = hex.EncodeToString(randBytes(32))
		if err := a.SetSetting("secret_key", sec); err != nil {
			return err
		}
	}
	a.secret, _ = hex.DecodeString(sec)
	if !a.SetupDone() && a.setupToken == "" {
		a.setupToken = NewID(10)
	}
	return nil
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// Close releases the database.
func (a *App) Close() error {
	if a.db == nil {
		return nil
	}
	a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return a.db.Close()
}

// migrate applies embedded SQL migrations in order, tracking the schema
// version in PRAGMA user_version. An existing database is snapshotted first.
func (a *App) migrate() error {
	entries, err := fs.ReadDir(flyarcade.Assets, "migrations")
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var cur int
	if err := a.db.QueryRow("PRAGMA user_version").Scan(&cur); err != nil {
		return err
	}
	if cur > len(names) {
		return fmt.Errorf("database schema v%d is newer than this FlyArcade build (v%d); upgrade the application", cur, len(names))
	}
	if cur > 0 && cur < len(names) {
		dst := a.dir("backups", fmt.Sprintf("pre-migration-v%d-%s.db", cur, time.Now().UTC().Format("20060102-150405")))
		if _, err := a.db.Exec("VACUUM INTO ?", dst); err != nil {
			return fmt.Errorf("backup before migration: %w", err)
		}
		os.Chmod(dst, 0o600)
		a.Log.Info("database backed up before migration", "file", dst)
	}
	for i := cur; i < len(names); i++ {
		sqlText, err := fs.ReadFile(flyarcade.Assets, "migrations/"+names[i])
		if err != nil {
			return err
		}
		tx, err := a.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(sqlText)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", names[i], err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		a.Log.Info("applied migration", "name", names[i])
	}
	return nil
}

// SchemaVersion reports the current database schema version.
func (a *App) SchemaVersion() int {
	var v int
	a.db.QueryRow("PRAGMA user_version").Scan(&v)
	return v
}

func (a *App) Setting(key string) (string, error) {
	var v string
	err := a.db.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (a *App) SettingOr(key, def string) string {
	v, err := a.Setting(key)
	if err != nil || v == "" {
		return def
	}
	return v
}

func (a *App) SetSetting(key, value string) error {
	_, err := a.db.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

// tx runs fn inside a write transaction.
func (a *App) tx(fn func(tx *sql.Tx) error) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Ping is used by the health endpoint.
func (a *App) Ping() error {
	var one int
	return a.db.QueryRow("SELECT 1").Scan(&one)
}

// ---- small in-memory rate limiter (fixed window per key) ----

type rateLimiter struct {
	mu sync.Mutex
	m  map[string]*rlEntry
}
type rlEntry struct {
	n     int
	reset time.Time
}

func newRateLimiter() *rateLimiter { return &rateLimiter{m: map[string]*rlEntry{}} }

// blocked reports whether key has reached max failures in the window.
func (r *rateLimiter) blocked(key string, max int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m[key]
	return e != nil && time.Now().Before(e.reset) && e.n >= max
}

// fail records one failure for key.
func (r *rateLimiter) fail(key string, window time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := time.Now()
	e := r.m[key]
	if e == nil || t.After(e.reset) {
		if len(r.m) > 10000 {
			for k, v := range r.m {
				if t.After(v.reset) {
					delete(r.m, k)
				}
			}
		}
		e = &rlEntry{reset: t.Add(window)}
		r.m[key] = e
	}
	e.n++
}

func (r *rateLimiter) clear(key string) {
	r.mu.Lock()
	delete(r.m, key)
	r.mu.Unlock()
}
