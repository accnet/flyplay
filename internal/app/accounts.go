package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

const minPassword = 10

// User is an account: the owner or a member.
type User struct {
	ID          string
	Email       string // empty only for an owner created before accounts existed
	Name        string // display name of the account's own profile
	Role        string // owner | member
	ProfileID   string
	HasPassword bool
	GoogleEmail string // set while a Google account is connected
	HasGoogle   bool
	CreatedAt   int64
}

// AccountSession is one signed-in browser of an account.
type AccountSession struct {
	ID        string
	Method    string // password | google
	UserAgent string
	CreatedAt int64
	LastSeen  int64
	Current   bool
}

// GoogleIdentity is what a verified Google sign-in tells us.
type GoogleIdentity struct {
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
}

func cleanEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || len(s) > 254 || !strings.Contains(s[strings.LastIndex(s, "@")+1:], ".") {
		return "", Invalid("enter a valid email address")
	}
	return s, nil
}

func checkPassword(pw string) error {
	if utf8.RuneCountInString(pw) < minPassword {
		return Invalid("password must be at least 10 characters")
	}
	if len(pw) > 1024 {
		return Invalid("password is too long")
	}
	return nil
}

const userCols = `u.id, COALESCE(u.email,''), p.name, u.role, u.profile_id, u.password_hash<>'', u.google_email, u.google_sub IS NOT NULL, u.created_at`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	err := sc.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.ProfileID, &u.HasPassword, &u.GoogleEmail, &u.HasGoogle, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (a *App) userByID(id string) (*User, error) {
	return scanUser(a.db.QueryRow("SELECT "+userCols+" FROM users u JOIN profiles p ON p.id=u.profile_id WHERE u.id=?", id))
}

// ---- registration policy ----

// RegistrationOpen reports whether people may create member accounts.
// It is off until the owner turns it on.
func (a *App) RegistrationOpen() bool { return a.SettingOr("registration", "closed") == "open" }

func (a *App) SetRegistration(open bool) error {
	v := "closed"
	if open {
		v = "open"
	}
	return a.SetSetting("registration", v)
}

func (a *App) GoogleEnabled() bool {
	return a.Cfg.GoogleClientID != "" && a.Cfg.GoogleClientSecret != ""
}

func (a *App) canRegister(ip string) error {
	if !a.SetupDone() {
		return fmt.Errorf("%w: this console has not been set up yet", ErrForbidden)
	}
	if !a.RegistrationOpen() {
		return fmt.Errorf("%w: new accounts are turned off on this console; ask the owner to open registration", ErrForbidden)
	}
	if a.limiter.blocked("register:"+ip, 5) {
		return ErrRateLimit
	}
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	if n >= 200 {
		return Invalid("the account limit of this console is reached")
	}
	return nil
}

func (a *App) createMember(name, email, hash string, g *GoogleIdentity) (uid, pid string, err error) {
	uid, pid = NewID(10), NewID(10)
	err = a.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM users WHERE email=?", email).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: an account with this email already exists; sign in instead", ErrConflict)
		}
		if _, err := tx.Exec("INSERT INTO profiles(id,kind,name,color,created_at) VALUES(?,?,?,?,?)", pid, "local", name, "", now()); err != nil {
			return err
		}
		var sub any
		gmail := ""
		if g != nil {
			sub, gmail = g.Sub, g.Email
		}
		_, err := tx.Exec("INSERT INTO users(id,email,password_hash,google_sub,google_email,role,profile_id,created_at) VALUES(?,?,?,?,?,?,?,?)",
			uid, email, hash, sub, gmail, "member", pid, now())
		return err
	})
	return
}

