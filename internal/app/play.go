package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

const (
	heartbeatCap   = 20               // max seconds credited per heartbeat
	sessionTimeout = 10 * time.Minute // no heartbeat => abandoned
	maxSlots       = 20
	saveBackups    = 5
	legacySlot     = "__storage"
)

// playToken is the capability that lets a sandboxed game iframe fetch the
// files of exactly one game version. It never grants API access.
type playToken struct {
	Token        string
	GameID       string
	VersionID    string
	SessionID    string
	ProfileID    string
	AuthHash     string
	AllowNetwork bool
	Expires      time.Time
}

type playTokens struct {
	mu sync.Mutex
	m  map[string]*playToken
}

func newPlayTokens() *playTokens { return &playTokens{m: map[string]*playToken{}} }

func (p *playTokens) issue(t *playToken) {
	t.Token = NewID(24)
	t.Expires = time.Now().Add(sessionTimeout)
	p.mu.Lock()
	p.m[t.Token] = t
	p.mu.Unlock()
}

func (p *playTokens) get(token string) *playToken {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.m[token]
	if t == nil || time.Now().After(t.Expires) {
		return nil
	}
	c := *t
	return &c
}

// touch extends the token of a session; false if the token no longer exists.
func (p *playTokens) touch(sessionID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.m {
		if t.SessionID == sessionID {
			t.Expires = time.Now().Add(sessionTimeout)
			return true
		}
	}
	return false
}

func (p *playTokens) revoke(match func(*playToken) bool) {
	p.mu.Lock()
	for k, t := range p.m {
		if match(t) {
			delete(p.m, k)
		}
	}
	p.mu.Unlock()
}

func (p *playTokens) prune() {
	cut := time.Now().Add(-time.Hour)
	p.revoke(func(t *playToken) bool { return t.Expires.Before(cut) })
}

// GameFile describes what the game origin may serve for a token.
type GameFile struct {
	GameID, VersionID, ProfileID string
	AllowNetwork                 bool
}

// ResolveToken validates a play token for the game file server.
func (a *App) ResolveToken(token string) (GameFile, bool) {
	t := a.tokens.get(token)
	if t == nil {
		return GameFile{}, false
	}
	return GameFile{t.GameID, t.VersionID, t.ProfileID, t.AllowNetwork}, true
}

// PlayStart is returned to the player page when a session begins.
type PlayStart struct {
	SessionID string
	Token     string
	Entry     string
	Game      *Game
	Launch    Launch
}

// Launch tells the game how it was started.
type Launch struct {
	Mode string `json:"mode"` // new | continue
	Slot string `json:"slot,omitempty"`
}

// StartPlay opens a play session for the session's profile.
func (a *App) StartPlay(s *Session, gameID, mode string) (*PlayStart, error) {
	if !a.CanPlay(s, gameID) {
		return nil, ErrForbidden
	}
	g, err := a.GetGame(gameID, s.Profile.ID)
	if err != nil {
		return nil, err
	}
	ps := &PlayStart{SessionID: NewID(12), Entry: g.Entry, Game: g, Launch: Launch{Mode: "new"}}
	if mode == "continue" {
		var slot string
		err := a.db.QueryRow("SELECT slot FROM saves WHERE profile_id=? AND game_id=? AND kind<>'legacy' AND schema_version=? ORDER BY updated_at DESC, id DESC LIMIT 1",
			s.Profile.ID, gameID, g.SaveSchemaVersion).Scan(&slot)
		if err == nil {
			ps.Launch = Launch{Mode: "continue", Slot: slot}
		}
	}
	ts := now()
	if _, err := a.db.Exec("INSERT INTO play_sessions(id,game_id,game_version_id,game_version,profile_id,started_at,last_heartbeat_at) VALUES(?,?,?,?,?,?,?)",
		ps.SessionID, g.ID, g.CurrentVersionID, g.Version, s.Profile.ID, ts, ts); err != nil {
		return nil, err
	}
	t := &playToken{GameID: g.ID, VersionID: g.CurrentVersionID, SessionID: ps.SessionID, ProfileID: s.Profile.ID, AuthHash: s.tokenHash, AllowNetwork: g.AllowNetwork}
	a.tokens.issue(t)
	ps.Token = t.Token
	return ps, nil
}

