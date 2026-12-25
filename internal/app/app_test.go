package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func testApp(t *testing.T) *App {
	t.Helper()
	cfg := Config{DataDir: t.TempDir(), Bind: "127.0.0.1", Port: 1, GamePort: 2, MaxUploadMB: 8, MaxGameMB: 4, MaxLibraryMB: 64, MaxFiles: 50, MaxSaveKB: 16}
	a, err := Open(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func owner(t *testing.T, a *App) *Session {
	t.Helper()
	tok, err := a.Setup("Owner", "owner@example.com", "password-123", "", true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Authenticate(tok)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type zf struct {
	name, body string
	mode       os.FileMode
}

func makeZip(t *testing.T, files ...zf) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.mode != 0 {
			h.SetMode(f.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(f.body))
	}
	zw.Close()
	return buf.Bytes()
}

const html = "<!doctype html><html><head><title>x</title></head><body><script src=\"game.js\"></script></body></html>"

func manifest(version string, schema int) string {
	m := map[string]any{"schemaVersion": 1, "id": "test-game", "title": "Test Game", "version": version, "entry": "index.html",
		"sdkVersion": "1.0.0", "saveSchemaVersion": schema, "genres": []string{"Puzzle"},
		"features":     map[string]bool{"score": true, "save": true, "gamepad": true},
		"achievements": []map[string]string{{"id": "win", "title": "Winner"}}}
	b, _ := json.Marshal(m)
	return string(b)
}

func sdkZip(t *testing.T, version string, schema int) []byte {
	return makeZip(t, zf{name: "game.json", body: manifest(version, schema)}, zf{name: "index.html", body: html},
		zf{name: "game.js", body: "FlyPlay.init(); // " + version}, zf{name: "sdk/flyplay.js", body: `var VERSION = "1.0.0";`})
}

func install(t *testing.T, a *App, data []byte, name, updateID string) string {
	t.Helper()
	st, err := a.Stage(bytes.NewReader(data), name)
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	id, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: st.Title, Genres: st.Genres}, Entry: st.Entry, UpdateGameID: updateID})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	return id
}

func stagingEmpty(t *testing.T, a *App) {
	t.Helper()
	ents, _ := os.ReadDir(a.dir("staging"))
	if len(ents) != 0 {
		t.Fatalf("staging not clean: %d entries left", len(ents))
	}
}

func TestMigrationAndReopen(t *testing.T) {
	a := testApp(t)
	if a.SchemaVersion() != 2 {
		t.Fatalf("schema version = %d", a.SchemaVersion())
	}
	owner(t, a)
	cfg := a.Cfg
	if runtime.GOOS != "windows" {
		for _, f := range []string{"flyplay.db", "flyplay.db-wal"} {
			if st, err := os.Stat(filepath.Join(cfg.DataDir, f)); err != nil || st.Mode().Perm()&0o077 != 0 {
				t.Fatalf("%s must be owner-only: %v %v", f, st.Mode(), err)
			}
		}
	}
	a.Close()
	b, err := Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if !b.SetupDone() || b.SchemaVersion() != 2 {
		t.Fatal("data did not survive reopen")
	}
	// A database from a newer build must be refused, not silently used.
	b.db.Exec("PRAGMA user_version = 99")
	b.Close()
	if _, err := Open(cfg, nil); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("expected newer-schema error, got %v", err)
	}
}