// Register creates a member account with email and password.
func (a *App) Register(name, email, password, ip string) (string, error) {
	if err := a.canRegister(ip); err != nil {
		return "", err
	}
	name = cleanName(name, 40)
	if name == "" {
		return "", Invalid("enter a display name")
	}
	email, err := cleanEmail(email)
	if err != nil {
		return "", err
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	uid, pid, err := a.createMember(name, email, hashPassword(password), nil)
	if err != nil {
		return "", err
	}
	a.limiter.fail("register:"+ip, time.Hour)
	return a.newSession("member", pid, "", uid, "password", accountSessionTTL)
}

// a hash nobody knows the password of: keeps timing equal for unknown emails.
var dummyHash = hashPassword(NewID(16))

// Login verifies email and password. Failures are rate limited per client.
func (a *App) Login(email, password, ip string) (string, error) {
	key := "login:" + ip
	if a.limiter.blocked(key, 5) {
		return "", ErrRateLimit
	}
	bad := func() (string, error) {
		a.limiter.fail(key, 5*time.Minute)
		return "", fmt.Errorf("%w: wrong email or password", ErrForbidden)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	var uid, hash, role, pid string
	err := a.db.QueryRow("SELECT id,password_hash,role,profile_id FROM users WHERE email=?", email).Scan(&uid, &hash, &role, &pid)
	if errors.Is(err, sql.ErrNoRows) {
		// An owner from before accounts existed has no email yet: the address
		// typed together with the correct owner password becomes theirs.
		err = a.db.QueryRow("SELECT id,password_hash,role,profile_id FROM users WHERE role='owner' AND email IS NULL").Scan(&uid, &hash, &role, &pid)
		if err == nil {
			clean, cerr := cleanEmail(email)
			if cerr != nil || !verifyPassword(hash, password) {
				return bad()
			}
			if _, err := a.db.Exec("UPDATE users SET email=? WHERE id=? AND email IS NULL", clean, uid); err != nil {
				return "", err
			}
		} else {
			verifyPassword(dummyHash, password)
			return bad()
		}
	} else if err != nil {
		return "", err
	} else if hash == "" || !verifyPassword(hash, password) {
		if hash == "" {
			verifyPassword(dummyHash, password)
		}
		return bad()
	}
	a.limiter.clear(key)
	return a.sessionFor(uid, role, pid, "password")
}

func (a *App) sessionFor(uid, role, pid, method string) (string, error) {
	if role == "owner" {
		// The owner resumes as the player they last switched to.
		if last, _ := a.Setting("last_profile"); last != "" {
			var k string
			var member int
			a.db.QueryRow("SELECT COUNT(*) FROM users WHERE profile_id=? AND role='member'", last).Scan(&member)
			if a.db.QueryRow("SELECT kind FROM profiles WHERE id=?", last).Scan(&k) == nil && k != "guest" && member == 0 {
				pid = last
			}
		}
	}
	return a.newSession(role, pid, "", uid, method, accountSessionTTL)
}

// GoogleLogin signs in with a verified Google identity, creating a member
// account when registration is open. It never merges into an existing
// email-and-password account: that link is made from the Account page, by
// someone who is already signed in.
func (a *App) GoogleLogin(g GoogleIdentity, ip string) (string, error) {
	if g.Sub == "" || !g.EmailVerified {
		return "", fmt.Errorf("%w: Google did not confirm this email address", ErrForbidden)
	}
	var uid, role, pid string
	err := a.db.QueryRow("SELECT id,role,profile_id FROM users WHERE google_sub=?", g.Sub).Scan(&uid, &role, &pid)
	if err == nil {
		return a.sessionFor(uid, role, pid, "google")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	email, err := cleanEmail(g.Email)
	if err != nil {
		return "", err
	}
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM users WHERE email=?", email).Scan(&n)
	if n > 0 {
		return "", fmt.Errorf("%w: an account with this email already exists; sign in with your password, then connect Google on the Account page", ErrConflict)
	}
	if err := a.canRegister(ip); err != nil {
		return "", err
	}
	name := cleanName(g.Name, 40)
	if name == "" {
		name = cleanName(email[:strings.Index(email, "@")], 40)
	}
	uid, pid, err = a.createMember(name, email, "", &g)
	if err != nil {
		return "", err
	}
	a.limiter.fail("register:"+ip, time.Hour)
	return a.newSession("member", pid, "", uid, "google", accountSessionTTL)
}

// LinkGoogle connects a Google identity to the signed-in account.
func (a *App) LinkGoogle(s *Session, g GoogleIdentity) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	if g.Sub == "" || !g.EmailVerified {
		return fmt.Errorf("%w: Google did not confirm this email address", ErrForbidden)
	}
	var other string
	if a.db.QueryRow("SELECT id FROM users WHERE google_sub=?", g.Sub).Scan(&other) == nil && other != s.User.ID {
		return fmt.Errorf("%w: that Google account is already connected to another account here", ErrConflict)
	}
	_, err := a.db.Exec("UPDATE users SET google_sub=?, google_email=? WHERE id=?", g.Sub, strings.ToLower(g.Email), s.User.ID)
	return err
}

// UnlinkGoogle disconnects Google. A password must exist, or nobody could sign in.
func (a *App) UnlinkGoogle(s *Session) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	if !s.User.HasPassword {
		return Invalid("set a password first, otherwise you could not sign in any more")
	}
	if _, err := a.db.Exec("UPDATE users SET google_sub=NULL, google_email='' WHERE id=?", s.User.ID); err != nil {
		return err
	}
	_, err := a.db.Exec("DELETE FROM auth_sessions WHERE user_id=? AND method='google' AND token_hash<>?", s.User.ID, s.tokenHash)
	return err
}

// UpdateAccount changes display name and email. A new email needs the current
// password when the account has one.
func (a *App) UpdateAccount(s *Session, name, email, currentPassword string) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	name = cleanName(name, 40)
	if name == "" {
		return Invalid("enter a display name")
	}
	email, err := cleanEmail(email)
	if err != nil {
		return err
	}
	return a.tx(func(tx *sql.Tx) error {
		if email != s.User.Email {
			var hash string
			if err := tx.QueryRow("SELECT password_hash FROM users WHERE id=?", s.User.ID).Scan(&hash); err != nil {
				return err
			}
			if hash != "" && !verifyPassword(hash, currentPassword) {
				return fmt.Errorf("%w: enter your current password to change the email address", ErrForbidden)
			}
			var n int
			tx.QueryRow("SELECT COUNT(*) FROM users WHERE email=? AND id<>?", email, s.User.ID).Scan(&n)
			if n > 0 {
				return fmt.Errorf("%w: another account already uses this email", ErrConflict)
			}
			if _, err := tx.Exec("UPDATE users SET email=? WHERE id=?", email, s.User.ID); err != nil {
				return err
			}
		}
		_, err := tx.Exec("UPDATE profiles SET name=? WHERE id=?", name, s.User.ProfileID)
		return err
	})
}