type playSession struct {
	ID, GameID, VersionID, GameVersion, Status string
	LastBeat                                   int64
	SaveSchema                                 int
	Manifest                                   string
}

// loadSession returns the play session if it belongs to the caller's profile
// and the caller may (still) play that game.
func (a *App) loadSession(s *Session, sid string) (*playSession, error) {
	if s == nil || !validID(sid) {
		return nil, ErrNotFound
	}
	p := &playSession{ID: sid}
	var profile string
	err := a.db.QueryRow(`SELECT ps.game_id, ps.game_version_id, ps.game_version, ps.status, ps.last_heartbeat_at, ps.profile_id,
		COALESCE(v.save_schema_version,1), COALESCE(v.manifest,'')
		FROM play_sessions ps LEFT JOIN game_versions v ON v.id=ps.game_version_id WHERE ps.id=?`, sid).
		Scan(&p.GameID, &p.VersionID, &p.GameVersion, &p.Status, &p.LastBeat, &profile, &p.SaveSchema, &p.Manifest)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && profile != s.Profile.ID) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !a.CanPlay(s, p.GameID) {
		return nil, ErrForbidden
	}
	return p, nil
}

// Heartbeat credits play time. Only time while the game was visible and not
// paused (active=true) counts, capped per beat so a sleeping tab adds nothing.
func (a *App) Heartbeat(s *Session, sid string, active bool) error {
	p, err := a.loadSession(s, sid)
	if err != nil {
		return err
	}
	if p.Status == "ended" {
		return ErrGone
	}
	if !a.tokens.touch(sid) {
		return ErrGone
	}
	ts := now()
	add := int64(0)
	if active && p.Status == "active" {
		add = min(max(ts-p.LastBeat, 0), heartbeatCap)
	}
	_, err = a.db.Exec("UPDATE play_sessions SET active_seconds=active_seconds+?, last_heartbeat_at=?, status='active', ended_at=NULL WHERE id=? AND status<>'ended'", add, ts, sid)
	return err
}

// EndPlay closes the session and revokes its file token.
func (a *App) EndPlay(s *Session, sid string, active bool, observed []string) error {
	p, err := a.loadSession(s, sid)
	if err != nil {
		return err
	}
	if p.Status != "ended" {
		ts := now()
		add := int64(0)
		if active && p.Status == "active" {
			add = min(max(ts-p.LastBeat, 0), heartbeatCap)
		}
		if _, err := a.db.Exec("UPDATE play_sessions SET active_seconds=active_seconds+?, last_heartbeat_at=?, ended_at=?, status='ended' WHERE id=?", add, ts, ts, sid); err != nil {
			return err
		}
	}
	a.tokens.revoke(func(t *playToken) bool { return t.SessionID == sid })
	if len(observed) > 0 {
		a.mergeObserved(p.GameID, observed)
	}
	return nil
}

var rpcMethods = map[string]bool{"score.submit": true, "save.set": true, "save.get": true, "save.list": true, "save.delete": true,
	"achievement.unlock": true, "achievement.list": true, "storage.sync": true}

func (a *App) mergeObserved(gameID string, methods []string) {
	var raw string
	if a.db.QueryRow("SELECT observed FROM games WHERE id=?", gameID).Scan(&raw) != nil {
		return
	}
	var cur []string
	json.Unmarshal([]byte(raw), &cur)
	set := map[string]bool{}
	for _, m := range cur {
		set[m] = true
	}
	changed := false
	for _, m := range methods {
		if (rpcMethods[m] || m == "init" || m == "input" || m == "lifecycle") && !set[m] {
			set[m], changed = true, true
			cur = append(cur, m)
		}
	}
	if changed {
		a.db.Exec("UPDATE games SET observed=? WHERE id=?", mustJSON(cur), gameID)
	}
}