func TestSetupOnlyOnceAndLogin(t *testing.T) {
	a := testApp(t)
	if _, err := a.Setup("Remote", "owner@example.com", "password-123", "wrong", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("remote setup without code: %v", err)
	}
	if _, err := a.Setup("A", "owner@example.com", "short", "", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("weak password accepted: %v", err)
	}
	owner(t, a)
	if _, err := a.Setup("Again", "owner@example.com", "password-456", "", true); !errors.Is(err, ErrConflict) {
		t.Fatalf("second setup: %v", err)
	}
	if _, err := a.Login("owner@example.com", "password-123", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := a.Login("owner@example.com", "nope", "2.2.2.2"); !errors.Is(err, ErrForbidden) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := a.Login("owner@example.com", "password-123", "2.2.2.2"); !errors.Is(err, ErrRateLimit) {
		t.Fatalf("expected rate limit, got %v", err)
	}
	// Command-line recovery: new password works, old one and old sessions do not.
	tok, _ := a.Login("owner@example.com", "password-123", "3.3.3.3")
	if err := a.ResetOwnerPassword("short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("weak reset accepted: %v", err)
	}
	if err := a.ResetOwnerPassword("recovered-pass-9"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(tok); err == nil {
		t.Fatal("old session survived a password reset")
	}
	if _, err := a.Login("owner@example.com", "password-123", "3.3.3.3"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old password still works: %v", err)
	}
	if _, err := a.Login("owner@example.com", "recovered-pass-9", "3.3.3.3"); err != nil {
		t.Fatal(err)
	}
	var stored string
	a.db.QueryRow("SELECT password_hash FROM users WHERE role='owner'").Scan(&stored)
	if strings.Contains(stored, "recovered-pass-9") || !strings.HasPrefix(stored, "pbkdf2-sha256$") {
		t.Fatal("password not hashed")
	}
}

func TestImportVariants(t *testing.T) {
	a := testApp(t)
	// Single HTML file, no manifest: Compatibility Mode.
	st, err := a.Stage(strings.NewReader(html), "my_cool-game.html")
	if err != nil {
		t.Fatal(err)
	}
	if st.Entry != "index.html" || st.Integration != "basic" || st.HasManifest || st.Title != "My Cool Game" {
		t.Fatalf("unexpected analysis: %+v", st)
	}
	a.DiscardStaged(st.ID)

	// ZIP wrapped in one parent folder, with junk files.
	z := makeZip(t, zf{name: "wrap/game.json", body: manifest("1.0.0", 1)}, zf{name: "wrap/index.html", body: html}, zf{name: "wrap/game.js", body: "FlyPlay.init()"},
		zf{name: "wrap/sdk/flyplay.js", body: `var VERSION = "1.0.0";`}, zf{name: "__MACOSX/._x", body: "junk"}, zf{name: "wrap/.DS_Store", body: "junk"})
	st, err = a.Stage(bytes.NewReader(z), "g.zip")
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 4 || st.Entry != "index.html" || st.Integration != "full" || !st.ManifestValid || st.SDKVersion != "1.0.0" || len(st.Report.Warnings) != 0 {
		t.Fatalf("unexpected analysis: %+v", st)
	}
	id, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: " <b>Edited</b> "}, Entry: st.Entry})
	if err != nil {
		t.Fatal(err)
	}
	g, err := a.GetGame(id, "")
	if err != nil || g.Title != "<b>Edited</b>" || g.PackageID != "test-game" || g.Version != "1.0.0" {
		t.Fatalf("game: %+v %v", g, err)
	}
	if _, err := os.Stat(filepath.Join(a.VersionDir(g.ID, g.CurrentVersionID), "sdk", "flyplay.js")); err != nil {
		t.Fatal("files not installed")
	}
	stagingEmpty(t, a)

	// Same package again is reported as a duplicate.
	st, _ = a.Stage(bytes.NewReader(z), "g.zip")
	if len(st.Duplicates) != 1 || !st.Duplicates[0].Identical || !st.Duplicates[0].SamePackage {
		t.Fatalf("duplicate not detected: %+v", st.Duplicates)
	}
	a.DiscardStaged(st.ID)

	// Several HTML files without index.html: the user must choose.
	st, _ = a.Stage(bytes.NewReader(makeZip(t, zf{name: "a.html", body: html}, zf{name: "b.html", body: html})), "m.zip")
	if st.Entry != "" || len(st.EntryCandidates) != 2 {
		t.Fatalf("entry detection: %+v", st)
	}
	if _, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: "M"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("commit without entry: %v", err)
	}
	if _, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: "M"}, Entry: "../../etc/passwd"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("commit with foreign entry: %v", err)
	}
	a.DiscardStaged(st.ID)

	// External resources are flagged.
	st, _ = a.Stage(strings.NewReader(`<html><script src="https://cdn.example.org/three.js"></script></html>`), "cdn.html")
	if len(st.ExternalHosts) != 1 || st.ExternalHosts[0] != "cdn.example.org" {
		t.Fatalf("external hosts: %v", st.ExternalHosts)
	}
	a.DiscardStaged(st.ID)
	stagingEmpty(t, a)
}

