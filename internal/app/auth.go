package app

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	pbkdfIter       = 600_000
	ownerSessionTTL = 30 * 24 * time.Hour
	guestSessionTTL = 30 * 24 * time.Hour
)

type Profile struct {
	ID           string
	Kind         string // owner | local | guest
	Name         string
	Color        string
	InvitationID string
	CreatedAt    int64
}

// Session is an authenticated browser session.
type Session struct {
	tokenHash    string
	Role         string // owner | guest
	Profile      Profile
	InvitationID string
	GuestGameID  string // the single game a guest may access
	CSRF         string
	ExpiresAt    int64
}

func (s *Session) IsOwner() bool { return s != nil && s.Role == "owner" }

func hashPassword(pw string) string {
	salt := randBytes(16)
	dk, _ := pbkdf2.Key(sha256.New, pw, salt, pbkdfIter, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdfIter, hex.EncodeToString(salt), hex.EncodeToString(dk))
}

func verifyPassword(stored, pw string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(p[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := hex.DecodeString(p[2])
	want, err2 := hex.DecodeString(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	dk, _ := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return subtle.ConstantTimeCompare(dk, want) == 1
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

func (a *App) hmacHex(purpose, v string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(purpose + ":" + v))
	return hex.EncodeToString(m.Sum(nil))
}

func cleanName(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

func (a *App) SetupDone() bool {
	v, _ := a.Setting("owner_password_hash")
	return v != ""
}

// SetupToken is printed to the console on first run. It is required when the
// setup request does not come from the local machine.
func (a *App) SetupToken() string { return a.setupToken }

// Setup creates the owner. It can only succeed once.
func (a *App) Setup(name, password, token string, local bool) (string, error) {
	name = cleanName(name, 40)
	if name == "" {
		return "", Invalid("enter a player name")
	}
	if utf8.RuneCountInString(password) < 8 {
		return "", Invalid("password must be at least 8 characters")
	}
	if !local && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(a.setupToken)) != 1 {
		return "", fmt.Errorf("%w: the setup code is wrong (it is printed in the server console)", ErrForbidden)
	}
	hash := hashPassword(password)
	pid := NewID(10)
	err := a.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM settings WHERE key='owner_password_hash'").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: setup already completed", ErrConflict)
		}
		if _, err := tx.Exec("INSERT INTO settings(key,value) VALUES('owner_password_hash',?)", hash); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO profiles(id,kind,name,color,created_at) VALUES(?,?,?,?,?)", pid, "owner", name, "", now())
		return err
	})
	if err != nil {
		return "", err
	}
	a.setupToken = ""
	return a.newSession("owner", pid, "", ownerSessionTTL)
}

func (a *App) newSession(role, profileID, invitationID string, ttl time.Duration) (string, error) {
	token := NewID(32)
	var inv any
	if invitationID != "" {
		inv = invitationID
	}
	_, err := a.db.Exec("INSERT INTO auth_sessions(token_hash,role,profile_id,invitation_id,csrf,created_at,expires_at) VALUES(?,?,?,?,?,?,?)",
		hashToken(token), role, profileID, inv, NewID(20), now(), time.Now().Add(ttl).Unix())
	return token, err
}

// Login verifies the owner password. Failures are rate limited per client.
func (a *App) Login(password, ip string) (string, error) {
	key := "login:" + ip
	if a.limiter.blocked(key, 5) {
		return "", ErrRateLimit
	}
	stored, err := a.Setting("owner_password_hash")
	if err != nil {
		return "", err
	}
	if stored == "" || !verifyPassword(stored, password) {
		a.limiter.fail(key, 5*time.Minute)
		return "", fmt.Errorf("%w: wrong password", ErrForbidden)
	}
	a.limiter.clear(key)
	var pid string
	if err := a.db.QueryRow("SELECT id FROM profiles WHERE kind='owner' LIMIT 1").Scan(&pid); err != nil {
		return "", err
	}
	if last, _ := a.Setting("last_profile"); last != "" {
		var k string
		if a.db.QueryRow("SELECT kind FROM profiles WHERE id=?", last).Scan(&k) == nil && k != "guest" {
			pid = last
		}
	}
	return a.newSession("owner", pid, "", ownerSessionTTL)
}

