package app

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"flyarcade"
)

type BackupInfo struct {
	Name    string
	Size    int64
	ModTime int64
}

type backupMeta struct {
	App       string `json:"app"`
	Format    int    `json:"format"`
	Version   string `json:"version"`
	Schema    int    `json:"schema"`
	CreatedAt string `json:"createdAt"`
	Games     int    `json:"games"`
}

var reBackupName = regexp.MustCompile(`^flyarcade-backup-[0-9]{8}-[0-9]{6}(-[a-z2-7]{4})?\.zip$`)

// CreateBackup writes a complete, consistent backup archive: a VACUUM INTO
// snapshot of the database (safe while the app is running in WAL mode) plus
// all game files and covers.
func (a *App) CreateBackup() (*BackupInfo, error) {
	a.importMu.Lock()
	defer a.importMu.Unlock()
	stamp := time.Now().UTC().Format("20060102-150405")
	name := "flyarcade-backup-" + stamp + "-" + NewID(4)[:4] + ".zip"
	snap := a.dir("staging", "snapshot-"+NewID(6)+".db")
	defer os.Remove(snap)
	if _, err := a.db.Exec("VACUUM INTO ?", snap); err != nil {
		return nil, fmt.Errorf("database snapshot: %w", err)
	}
	tmp := a.dir("backups", name+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	zw := zip.NewWriter(f)
	meta := backupMeta{App: "flyarcade", Format: 1, Version: flyarcade.Version, Schema: a.SchemaVersion(), CreatedAt: time.Now().UTC().Format(time.RFC3339), Games: a.GameCount()}
	mw, err := zw.Create("backup.json")
	if err != nil {
		return nil, err
	}
	json.NewEncoder(mw).Encode(meta)
	if err := zipFile(zw, snap, "flyarcade.db", zip.Deflate); err != nil {
		return nil, err
	}
	for _, sub := range []string{"games", "covers"} {
		base := a.dir(sub)
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(a.Cfg.DataDir, p)
			return zipFile(zw, p, filepath.ToSlash(rel), zip.Deflate)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Rename(tmp, a.dir("backups", name)); err != nil {
		return nil, err
	}
	ok = true
	st, _ := os.Stat(a.dir("backups", name))
	return &BackupInfo{Name: name, Size: st.Size(), ModTime: st.ModTime().Unix()}, nil
}

func zipFile(zw *zip.Writer, src, name string, method uint16) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}

func (a *App) ListBackups() []BackupInfo {
	ents, _ := os.ReadDir(a.dir("backups"))
	var out []BackupInfo
	for _, e := range ents {
		if st, err := e.Info(); err == nil && st.Mode().IsRegular() && (strings.HasSuffix(e.Name(), ".zip") || strings.HasSuffix(e.Name(), ".db")) {
			out = append(out, BackupInfo{e.Name(), st.Size(), st.ModTime().Unix()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	return out
}

// BackupPath resolves a backup file name inside the backups directory.
func (a *App) BackupPath(name string) (string, error) {
	if !reBackupName.MatchString(name) {
		return "", ErrNotFound
	}
	p := a.dir("backups", name)
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return p, nil
}

func (a *App) DeleteBackup(name string) error {
	p, err := a.BackupPath(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// SaveUploadedBackup stores an uploaded backup archive so it can be restored.
func (a *App) SaveUploadedBackup(r io.Reader) (string, error) {
	name := "flyarcade-backup-" + time.Now().UTC().Format("20060102-150405") + "-" + NewID(4)[:4] + ".zip"
	tmp := a.dir("backups", name+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	limit := (a.Cfg.MaxLibraryMB + 1024) << 20
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	f.Close()
	if err != nil || n > limit {
		os.Remove(tmp)
		if err == nil {
			err = fmt.Errorf("%w: backup archive is too large", ErrTooLarge)
		}
		return "", err
	}
	if err := os.Rename(tmp, a.dir("backups", name)); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return name, nil
}

// Restore replaces the database, games and covers with the content of a
// backup archive. The current data is moved aside to
// backups/pre-restore-<time>/ (never deleted) and brought back if anything
// fails. Callers must not hold Maint; Restore takes it exclusively.
func (a *App) Restore(name string) error {
	src, err := a.BackupPath(name)
	if err != nil {
		return err
	}
	a.importMu.Lock()
	defer a.importMu.Unlock()

	// 1. Unpack and verify in staging, without touching live data.
	work := a.dir("staging", "restore-"+NewID(6))
	defer os.RemoveAll(work)
	limit := (a.Cfg.MaxLibraryMB + 1024) << 20
	if err := extractZip(src, work, 1_000_000, limit); err != nil {
		return fmt.Errorf("backup archive: %w", err)
	}
	var meta backupMeta
	mb, err := os.ReadFile(filepath.Join(work, "backup.json"))
	if err != nil || json.Unmarshal(mb, &meta) != nil || meta.App != "flyarcade" || meta.Format != 1 {
		return Invalid("this file is not a FlyArcade backup")
	}
	newDB := filepath.Join(work, "flyarcade.db")
	if err := verifyDB(newDB); err != nil {
		return Invalid("the backup database is damaged: %v", err)
	}
	for _, sub := range []string{"games", "covers"} {
		os.MkdirAll(filepath.Join(work, sub), 0o750)
	}

	// 2. Swap under the exclusive maintenance lock.
	a.Maint.Lock()
	defer a.Maint.Unlock()
	a.tokens.revoke(func(*playToken) bool { return true })
	a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	if err := a.db.Close(); err != nil {
		a.openDB()
		return err
	}
	aside := a.dir("backups", "pre-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(aside, 0o750); err != nil {
		a.openDB()
		return err
	}
	type move struct{ from, to string }
	var done []move
	undo := func() {
		for i := len(done) - 1; i >= 0; i-- {
			os.RemoveAll(done[i].from)
			os.Rename(done[i].to, done[i].from)
		}
	}
	mv := func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		done = append(done, move{from, to})
		return nil
	}
	for _, n := range []string{"flyarcade.db", "games", "covers"} {
		if err := mv(a.dir(n), filepath.Join(aside, n)); err != nil {
			undo()
			a.openDB()
			return fmt.Errorf("restore: set current data aside: %w", err)
		}
	}
	os.Remove(a.dir("flyarcade.db-wal"))
	os.Remove(a.dir("flyarcade.db-shm"))
	var swapErr error
	for _, n := range []string{"flyarcade.db", "games", "covers"} {
		if swapErr = os.Rename(filepath.Join(work, n), a.dir(n)); swapErr != nil {
			break
		}
	}
	if swapErr == nil {
		swapErr = a.openDB() // also migrates an older backup forward
	}
	if swapErr != nil {
		if a.db != nil {
			a.db.Close()
		}
		for _, n := range []string{"flyarcade.db", "flyarcade.db-wal", "flyarcade.db-shm", "games", "covers"} {
			os.RemoveAll(a.dir(n))
		}
		for _, n := range []string{"flyarcade.db", "games", "covers"} {
			os.Rename(filepath.Join(aside, n), a.dir(n))
		}
		os.Remove(aside)
		if err := a.openDB(); err != nil {
			return fmt.Errorf("restore failed (%v) and the previous data could not be reopened: %w", swapErr, err)
		}
		return fmt.Errorf("restore failed, previous data is back in place: %w", swapErr)
	}
	a.SweepSessions(true)
	a.Log.Info("restore complete", "backup", name, "previous_data", aside)
	return nil
}

func verifyDB(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return errors.New(res)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name IN ('games','profiles','settings')").Scan(&n); err != nil || n != 3 {
		return errors.New("not a FlyArcade database")
	}
	return nil
}

// ---- storage report ----

type GameUsage struct {
	ID, Title string
	Size      int64
	Versions  int
}

type StorageReport struct {
	Games        []GameUsage
	GamesBytes   int64
	CoversBytes  int64
	BackupsBytes int64
	DBBytes      int64
	StagingBytes int64
	LimitBytes   int64
	OrphanDirs   []string // on disk, not in the database
	MissingFiles []string // in the database, not on disk
}

// Storage measures disk usage and cross-checks files against the database.
// It only reports; nothing is deleted.
func (a *App) Storage() (*StorageReport, error) {
	r := &StorageReport{LimitBytes: a.Cfg.MaxLibraryMB << 20}
	r.CoversBytes, _ = dirSize(a.dir("covers"))
	r.BackupsBytes, _ = dirSize(a.dir("backups"))
	r.StagingBytes, _ = dirSize(a.dir("staging"))
	for _, n := range []string{"flyarcade.db", "flyarcade.db-wal"} {
		if st, err := os.Stat(a.dir(n)); err == nil {
			r.DBBytes += st.Size()
		}
	}
	known := map[string]bool{}
	rows, err := a.db.Query("SELECT g.id, g.title, v.id FROM games g JOIN game_versions v ON v.game_id=g.id ORDER BY g.title COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := map[string]int{}
	for rows.Next() {
		var gid, title, vid string
		if err := rows.Scan(&gid, &title, &vid); err != nil {
			return nil, err
		}
		i, ok := idx[gid]
		if !ok {
			i = len(r.Games)
			idx[gid] = i
			r.Games = append(r.Games, GameUsage{ID: gid, Title: title})
		}
		known[gid+"/"+vid] = true
		known[gid] = true
		if st, err := os.Stat(a.VersionDir(gid, vid)); err != nil || !st.IsDir() {
			r.MissingFiles = append(r.MissingFiles, title+" ("+gid+"/"+vid+")")
			continue
		}
		sz, _ := dirSize(a.VersionDir(gid, vid))
		r.Games[i].Size += sz
		r.Games[i].Versions++
		r.GamesBytes += sz
	}
	sort.SliceStable(r.Games, func(i, j int) bool { return r.Games[i].Size > r.Games[j].Size })
	gdirs, _ := os.ReadDir(a.dir("games"))
	for _, gd := range gdirs {
		if !known[gd.Name()] {
			r.OrphanDirs = append(r.OrphanDirs, gd.Name())
			continue
		}
		vdirs, _ := os.ReadDir(a.dir("games", gd.Name()))
		for _, vd := range vdirs {
			if !known[gd.Name()+"/"+vd.Name()] {
				r.OrphanDirs = append(r.OrphanDirs, gd.Name()+"/"+vd.Name())
			}
		}
	}
	return r, nil
}

// RemoveOrphans deletes game directories that no database record refers to.
// It re-checks under the import lock and never touches saves or known games.
func (a *App) RemoveOrphans() (int, error) {
	a.importMu.Lock()
	defer a.importMu.Unlock()
	r, err := a.Storage()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rel := range r.OrphanDirs {
		parts := strings.Split(rel, "/")
		if len(parts) > 2 || !fs.ValidPath(rel) {
			continue
		}
		if os.RemoveAll(a.dir("games", filepath.FromSlash(rel))) == nil {
			n++
		}
	}
	return n, nil
}