func TestRejectUnsafePackages(t *testing.T) {
	a := testApp(t)
	big := strings.Repeat("A", 5<<20)
	many := []zf{{name: "index.html", body: html}}
	for i := 0; i < 60; i++ {
		many = append(many, zf{name: "f" + strings.Repeat("x", i) + ".txt", body: "x"})
	}
	cases := map[string][]byte{
		"zip slip":        makeZip(t, zf{name: "index.html", body: html}, zf{name: "../../evil.txt", body: "x"}),
		"absolute path":   makeZip(t, zf{name: "/etc/cron.d/evil", body: "x"}, zf{name: "index.html", body: html}),
		"windows drive":   makeZip(t, zf{name: "C:\\Windows\\evil.dll", body: "x"}, zf{name: "index.html", body: html}),
		"backslash slip":  makeZip(t, zf{name: "..\\..\\evil.txt", body: "x"}, zf{name: "index.html", body: html}),
		"symlink":         makeZip(t, zf{name: "index.html", body: html}, zf{name: "link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}),
		"archive bomb":    makeZip(t, zf{name: "index.html", body: html}, zf{name: "big.bin", body: big}),
		"too many files":  makeZip(t, many...),
		"duplicate names": makeZip(t, zf{name: "index.html", body: html}, zf{name: "INDEX.HTML", body: html}),
		"empty archive":   makeZip(t),
		"not a game":      []byte("\x7fELF\x02\x01\x01 this is a binary"),
		"empty upload":    {},
	}
	for name, data := range cases {
		if _, err := a.Stage(bytes.NewReader(data), "x.zip"); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: unexpected error type: %v", name, err)
		}
	}
	stagingEmpty(t, a)
	if ents, _ := os.ReadDir(a.dir("games")); len(ents) != 0 {
		t.Fatal("rejected packages left files in games/")
	}
	// Nothing was written outside the data directory by the traversal attempts.
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, "..", "evil.txt")); err == nil {
		t.Fatal("zip slip escaped the staging directory")
	}

	// A ZIP without any HTML is staged but blocked with a clear report.
	st, err := a.Stage(bytes.NewReader(makeZip(t, zf{name: "readme.txt", body: "hi"}, zf{name: "run.exe", body: "MZ"})), "x.zip")
	if err != nil || len(st.Report.Errors) != 1 || st.Report.Errors[0].Code != "no_entry" {
		t.Fatalf("no-entry report: %+v %v", st, err)
	}
	if _, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: "x"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blocked package committed: %v", err)
	}
	a.DiscardStaged(st.ID)

	// Upload size limit.
	if _, err := a.Stage(io.LimitReader(neverEnding('a'), 9<<20), "huge.html"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized upload: %v", err)
	}
	stagingEmpty(t, a)
}

type neverEnding byte

func (b neverEnding) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

func TestManifestValidation(t *testing.T) {
	has := func(p string) bool { return p == "index.html" || p == "cover.png" }
	var rep Report
	m, ok := ValidateManifest([]byte(manifest("1.0.0", 1)), has, &rep)
	if !ok || m.ID != "test-game" || len(m.Achievements) != 1 || m.Genres[0] != "puzzle" {
		t.Fatalf("valid manifest rejected: %+v %+v", m, rep)
	}
	bad := map[string]string{
		"bad id":          `{"schemaVersion":1,"id":"../../x","title":"T","version":"1","entry":"index.html"}`,
		"wrong schema":    `{"schemaVersion":7,"id":"abc","title":"T","version":"1","entry":"index.html"}`,
		"missing entry":   `{"schemaVersion":1,"id":"abc","title":"T","version":"1","entry":"nope.html"}`,
		"traversal entry": `{"schemaVersion":1,"id":"abc","title":"T","version":"1","entry":"../index.html"}`,
		"no title":        `{"schemaVersion":1,"id":"abc","title":"  ","version":"1","entry":"index.html"}`,
		"bad achievement": `{"schemaVersion":1,"id":"abc","title":"T","version":"1","entry":"index.html","achievements":[{"id":"Bad Id","title":"x"}]}`,
	}
	for name, raw := range bad {
		var r Report
		if _, ok := ValidateManifest([]byte(raw), has, &r); ok || len(r.Warnings) == 0 {
			t.Errorf("%s: accepted as valid", name)
		}
	}
	var r Report
	if m, ok := ValidateManifest([]byte("{not json"), has, &r); ok || m != nil {
		t.Error("broken JSON accepted")
	}
}