// Authenticate resolves a session cookie. Guest sessions are re-validated
// against their invitation on every request so revocation is immediate.
func (a *App) Authenticate(token string) (*Session, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	s := &Session{tokenHash: hashToken(token)}
	var inv, pinv sql.NullString
	err := a.db.QueryRow(`SELECT s.role, s.invitation_id, s.csrf, s.expires_at, p.id, p.kind, p.name, p.color, p.invitation_id, p.created_at
		FROM auth_sessions s JOIN profiles p ON p.id=s.profile_id WHERE s.token_hash=?`, s.tokenHash).
		Scan(&s.Role, &inv, &s.CSRF, &s.ExpiresAt, &s.Profile.ID, &s.Profile.Kind, &s.Profile.Name, &s.Profile.Color, &pinv, &s.Profile.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.InvitationID, s.Profile.InvitationID = inv.String, pinv.String
	if s.ExpiresAt <= now() {
		a.db.Exec("DELETE FROM auth_sessions WHERE token_hash=?", s.tokenHash)
		return nil, ErrNotFound
	}
	switch s.Role {
	case "owner":
		if s.Profile.Kind == "guest" {
			return nil, ErrNotFound
		}
	case "guest":
		var revoked sql.NullInt64
		var exp int64
		err := a.db.QueryRow("SELECT game_id, revoked_at, expires_at FROM invitations WHERE id=?", s.InvitationID).Scan(&s.GuestGameID, &revoked, &exp)
		if err != nil || revoked.Valid || exp <= now() || s.Profile.Kind != "guest" || s.Profile.InvitationID != s.InvitationID {
			a.db.Exec("DELETE FROM auth_sessions WHERE token_hash=?", s.tokenHash)
			return nil, ErrNotFound
		}
	default:
		return nil, ErrNotFound
	}
	return s, nil
}

func (a *App) Logout(s *Session) {
	if s != nil {
		a.db.Exec("DELETE FROM auth_sessions WHERE token_hash=?", s.tokenHash)
		a.tokens.revoke(func(t *playToken) bool { return t.AuthHash == s.tokenHash })
	}
}

// ChangePassword updates the owner password and signs out other owner sessions.
func (a *App) ChangePassword(s *Session, current, next string) error {
	stored, err := a.Setting("owner_password_hash")
	if err != nil {
		return err
	}
	if !verifyPassword(stored, current) {
		return fmt.Errorf("%w: current password is wrong", ErrForbidden)
	}
	if utf8.RuneCountInString(next) < 8 {
		return Invalid("password must be at least 8 characters")
	}
	if err := a.SetSetting("owner_password_hash", hashPassword(next)); err != nil {
		return err
	}
	_, err = a.db.Exec("DELETE FROM auth_sessions WHERE role='owner' AND token_hash<>?", s.tokenHash)
	return err
}

// ResetOwnerPassword replaces the owner password without knowing the old one
// and signs every owner session out. It is reachable only from the command
// line, i.e. by someone who already controls the data directory.
func (a *App) ResetOwnerPassword(next string) error {
	if !a.SetupDone() {
		return Invalid("no owner account exists yet; open FlyArcade in a browser to create it")
	}
	if utf8.RuneCountInString(next) < 8 {
		return Invalid("password must be at least 8 characters")
	}
	if err := a.SetSetting("owner_password_hash", hashPassword(next)); err != nil {
		return err
	}
	_, err := a.db.Exec("DELETE FROM auth_sessions WHERE role='owner'")
	return err
}

// CanPlay is the single authorization check for game access.
func (a *App) CanPlay(s *Session, gameID string) bool {
	if s == nil {
		return false
	}
	if s.Role == "owner" {
		return true
	}
	return s.Role == "guest" && s.GuestGameID != "" && s.GuestGameID == gameID
}

// ---- player profiles ----

func (a *App) ListProfiles(kinds ...string) ([]Profile, error) {
	q := "SELECT id,kind,name,color,COALESCE(invitation_id,''),created_at FROM profiles"
	args := []any{}
	if len(kinds) > 0 {
		q += " WHERE kind IN (?" + strings.Repeat(",?", len(kinds)-1) + ")"
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	rows, err := a.db.Query(q+" ORDER BY CASE kind WHEN 'owner' THEN 0 WHEN 'local' THEN 1 ELSE 2 END, created_at", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		if err := rows.Scan(&p.ID, &p.Kind, &p.Name, &p.Color, &p.InvitationID, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (a *App) CreateProfile(name string) (string, error) {
	name = cleanName(name, 40)
	if name == "" {
		return "", Invalid("enter a profile name")
	}
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM profiles WHERE kind IN ('owner','local')").Scan(&n)
	if n >= 20 {
		return "", Invalid("profile limit reached")
	}
	id := NewID(10)
	_, err := a.db.Exec("INSERT INTO profiles(id,kind,name,color,created_at) VALUES(?,?,?,?,?)", id, "local", name, "", now())
	return id, err
}

func (a *App) RenameProfile(id, name string) error {
	name = cleanName(name, 40)
	if name == "" {
		return Invalid("enter a profile name")
	}
	res, err := a.db.Exec("UPDATE profiles SET name=? WHERE id=?", name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteProfile removes a local or guest profile with its saves and history.
// The owner profile cannot be deleted.
func (a *App) DeleteProfile(s *Session, id string) error {
	if id == s.Profile.ID {
		return Invalid("switch to another profile before deleting this one")
	}
	res, err := a.db.Exec("DELETE FROM profiles WHERE id=? AND kind<>'owner'", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	a.tokens.revoke(func(t *playToken) bool { return t.ProfileID == id })
	return nil
}

// SwitchProfile changes the active player of an owner session.
func (a *App) SwitchProfile(s *Session, id string) error {
	var kind string
	if err := a.db.QueryRow("SELECT kind FROM profiles WHERE id=?", id).Scan(&kind); err != nil {
		return ErrNotFound
	}
	if kind == "guest" {
		return ErrForbidden
	}
	if _, err := a.db.Exec("UPDATE auth_sessions SET profile_id=? WHERE token_hash=?", id, s.tokenHash); err != nil {
		return err
	}
	a.tokens.revoke(func(t *playToken) bool { return t.AuthHash == s.tokenHash })
	return a.SetSetting("last_profile", id)
}

// PurgeExpired removes expired browser sessions.
func (a *App) PurgeExpired() {
	a.db.Exec("DELETE FROM auth_sessions WHERE expires_at<=?", now())
}