// ChangePassword sets a new password and signs the account out everywhere
// else. An account that only has Google sign-in sets its first password
// without a current one.
func (a *App) ChangePassword(s *Session, current, next string) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	var hash string
	if err := a.db.QueryRow("SELECT password_hash FROM users WHERE id=?", s.User.ID).Scan(&hash); err != nil {
		return err
	}
	if hash != "" && !verifyPassword(hash, current) {
		return fmt.Errorf("%w: current password is wrong", ErrForbidden)
	}
	if err := checkPassword(next); err != nil {
		return err
	}
	if _, err := a.db.Exec("UPDATE users SET password_hash=? WHERE id=?", hashPassword(next), s.User.ID); err != nil {
		return err
	}
	return a.dropSessions("user_id=? AND token_hash<>?", s.User.ID, s.tokenHash)
}

// dropSessions deletes browser sessions and the play tokens that hang off them.
func (a *App) dropSessions(where string, args ...any) error {
	rows, err := a.db.Query("SELECT token_hash FROM auth_sessions WHERE "+where, args...)
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil {
			gone[h] = true
		}
	}
	rows.Close()
	if _, err := a.db.Exec("DELETE FROM auth_sessions WHERE "+where, args...); err != nil {
		return err
	}
	a.tokens.revoke(func(t *playToken) bool { return gone[t.AuthHash] })
	return nil
}

// ResetOwnerPassword replaces the owner password without knowing the old one
// and signs every owner session out. It is reachable only from the command
// line, i.e. by someone who already controls the data directory.
func (a *App) ResetOwnerPassword(next string) error {
	var uid string
	if err := a.db.QueryRow("SELECT id FROM users WHERE role='owner'").Scan(&uid); err != nil {
		return Invalid("no owner account exists yet; open FlyPlay in a browser to create it")
	}
	if err := checkPassword(next); err != nil {
		return err
	}
	if _, err := a.db.Exec("UPDATE users SET password_hash=? WHERE id=?", hashPassword(next), uid); err != nil {
		return err
	}
	return a.dropSessions("user_id=?", uid)
}