func TestPlaySessionLifecycle(t *testing.T) {
	a := testApp(t)
	s := owner(t, a)
	gid := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	ps, err := a.StartPlay(s, gid, "new")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.ResolveToken(ps.Token); !ok {
		t.Fatal("token not valid")
	}
	back := func(sec int64) {
		a.db.Exec("UPDATE play_sessions SET last_heartbeat_at=last_heartbeat_at-? WHERE id=?", sec, ps.SessionID)
	}
	secs := func() (n int64, status string) {
		a.db.QueryRow("SELECT active_seconds,status FROM play_sessions WHERE id=?", ps.SessionID).Scan(&n, &status)
		return
	}
	back(8)
	a.Heartbeat(s, ps.SessionID, true)
	if n, _ := secs(); n != 8 {
		t.Fatalf("active seconds = %d, want 8", n)
	}
	back(8)
	a.Heartbeat(s, ps.SessionID, false) // hidden or paused: not counted
	if n, _ := secs(); n != 8 {
		t.Fatalf("inactive time counted: %d", n)
	}
	back(3600) // laptop slept for an hour
	a.Heartbeat(s, ps.SessionID, true)
	if n, _ := secs(); n != 8+heartbeatCap {
		t.Fatalf("sleep time not capped: %d", n)
	}
	// Browser crash: no more heartbeats, the sweeper closes the session at the last beat.
	back(int64(sessionTimeout/time.Second) + 5)
	a.SweepSessions(false)
	if n, st := secs(); st != "abandoned" || n != 8+heartbeatCap {
		t.Fatalf("after sweep: %d %s", n, st)
	}
	// The tab comes back (it was only frozen): the session resumes without crediting the gap.
	if err := a.Heartbeat(s, ps.SessionID, true); err != nil {
		t.Fatal(err)
	}
	if n, st := secs(); st != "active" || n != 8+heartbeatCap {
		t.Fatalf("after revive: %d %s", n, st)
	}
	if err := a.EndPlay(s, ps.SessionID, false, []string{"score.submit", "bogus.method"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.ResolveToken(ps.Token); ok {
		t.Fatal("token still valid after end")
	}
	if err := a.Heartbeat(s, ps.SessionID, true); !errors.Is(err, ErrGone) {
		t.Fatalf("heartbeat after end: %v", err)
	}
	if _, err := a.RPC(s, ps.SessionID, "score.submit", json.RawMessage(`{"value":1}`)); !errors.Is(err, ErrGone) {
		t.Fatalf("rpc after end: %v", err)
	}
	g, _ := a.GetGame(gid, s.Profile.ID)
	if len(g.Observed) != 1 || g.Observed[0] != "score.submit" {
		t.Fatalf("observed: %v", g.Observed)
	}
}

func rpc(t *testing.T, a *App, s *Session, sid, method, params string) any {
	t.Helper()
	res, err := a.RPC(s, sid, method, json.RawMessage(params))
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	b, _ := json.Marshal(res)
	var out any
	json.Unmarshal(b, &out)
	return out
}

func TestScoreSaveAchievements(t *testing.T) {
	a := testApp(t)
	s := owner(t, a)
	gid := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	ps, _ := a.StartPlay(s, gid, "new")
	sid := ps.SessionID

	r := rpc(t, a, s, sid, "score.submit", `{"value":120}`).(map[string]any)
	if r["isBest"] != true || r["best"].(float64) != 120 {
		t.Fatalf("score: %v", r)
	}
	r = rpc(t, a, s, sid, "score.submit", `{"value":90}`).(map[string]any)
	if r["isBest"] != false || r["best"].(float64) != 120 {
		t.Fatalf("score: %v", r)
	}
	for _, bad := range []string{`{"value":"9"}`, `{"value":1.5}`, `{}`, `{"value":1e300}`} {
		if _, err := a.RPC(s, sid, "score.submit", json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("score %s accepted: %v", bad, err)
		}
	}

	rpc(t, a, s, sid, "save.set", `{"slot":"checkpoint","kind":"checkpoint","data":{"wave":1}}`)
	rpc(t, a, s, sid, "save.set", `{"slot":"checkpoint","kind":"checkpoint","data":{"wave":2}}`)
	got := rpc(t, a, s, sid, "save.get", `{"slot":"checkpoint"}`).(map[string]any)
	if got["data"].(map[string]any)["wave"].(float64) != 2 || got["compatible"] != true {
		t.Fatalf("save.get: %v", got)
	}
	if rpc(t, a, s, sid, "save.get", `{"slot":"missing"}`) != nil {
		t.Fatal("missing slot should be null")
	}
	for _, bad := range []string{`{"slot":"../x","data":1}`, `{"slot":"a b","data":1}`, `{"slot":"ok","kind":"weird","data":1}`, `{"slot":"ok"}`, `{"slot":"__storage","data":1}`} {
		if _, err := a.RPC(s, sid, "save.set", json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("save %s accepted: %v", bad, err)
		}
	}
	huge := `{"slot":"big","data":"` + strings.Repeat("x", 17<<10) + `"}`
	if _, err := a.RPC(s, sid, "save.set", json.RawMessage(huge)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized save: %v", err)
	}
	// Overwrites keep a bounded number of earlier states.
	for i := 0; i < 9; i++ {
		rpc(t, a, s, sid, "save.set", `{"slot":"checkpoint","kind":"manual","data":{"wave":`+string(rune('0'+i))+`}}`)
	}
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM save_backups WHERE slot='checkpoint'").Scan(&n)
	if n != saveBackups {
		t.Fatalf("backups kept = %d, want %d", n, saveBackups)
	}
	// Delete keeps the last state; restore brings it back.
	rpc(t, a, s, sid, "save.delete", `{"slot":"checkpoint"}`)
	if rpc(t, a, s, sid, "save.get", `{"slot":"checkpoint"}`) != nil {
		t.Fatal("save still present after delete")
	}
	if err := a.RestoreSaveBackup(s.Profile.ID, gid, "checkpoint"); err != nil {
		t.Fatal(err)
	}
	got = rpc(t, a, s, sid, "save.get", `{"slot":"checkpoint"}`).(map[string]any)
	if got["data"].(map[string]any)["wave"].(float64) != 8 {
		t.Fatalf("restored save: %v", got)
	}
	// Slot limit.
	for i := 0; i < maxSlots-1; i++ {
		rpc(t, a, s, sid, "save.set", `{"slot":"s`+strings.Repeat("a", i+1)+`","data":1}`)
	}
	if _, err := a.RPC(s, sid, "save.set", json.RawMessage(`{"slot":"one-too-many","data":1}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("slot limit not enforced: %v", err)
	}

	r = rpc(t, a, s, sid, "achievement.unlock", `{"id":"win"}`).(map[string]any)
	if r["new"] != true || r["title"] != "Winner" {
		t.Fatalf("unlock: %v", r)
	}
	if r = rpc(t, a, s, sid, "achievement.unlock", `{"id":"win"}`).(map[string]any); r["new"] != false {
		t.Fatal("unlock is not idempotent")
	}
	if _, err := a.RPC(s, sid, "achievement.unlock", json.RawMessage(`{"id":"undeclared"}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("undeclared achievement: %v", err)
	}
	if _, err := a.RPC(s, sid, "admin.dropEverything", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown method: %v", err)
	}
	g, _ := a.GetGame(gid, s.Profile.ID)
	st, _ := a.Stats(s.Profile.ID, g)
	if st.HighScore == nil || *st.HighScore != 120 || st.Unlocked != 1 || len(st.Saves) != maxSlots {
		t.Fatalf("stats: %+v", st)
	}
}

func TestUpdateKeepsSavesAndFlagsSchemaChange(t *testing.T) {
	a := testApp(t)
	s := owner(t, a)
	gid := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	ps, _ := a.StartPlay(s, gid, "new")
	rpc(t, a, s, ps.SessionID, "save.set", `{"slot":"checkpoint","kind":"checkpoint","data":{"wave":4}}`)
	a.EndPlay(s, ps.SessionID, true, nil)

	// Compatible update: same save schema.
	st, _ := a.Stage(bytes.NewReader(sdkZip(t, "1.1.0", 1)), "g.zip")
	imp, _ := a.UpdateImpact(st, gid)
	if imp.Compatible != 1 || imp.Incompatible != 0 {
		t.Fatalf("impact: %+v", imp)
	}
	if _, err := a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: "Test Game"}, Entry: "index.html", UpdateGameID: gid}); err != nil {
		t.Fatal(err)
	}
	ps, _ = a.StartPlay(s, gid, "continue")
	if ps.Launch.Mode != "continue" || ps.Launch.Slot != "checkpoint" || ps.Game.Version != "1.1.0" {
		t.Fatalf("continue after compatible update: %+v", ps.Launch)
	}
	a.EndPlay(s, ps.SessionID, true, nil)

	// Breaking update: the save stays, is not offered, but can be read for migration.
	st, _ = a.Stage(bytes.NewReader(sdkZip(t, "2.0.0", 2)), "g.zip")
	if imp, _ = a.UpdateImpact(st, gid); imp.Incompatible != 1 || imp.NewSchema != 2 {
		t.Fatalf("impact: %+v", imp)
	}
	a.Commit(st.ID, CommitOptions{Meta: GameMeta{Title: "Test Game"}, Entry: "index.html", UpdateGameID: gid})
	ps, _ = a.StartPlay(s, gid, "continue")
	if ps.Launch.Mode != "new" {
		t.Fatalf("incompatible save offered for continue: %+v", ps.Launch)
	}
	if rpc(t, a, s, ps.SessionID, "save.get", `{"slot":"checkpoint"}`) != nil {
		t.Fatal("incompatible save returned by default")
	}
	old := rpc(t, a, s, ps.SessionID, "save.get", `{"slot":"checkpoint","anyVersion":true}`).(map[string]any)
	if old["compatible"] != false || old["schemaVersion"].(float64) != 1 || old["data"].(map[string]any)["wave"].(float64) != 4 {
		t.Fatalf("old save not preserved: %v", old)
	}
	a.EndPlay(s, ps.SessionID, true, nil)
	g, _ := a.GetGame(gid, s.Profile.ID)
	vs, _ := a.ListVersions(g)
	if len(vs) != 3 || g.LastSave != 0 {
		t.Fatalf("versions=%d lastSave=%d", len(vs), g.LastSave)
	}
	// Roll back to 1.1.0: the save is loadable again.
	if err := a.ActivateVersion(gid, vs[1].ID); err != nil {
		t.Fatal(err)
	}
	if g, _ = a.GetGame(gid, s.Profile.ID); g.LastSave == 0 || g.Version != "1.1.0" {
		t.Fatalf("after rollback: %+v", g)
	}
	if err := a.DeleteVersion(gid, g.CurrentVersionID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("deleting the current version: %v", err)
	}
	if err := a.DeleteVersion(gid, vs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.VersionDir(gid, vs[0].ID)); !os.IsNotExist(err) {
		t.Fatal("deleted version still on disk")
	}
}