// SweepSessions marks sessions without a recent heartbeat as abandoned. Their
// end time is the last heartbeat, so a crashed browser adds no play time.
func (a *App) SweepSessions(all bool) {
	cut := time.Now().Add(-sessionTimeout).Unix()
	if all {
		cut = now() + 1
	}
	a.db.Exec("UPDATE play_sessions SET status='abandoned', ended_at=last_heartbeat_at WHERE status='active' AND last_heartbeat_at<?", cut)
	a.tokens.prune()
}

var reSlot = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type SaveInfo struct {
	Slot          string `json:"slot"`
	Kind          string `json:"kind"`
	Size          int64  `json:"size"`
	SchemaVersion int    `json:"schemaVersion"`
	GameVersion   string `json:"gameVersion"`
	Compatible    bool   `json:"compatible"`
	UpdatedAt     int64  `json:"updatedAt"`
	Backups       int    `json:"backups"`
}

// RPC executes one SDK request on behalf of a play session. Every method is
// scoped to the session's own game and profile; ids are never taken from the client.
func (a *App) RPC(s *Session, sid, method string, params json.RawMessage) (any, error) {
	if !rpcMethods[method] {
		return nil, Invalid("unknown method %q", method)
	}
	p, err := a.loadSession(s, sid)
	if err != nil {
		return nil, err
	}
	if p.Status == "ended" {
		return nil, ErrGone
	}
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	pid := s.Profile.ID
	switch method {
	case "score.submit":
		var in struct {
			Value *float64 `json:"value"`
		}
		if json.Unmarshal(params, &in) != nil || in.Value == nil || *in.Value != float64(int64(*in.Value)) || *in.Value > 9e15 || *in.Value < -9e15 {
			return nil, Invalid("score must be an integer")
		}
		v := int64(*in.Value)
		var best sql.NullInt64
		a.db.QueryRow("SELECT MAX(value) FROM scores WHERE profile_id=? AND game_id=?", pid, p.GameID).Scan(&best)
		var n int
		a.db.QueryRow("SELECT COUNT(*) FROM scores WHERE session_id=?", sid).Scan(&n)
		if n >= 500 {
			// Keep the table bounded: a session that submits constantly only tracks its best.
			if _, err := a.db.Exec("UPDATE scores SET value=MAX(value,?), created_at=? WHERE id=(SELECT id FROM scores WHERE session_id=? ORDER BY value DESC LIMIT 1)", v, now(), sid); err != nil {
				return nil, err
			}
		} else if _, err := a.db.Exec("INSERT INTO scores(profile_id,game_id,session_id,value,created_at) VALUES(?,?,?,?,?)", pid, p.GameID, sid, v, now()); err != nil {
			return nil, err
		}
		a.db.Exec("UPDATE play_sessions SET score=MAX(COALESCE(score,?),?) WHERE id=?", v, v, sid)
		isBest := !best.Valid || v > best.Int64
		hi := v
		if !isBest {
			hi = best.Int64
		}
		return map[string]any{"value": v, "best": hi, "isBest": isBest}, nil

	case "save.set":
		var in struct {
			Slot string          `json:"slot"`
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(params, &in) != nil || !reSlot.MatchString(in.Slot) {
			return nil, Invalid("slot must be 1-64 characters: letters, digits, '_', '.', '-'")
		}
		switch in.Kind {
		case "":
			in.Kind = "manual"
		case "manual", "auto", "checkpoint":
		default:
			return nil, Invalid("kind must be manual, auto or checkpoint")
		}
		data := bytes.TrimSpace(in.Data)
		if len(data) == 0 || !json.Valid(data) {
			return nil, Invalid("data must be JSON-serializable")
		}
		if int64(len(data)) > a.Cfg.MaxSaveKB<<10 {
			return nil, fmt.Errorf("%w: a save is limited to %d KB", ErrTooLarge, a.Cfg.MaxSaveKB)
		}
		ts, err := a.writeSave(pid, p, in.Slot, in.Kind, data)
		if err != nil {
			return nil, err
		}
		return map[string]any{"slot": in.Slot, "updatedAt": ts * 1000}, nil

	case "save.get":
		var in struct {
			Slot       string `json:"slot"`
			AnyVersion bool   `json:"anyVersion"`
		}
		if json.Unmarshal(params, &in) != nil || !reSlot.MatchString(in.Slot) {
			return nil, Invalid("invalid slot")
		}
		var data []byte
		var kind, gv string
		var schema int
		var upd int64
		err := a.db.QueryRow("SELECT data,kind,schema_version,game_version,updated_at FROM saves WHERE profile_id=? AND game_id=? AND slot=? AND kind<>'legacy'", pid, p.GameID, in.Slot).
			Scan(&data, &kind, &schema, &gv, &upd)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if schema != p.SaveSchema && !in.AnyVersion {
			return nil, nil
		}
		return map[string]any{"slot": in.Slot, "data": json.RawMessage(data), "kind": kind, "schemaVersion": schema, "gameVersion": gv,
			"compatible": schema == p.SaveSchema, "updatedAt": upd * 1000}, nil

	case "save.list":
		list, err := a.ListSaves(pid, p.GameID, p.SaveSchema)
		if err != nil {
			return nil, err
		}
		for i := range list {
			list[i].UpdatedAt *= 1000
		}
		return list, nil

	case "save.delete":
		var in struct {
			Slot string `json:"slot"`
		}
		if json.Unmarshal(params, &in) != nil || !reSlot.MatchString(in.Slot) {
			return nil, Invalid("invalid slot")
		}
		ok, err := a.DeleteSave(pid, p.GameID, in.Slot)
		return map[string]any{"deleted": ok}, err

	case "achievement.unlock":
		var in struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(params, &in) != nil || !reAchievement.MatchString(in.ID) {
			return nil, Invalid("invalid achievement id")
		}
		title := in.ID
		var m Manifest
		if p.Manifest != "" && json.Unmarshal([]byte(p.Manifest), &m) == nil && len(m.Achievements) > 0 {
			found := false
			for _, d := range m.Achievements {
				if d.ID == in.ID {
					found, title = true, d.Title
				}
			}
			if !found {
				return nil, Invalid("achievement %q is not declared in game.json", in.ID)
			}
		} else {
			var n int
			a.db.QueryRow("SELECT COUNT(*) FROM achievements WHERE profile_id=? AND game_id=?", pid, p.GameID).Scan(&n)
			if n >= 200 {
				return nil, Invalid("achievement limit reached")
			}
		}
		res, err := a.db.Exec("INSERT OR IGNORE INTO achievements(profile_id,game_id,achievement_id,unlocked_at) VALUES(?,?,?,?)", pid, p.GameID, in.ID, now())
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		return map[string]any{"id": in.ID, "title": title, "new": n > 0}, nil

	case "achievement.list":
		rows, err := a.db.Query("SELECT achievement_id, unlocked_at FROM achievements WHERE profile_id=? AND game_id=? ORDER BY unlocked_at", pid, p.GameID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id string
			var at int64
			if err := rows.Scan(&id, &at); err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"id": id, "unlockedAt": at * 1000})
		}
		return out, rows.Err()

	case "storage.sync":
		// Compatibility Mode: persisted snapshot of the game's emulated localStorage.
		var in struct {
			Data map[string]string `json:"data"`
		}
		if json.Unmarshal(params, &in) != nil || in.Data == nil {
			return nil, Invalid("invalid storage snapshot")
		}
		data := []byte(mustJSON(in.Data))
		if int64(len(data)) > a.Cfg.MaxSaveKB<<10 {
			return nil, fmt.Errorf("%w: stored data is limited to %d KB", ErrTooLarge, a.Cfg.MaxSaveKB)
		}
		ts := now()
		_, err := a.db.Exec(`INSERT INTO saves(profile_id,game_id,slot,kind,data,size,schema_version,game_version,created_at,updated_at) VALUES(?,?,?,'legacy',?,?,0,?,?,?)
			ON CONFLICT(profile_id,game_id,slot) DO UPDATE SET data=excluded.data,size=excluded.size,game_version=excluded.game_version,updated_at=excluded.updated_at`,
			pid, p.GameID, legacySlot, data, len(data), p.GameVersion, ts, ts)
		return map[string]any{"ok": err == nil}, err
	}
	return nil, Invalid("unknown method")
}