// TagSession records the browser a new session belongs to, for the device list.
func (a *App) TagSession(token, userAgent string) {
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	a.db.Exec("UPDATE auth_sessions SET user_agent=? WHERE token_hash=?", userAgent, hashToken(token))
}

func (a *App) ListSessions(s *Session) ([]AccountSession, error) {
	if !s.HasAccount() {
		return nil, ErrForbidden
	}
	rows, err := a.db.Query("SELECT id,method,user_agent,created_at,last_seen_at,token_hash FROM auth_sessions WHERE user_id=? AND expires_at>? ORDER BY last_seen_at DESC", s.User.ID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccountSession
	for rows.Next() {
		var x AccountSession
		var h string
		if err := rows.Scan(&x.ID, &x.Method, &x.UserAgent, &x.CreatedAt, &x.LastSeen, &h); err != nil {
			return nil, err
		}
		x.Current = h == s.tokenHash
		out = append(out, x)
	}
	return out, rows.Err()
}

// RevokeSession signs out one other browser of the same account.
func (a *App) RevokeSession(s *Session, id string) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM auth_sessions WHERE id=? AND user_id=? AND token_hash<>?", id, s.User.ID, s.tokenHash).Scan(&n)
	if n == 0 {
		return ErrNotFound
	}
	return a.dropSessions("id=? AND user_id=?", id, s.User.ID)
}

func (a *App) RevokeOtherSessions(s *Session) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	return a.dropSessions("user_id=? AND token_hash<>?", s.User.ID, s.tokenHash)
}

// DeleteAccount removes a member account with its saves, scores and history.
// The owner account cannot be deleted: the console would have no manager.
func (a *App) DeleteAccount(s *Session, confirmEmail string) error {
	if !s.HasAccount() {
		return ErrForbidden
	}
	if s.User.Role == "owner" {
		return Invalid("the owner account cannot be deleted")
	}
	if strings.ToLower(strings.TrimSpace(confirmEmail)) != s.User.Email {
		return Invalid("type your email address to confirm")
	}
	return a.removeMember(s.User.ID)
}

func (a *App) removeMember(uid string) error {
	var pid string
	if err := a.db.QueryRow("SELECT profile_id FROM users WHERE id=? AND role='member'", uid).Scan(&pid); err != nil {
		return ErrNotFound
	}
	if err := a.dropSessions("user_id=?", uid); err != nil {
		return err
	}
	a.tokens.revoke(func(t *playToken) bool { return t.ProfileID == pid })
	// The profile owns saves, scores, history and the user row (cascade).
	_, err := a.db.Exec("DELETE FROM profiles WHERE id=?", pid)
	return err
}

// ---- owner: manage accounts ----

func (a *App) ListUsers() ([]*User, error) {
	rows, err := a.db.Query("SELECT " + userCols + " FROM users u JOIN profiles p ON p.id=u.profile_id ORDER BY CASE u.role WHEN 'owner' THEN 0 ELSE 1 END, u.created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RemoveUser lets the owner delete a member account.
func (a *App) RemoveUser(s *Session, uid string) error {
	if !s.IsOwner() {
		return ErrForbidden
	}
	return a.removeMember(uid)
}

// SetUserPassword lets the owner give a member a new password (there is no
// email reset). The member is signed out everywhere.
func (a *App) SetUserPassword(s *Session, uid, next string) error {
	if !s.IsOwner() {
		return ErrForbidden
	}
	if err := checkPassword(next); err != nil {
		return err
	}
	res, err := a.db.Exec("UPDATE users SET password_hash=? WHERE id=? AND role='member'", hashPassword(next), uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return a.dropSessions("user_id=?", uid)
}

// OwnerNeedsEmail is true for a console upgraded from a version without
// accounts, until the owner has signed in once with an email address.
func (a *App) OwnerNeedsEmail() bool {
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM users WHERE role='owner' AND email IS NULL").Scan(&n)
	return n > 0
}