func TestInvitationsAndIsolation(t *testing.T) {
	a := testApp(t)
	own := owner(t, a)
	g1 := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	g2 := install(t, a, []byte(html), "other.html", "")

	inv, code, err := a.CreateInvitation(g1, "friends", 2, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	a.db.QueryRow("SELECT code_hmac FROM invitations WHERE id=?", inv.ID).Scan(&stored)
	if stored == code || strings.Contains(stored, normalizeCode(code)) || len(stored) != 64 {
		t.Fatal("invitation code stored in clear")
	}

	// Concurrent redemption never exceeds max uses.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var tokens []string
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok, _, err := a.Redeem(code, "Guest", "10.0.0."+string(rune('1'+i)))
			if err == nil {
				mu.Lock()
				tokens = append(tokens, tok)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if len(tokens) != 2 {
		t.Fatalf("%d redemptions succeeded, want 2", len(tokens))
	}
	var uses int
	a.db.QueryRow("SELECT uses FROM invitations WHERE id=?", inv.ID).Scan(&uses)
	if uses != 2 {
		t.Fatalf("uses = %d", uses)
	}

	ga, err := a.Authenticate(tokens[0])
	if err != nil {
		t.Fatal(err)
	}
	gb, _ := a.Authenticate(tokens[1])
	if ga.IsOwner() || !a.CanPlay(ga, g1) || a.CanPlay(ga, g2) || a.CanPlay(nil, g1) {
		t.Fatal("guest authorization is wrong")
	}
	if _, err := a.StartPlay(ga, g2, "new"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guest started another game: %v", err)
	}

	// Saves are isolated between owner, guest A and guest B.
	po, _ := a.StartPlay(own, g1, "new")
	pa, _ := a.StartPlay(ga, g1, "new")
	pb, _ := a.StartPlay(gb, g1, "new")
	rpc(t, a, own, po.SessionID, "save.set", `{"slot":"checkpoint","data":{"who":"owner"}}`)
	rpc(t, a, ga, pa.SessionID, "save.set", `{"slot":"checkpoint","data":{"who":"a"}}`)
	if rpc(t, a, gb, pb.SessionID, "save.get", `{"slot":"checkpoint"}`) != nil {
		t.Fatal("guest B sees someone else's save")
	}
	if got := rpc(t, a, own, po.SessionID, "save.get", `{"slot":"checkpoint"}`).(map[string]any); got["data"].(map[string]any)["who"] != "owner" {
		t.Fatalf("owner save overwritten: %v", got)
	}
	// A session id belonging to someone else is useless.
	if _, err := a.RPC(ga, po.SessionID, "save.get", json.RawMessage(`{"slot":"checkpoint"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("guest used the owner's play session: %v", err)
	}
	if err := a.Heartbeat(gb, pa.SessionID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("guest B used guest A's session: %v", err)
	}
	if err := a.EndPlay(ga, po.SessionID, true, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("guest ended the owner's session: %v", err)
	}

	// Brute force is rate limited per client.
	var last error
	for i := 0; i < 9; i++ {
		_, _, last = a.Redeem("AAAA-AAAA-AAAA", "x", "6.6.6.6")
	}
	if !errors.Is(last, ErrRateLimit) {
		t.Fatalf("expected rate limit, got %v", last)
	}
	if _, _, err := a.Redeem(code, "late", "7.7.7.7"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("used-up code accepted: %v", err)
	}

	// Revocation: sessions and file tokens die immediately, progress stays.
	if err := a.RevokeInvitation(inv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(tokens[0]); err == nil {
		t.Fatal("guest session survived revocation")
	}
	if _, ok := a.ResolveToken(pa.Token); ok {
		t.Fatal("guest file token survived revocation")
	}
	if _, ok := a.ResolveToken(po.Token); !ok {
		t.Fatal("owner token was revoked too")
	}
	var saves int
	a.db.QueryRow("SELECT COUNT(*) FROM saves WHERE profile_id=?", ga.Profile.ID).Scan(&saves)
	if saves != 1 {
		t.Fatal("guest progress was deleted on revoke")
	}

	// Expiry ends access as well.
	_, code2, _ := a.CreateInvitation(g1, "", 1, time.Hour)
	tok, _, err := a.Redeem(code2, "Soon Gone", "8.8.8.8")
	if err != nil {
		t.Fatal(err)
	}
	a.db.Exec("UPDATE invitations SET expires_at=? WHERE revoked_at IS NULL", now()-1)
	if _, err := a.Authenticate(tok); err == nil {
		t.Fatal("guest session survived invitation expiry")
	}
	_, code3, _ := a.CreateInvitation(g1, "", 1, time.Hour)
	a.db.Exec("UPDATE invitations SET expires_at=? WHERE revoked_at IS NULL", now()-1)
	if _, _, err := a.Redeem(code3, "x", "9.9.9.9"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expired code accepted: %v", err)
	}
	// A guest profile can never back an owner session.
	if err := a.SwitchProfile(own, ga.Profile.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner session switched to guest profile: %v", err)
	}
}

func TestGameFileAccess(t *testing.T) {
	a := testApp(t)
	owner(t, a)
	gid := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	g, _ := a.GetGame(gid, "")
	if f, err := a.OpenGameFile(gid, g.CurrentVersionID, "sdk/flyplay.js"); err != nil {
		t.Fatal(err)
	} else {
		f.Close()
	}
	for _, p := range []string{"../../flyplay.db", "..", "/etc/passwd", "sdk/../../../flyplay.db", "sdk", ""} {
		if f, err := a.OpenGameFile(gid, g.CurrentVersionID, p); err == nil {
			f.Close()
			t.Errorf("opened %q", p)
		}
	}
	if _, err := a.OpenGameFile("../games", g.CurrentVersionID, "index.html"); err == nil {
		t.Error("game id used as a path")
	}
	// A symlink planted in the game directory after install cannot be followed out.
	os.Symlink(a.dbPath(), filepath.Join(a.VersionDir(gid, g.CurrentVersionID), "leak.db"))
	if f, err := a.OpenGameFile(gid, g.CurrentVersionID, "leak.db"); err == nil {
		f.Close()
		t.Error("followed a symlink out of the game directory")
	}
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	a := testApp(t)
	s := owner(t, a)
	gid := install(t, a, sdkZip(t, "1.0.0", 1), "g.zip", "")
	ps, _ := a.StartPlay(s, gid, "new")
	rpc(t, a, s, ps.SessionID, "save.set", `{"slot":"checkpoint","data":{"wave":7}}`)
	rpc(t, a, s, ps.SessionID, "score.submit", `{"value":777}`)
	a.EndPlay(s, ps.SessionID, true, nil)

	b, err := a.CreateBackup()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(a.dir("backups", b.Name)); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0) {
		t.Fatalf("backup archive must be owner-only: %v", err)
	}
	// Destroy things after the backup.
	if err := a.DeleteGame(gid); err != nil {
		t.Fatal(err)
	}
	other := install(t, a, []byte(html), "later.html", "")
	if a.GameCount() != 1 {
		t.Fatal("setup for restore is wrong")
	}

	if err := a.Restore(b.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetGame(other, ""); !errors.Is(err, ErrNotFound) {
		t.Fatal("game added after the backup still present")
	}
	g, err := a.GetGame(gid, s.Profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := a.OpenGameFile(gid, g.CurrentVersionID, "index.html"); err != nil {
		t.Fatal("game files not restored")
	} else {
		f.Close()
	}
	st, _ := a.Stats(s.Profile.ID, g)
	if st.HighScore == nil || *st.HighScore != 777 || len(st.Saves) != 1 {
		t.Fatalf("progress not restored: %+v", st)
	}
	if _, err := a.Login("owner@example.com", "password-123", "1.2.3.4"); err != nil {
		t.Fatalf("login after restore: %v", err)
	}
	// The replaced data was set aside, not deleted.
	aside, _ := filepath.Glob(a.dir("backups", "pre-restore-*", "flyplay.db"))
	if len(aside) != 1 {
		t.Fatal("previous data was not kept")
	}
	rep, _ := a.Storage()
	if len(rep.OrphanDirs) != 0 || len(rep.MissingFiles) != 0 {
		t.Fatalf("inconsistent after restore: %+v", rep)
	}

	// Garbage is refused and leaves the live data untouched.
	bad := a.dir("backups", "flyplay-backup-20200101-000000.zip")
	os.WriteFile(bad, makeZip(t, zf{name: "backup.json", body: `{"app":"flyplay","format":1}`}, zf{name: "flyplay.db", body: "not a database"}), 0o600)
	if err := a.Restore(filepath.Base(bad)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("damaged backup: %v", err)
	}
	if _, err := a.GetGame(gid, ""); err != nil {
		t.Fatal("live data damaged by a refused restore")
	}
	if _, err := a.BackupPath("../flyplay.db"); !errors.Is(err, ErrNotFound) {
		t.Fatal("backup name used as a path")
	}
}

func TestStorageOrphans(t *testing.T) {
	a := testApp(t)
	gid := install(t, a, []byte(html), "g.html", "")
	os.MkdirAll(a.dir("games", "strayfolder", "v"), 0o750)
	os.WriteFile(a.dir("games", "strayfolder", "v", "x"), []byte("x"), 0o600)
	rep, err := a.Storage()
	if err != nil || len(rep.OrphanDirs) != 1 || rep.OrphanDirs[0] != "strayfolder" || len(rep.Games) != 1 {
		t.Fatalf("report: %+v %v", rep, err)
	}
	if n, _ := a.RemoveOrphans(); n != 1 {
		t.Fatal("orphan not removed")
	}
	if _, err := a.GetGame(gid, ""); err != nil {
		t.Fatal("real game affected")
	}
	g, _ := a.GetGame(gid, "")
	os.RemoveAll(a.VersionDir(gid, g.CurrentVersionID))
	if rep, _ = a.Storage(); len(rep.MissingFiles) != 1 {
		t.Fatalf("missing files not reported: %+v", rep)
	}
}

func TestExportReimports(t *testing.T) {
	a := testApp(t)
	gid := install(t, a, []byte(html), "plain.html", "")
	g, _ := a.GetGame(gid, "")
	var buf bytes.Buffer
	if err := a.ExportGame(g, &buf); err != nil {
		t.Fatal(err)
	}
	st, err := a.Stage(bytes.NewReader(buf.Bytes()), "export.zip")
	if err != nil || !st.HasManifest || !st.ManifestValid || st.Title != "Plain" {
		t.Fatalf("exported package does not re-import cleanly: %+v %v", st, err)
	}
}