func (a *App) writeSave(pid string, p *playSession, slot, kind string, data []byte) (int64, error) {
	ts := now()
	err := a.tx(func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRow("SELECT id FROM saves WHERE profile_id=? AND game_id=? AND slot=?", pid, p.GameID, slot).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			var n int
			tx.QueryRow("SELECT COUNT(*) FROM saves WHERE profile_id=? AND game_id=? AND kind<>'legacy'", pid, p.GameID).Scan(&n)
			if n >= maxSlots {
				return Invalid("save slot limit reached (%d slots per game)", maxSlots)
			}
			_, err = tx.Exec("INSERT INTO saves(profile_id,game_id,slot,kind,data,size,schema_version,game_version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
				pid, p.GameID, slot, kind, data, len(data), p.SaveSchema, p.GameVersion, ts, ts)
			return err
		}
		if err != nil {
			return err
		}
		// Keep a few previous states. Frequent autosaves are thinned to one backup per minute.
		var lastBackup int64
		tx.QueryRow("SELECT COALESCE(MAX(saved_at),0) FROM save_backups WHERE profile_id=? AND game_id=? AND slot=?", pid, p.GameID, slot).Scan(&lastBackup)
		if kind != "auto" || ts-lastBackup >= 60 {
			if err := backupSave(tx, id, ts); err != nil {
				return err
			}
		}
		_, err = tx.Exec("UPDATE saves SET kind=?,data=?,size=?,schema_version=?,game_version=?,updated_at=? WHERE id=?", kind, data, len(data), p.SaveSchema, p.GameVersion, ts, id)
		return err
	})
	return ts, err
}

func backupSave(tx *sql.Tx, saveID, ts int64) error {
	if _, err := tx.Exec(`INSERT INTO save_backups(profile_id,game_id,slot,kind,data,schema_version,game_version,saved_at)
		SELECT profile_id,game_id,slot,kind,data,schema_version,game_version,updated_at FROM saves WHERE id=?`, saveID); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM save_backups WHERE id IN (
		SELECT b.id FROM save_backups b JOIN saves s ON s.profile_id=b.profile_id AND s.game_id=b.game_id AND s.slot=b.slot
		WHERE s.id=? ORDER BY b.saved_at DESC, b.id DESC LIMIT -1 OFFSET ?)`, saveID, saveBackups)
	return err
}

// ListSaves lists a profile's save slots for a game.
func (a *App) ListSaves(profileID, gameID string, currentSchema int) ([]SaveInfo, error) {
	rows, err := a.db.Query(`SELECT s.slot,s.kind,s.size,s.schema_version,s.game_version,s.updated_at,
		(SELECT COUNT(*) FROM save_backups b WHERE b.profile_id=s.profile_id AND b.game_id=s.game_id AND b.slot=s.slot)
		FROM saves s WHERE s.profile_id=? AND s.game_id=? AND s.kind<>'legacy' ORDER BY s.updated_at DESC`, profileID, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SaveInfo{}
	for rows.Next() {
		var s SaveInfo
		if err := rows.Scan(&s.Slot, &s.Kind, &s.Size, &s.SchemaVersion, &s.GameVersion, &s.UpdatedAt, &s.Backups); err != nil {
			return nil, err
		}
		s.Compatible = s.SchemaVersion == currentSchema
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSave removes a slot, keeping its last state as a restorable backup.
func (a *App) DeleteSave(profileID, gameID, slot string) (bool, error) {
	deleted := false
	err := a.tx(func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRow("SELECT id FROM saves WHERE profile_id=? AND game_id=? AND slot=? AND kind<>'legacy'", profileID, gameID, slot).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := backupSave(tx, id, now()); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM saves WHERE id=?", id)
		deleted = err == nil
		return err
	})
	return deleted, err
}

// RestoreSaveBackup brings back the most recent backup of a slot. The current
// state (if any) becomes a backup itself, so the operation can be undone.
func (a *App) RestoreSaveBackup(profileID, gameID, slot string) error {
	return a.tx(func(tx *sql.Tx) error {
		var bid int64
		var kind, gv string
		var data []byte
		var schema int
		err := tx.QueryRow("SELECT id,kind,data,schema_version,game_version FROM save_backups WHERE profile_id=? AND game_id=? AND slot=? ORDER BY saved_at DESC, id DESC LIMIT 1", profileID, gameID, slot).
			Scan(&bid, &kind, &data, &schema, &gv)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		ts := now()
		if _, err := tx.Exec("DELETE FROM save_backups WHERE id=?", bid); err != nil {
			return err
		}
		var id int64
		if tx.QueryRow("SELECT id FROM saves WHERE profile_id=? AND game_id=? AND slot=?", profileID, gameID, slot).Scan(&id) == nil {
			if err := backupSave(tx, id, ts); err != nil {
				return err
			}
			_, err = tx.Exec("UPDATE saves SET kind=?,data=?,size=?,schema_version=?,game_version=?,updated_at=? WHERE id=?", kind, data, len(data), schema, gv, ts, id)
			return err
		}
		_, err = tx.Exec("INSERT INTO saves(profile_id,game_id,slot,kind,data,size,schema_version,game_version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
			profileID, gameID, slot, kind, data, len(data), schema, gv, ts, ts)
		return err
	})
}

// LegacyStorage returns the Compatibility Mode localStorage snapshot as JSON.
func (a *App) LegacyStorage(profileID, gameID string) []byte {
	var data []byte
	if a.db.QueryRow("SELECT data FROM saves WHERE profile_id=? AND game_id=? AND slot=? AND kind='legacy'", profileID, gameID, legacySlot).Scan(&data) != nil || !json.Valid(data) {
		return []byte("{}")
	}
	return data
}

type AchievementState struct {
	AchievementDef
	UnlockedAt int64
}

type GameStats struct {
	TotalSeconds int64
	HighScore    *int64
	Sessions     int
	LastPlayed   int64
	Saves        []SaveInfo
	Achievements []AchievementState
	Unlocked     int
}

// Stats returns one profile's statistics for a game.
func (a *App) Stats(profileID string, g *Game) (*GameStats, error) {
	st := &GameStats{}
	if err := a.db.QueryRow("SELECT COALESCE(SUM(active_seconds),0), COUNT(*), COALESCE(MAX(started_at),0) FROM play_sessions WHERE profile_id=? AND game_id=?", profileID, g.ID).
		Scan(&st.TotalSeconds, &st.Sessions, &st.LastPlayed); err != nil {
		return nil, err
	}
	var hs sql.NullInt64
	a.db.QueryRow("SELECT MAX(value) FROM scores WHERE profile_id=? AND game_id=?", profileID, g.ID).Scan(&hs)
	if hs.Valid {
		st.HighScore = &hs.Int64
	}
	var err error
	if st.Saves, err = a.ListSaves(profileID, g.ID, g.SaveSchemaVersion); err != nil {
		return nil, err
	}
	unlocked := map[string]int64{}
	rows, err := a.db.Query("SELECT achievement_id, unlocked_at FROM achievements WHERE profile_id=? AND game_id=?", profileID, g.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at int64
		rows.Scan(&id, &at)
		unlocked[id] = at
	}
	st.Unlocked = len(unlocked)
	if m := a.GameManifest(g); m != nil {
		for _, d := range m.Achievements {
			st.Achievements = append(st.Achievements, AchievementState{d, unlocked[d.ID]})
			delete(unlocked, d.ID)
		}
	}
	for id, at := range unlocked {
		st.Achievements = append(st.Achievements, AchievementState{AchievementDef{ID: id, Title: id}, at})
	}
	return st, nil
}

type HistoryEntry struct {
	SessionID   string
	GameID      string
	GameTitle   string
	GameVersion string
	ProfileID   string
	ProfileName string
	ProfileKind string
	StartedAt   int64
	EndedAt     int64
	Seconds     int64
	Score       *int64
	Status      string
}

// History lists play sessions, newest first. profileID "" means all profiles
// (owner view, including guests).
func (a *App) History(profileID string, limit, offset int) ([]HistoryEntry, error) {
	q := `SELECT ps.id, ps.game_id, g.title, ps.game_version, p.id, p.name, p.kind, ps.started_at, COALESCE(ps.ended_at,0), ps.active_seconds, ps.score, ps.status
		FROM play_sessions ps JOIN games g ON g.id=ps.game_id JOIN profiles p ON p.id=ps.profile_id`
	args := []any{}
	if profileID != "" {
		q += " WHERE ps.profile_id=?"
		args = append(args, profileID)
	}
	q += " ORDER BY ps.started_at DESC, ps.rowid DESC LIMIT ? OFFSET ?"
	rows, err := a.db.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		var h HistoryEntry
		var sc sql.NullInt64
		if err := rows.Scan(&h.SessionID, &h.GameID, &h.GameTitle, &h.GameVersion, &h.ProfileID, &h.ProfileName, &h.ProfileKind, &h.StartedAt, &h.EndedAt, &h.Seconds, &sc, &h.Status); err != nil {
			return nil, err
		}
		if sc.Valid {
			h.Score = &sc.Int64
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ---- controller mappings ----

// ControllerMappings returns all mappings of a profile as
// {"<gameID or ”>": {"<controller id>": mapping}}.
func (a *App) ControllerMappings(profileID string) (map[string]map[string]json.RawMessage, error) {
	rows, err := a.db.Query("SELECT game_id, controller_id, mapping FROM controller_mappings WHERE profile_id=?", profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]json.RawMessage{}
	for rows.Next() {
		var gid, cid, m string
		if err := rows.Scan(&gid, &cid, &m); err != nil {
			return nil, err
		}
		if out[gid] == nil {
			out[gid] = map[string]json.RawMessage{}
		}
		out[gid][cid] = json.RawMessage(m)
	}
	return out, rows.Err()
}

// SetControllerMapping stores (or with empty mapping, removes) a mapping.
func (a *App) SetControllerMapping(profileID, gameID, controllerID string, mapping json.RawMessage) error {
	if controllerID == "" || len(controllerID) > 200 || len(mapping) > 8<<10 {
		return Invalid("invalid controller mapping")
	}
	if gameID != "" {
		var n int
		if !validID(gameID) || a.db.QueryRow("SELECT COUNT(*) FROM games WHERE id=?", gameID).Scan(&n) != nil || n == 0 {
			return ErrNotFound
		}
	}
	if len(bytes.TrimSpace(mapping)) == 0 || string(bytes.TrimSpace(mapping)) == "null" {
		_, err := a.db.Exec("DELETE FROM controller_mappings WHERE profile_id=? AND game_id=? AND controller_id=?", profileID, gameID, controllerID)
		return err
	}
	var probe map[string]any
	if json.Unmarshal(mapping, &probe) != nil {
		return Invalid("mapping must be a JSON object")
	}
	_, err := a.db.Exec(`INSERT INTO controller_mappings(profile_id,game_id,controller_id,mapping,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(profile_id,game_id,controller_id) DO UPDATE SET mapping=excluded.mapping, updated_at=excluded.updated_at`, profileID, gameID, controllerID, string(mapping), now())
	return err
}
