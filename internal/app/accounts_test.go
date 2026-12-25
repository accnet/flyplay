package app

import (
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"testing"

	"flyplay"
)

func member(t *testing.T, a *App, name, email string) *Session {
	t.Helper()
	tok, err := a.Register(name, email, "member-pass-1", "9.9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Authenticate(tok)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegistrationPolicyAndLogin(t *testing.T) {
	a := testApp(t)
	if _, err := a.Register("Early", "early@example.com", "member-pass-1", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("registration before setup: %v", err)
	}
	o := owner(t, a)
	if o.User == nil || o.User.Role != "owner" || o.User.Email != "owner@example.com" || !o.User.HasPassword {
		t.Fatalf("owner user: %+v", o.User)
	}
	// Closed by default.
	if _, err := a.Register("Mai", "mai@example.com", "member-pass-1", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("registration while closed: %v", err)
	}
	if err := a.SetRegistration(true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][3]string{{"", "x@example.com", "member-pass-1"}, {"X", "not-an-email", "member-pass-1"}, {"X", "x@localhost", "member-pass-1"}, {"X", "x@example.com", "short"}} {
		if _, err := a.Register(bad[0], bad[1], bad[2], "1.1.1.1"); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %v: %v", bad, err)
		}
	}
	m := member(t, a, "Mai", "  Mai@Example.com ")
	if m.Role != "member" || m.IsOwner() || m.User.Email != "mai@example.com" || m.Profile.ID != m.User.ProfileID || m.Profile.Name != "Mai" {
		t.Fatalf("member session: %+v %+v", m, m.User)
	}
	if _, err := a.Register("Copy", "mai@example.com", "member-pass-2", "1.1.1.1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate email: %v", err)
	}
	if _, err := a.Register("Owner2", "OWNER@example.com", "member-pass-2", "1.1.1.1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("owner email reused: %v", err)
	}
	if _, err := a.Login("MAI@example.com", "member-pass-1", "1.1.1.1"); err != nil {
		t.Fatalf("member login: %v", err)
	}
	if _, err := a.Login("mai@example.com", "password-123", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member login with the owner password: %v", err)
	}
	if _, err := a.Login("nobody@example.com", "member-pass-1", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown email: %v", err)
	}
	// A member may play but is not the owner; the owner cannot switch into a member's profile.
	if !a.CanPlay(m, "any") {
		t.Fatal("member cannot play")
	}
	if err := a.SwitchProfile(o, m.Profile.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner switched into a member profile: %v", err)
	}
	if err := a.DeleteProfile(o, m.Profile.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member profile deleted as a local profile: %v", err)
	}
	if err := a.SwitchProfile(m, o.Profile.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member switched profile: %v", err)
	}
	// Per-address sign-up limit.
	for i := 0; i < 5; i++ {
		if _, err := a.Register("Bot", "bot"+string(rune('a'+i))+"@example.com", "member-pass-1", "7.7.7.7"); err != nil {
			t.Fatalf("sign-up %d: %v", i, err)
		}
	}
	if _, err := a.Register("Bot", "bot-y@example.com", "member-pass-1", "7.7.7.7"); !errors.Is(err, ErrRateLimit) {
		t.Fatalf("sign-up flood not limited: %v", err)
	}
}

func TestAccountManagement(t *testing.T) {
	a := testApp(t)
	o := owner(t, a)
	a.SetRegistration(true)
	m := member(t, a, "Mai", "mai@example.com")
	other := member(t, a, "Tam", "tam@example.com")

	// Profile: name freely, email only with the current password, never someone else's.
	if err := a.UpdateAccount(m, "Mai N", "mai@example.com", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateAccount(m, "Mai N", "new@example.com", "wrong-password"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("email changed without password: %v", err)
	}
	if err := a.UpdateAccount(m, "Mai N", "tam@example.com", "member-pass-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("took another account's email: %v", err)
	}
	if err := a.UpdateAccount(m, "Mai N", "new@example.com", "member-pass-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Login("new@example.com", "member-pass-1", "1.1.1.1"); err != nil {
		t.Fatalf("login with the new email: %v", err)
	}

	// Sessions: list, revoke one, never someone else's.
	tok2, _ := a.Login("new@example.com", "member-pass-1", "1.1.1.2")
	a.TagSession(tok2, "Mozilla/5.0 (X11; Linux x86_64) Firefox/130.0")
	m, _ = a.Authenticate(tokenOf(t, a, m))
	list, err := a.ListSessions(m)
	if err != nil || len(list) != 3 {
		t.Fatalf("sessions: %d %v", len(list), err)
	}
	var otherID, mine string
	for _, x := range list {
		if x.Current {
			mine = x.ID
		} else {
			otherID = x.ID
		}
	}
	if err := a.RevokeSession(m, mine); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked the current session through the list: %v", err)
	}
	if err := a.RevokeSession(other, otherID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked another account's session: %v", err)
	}
	if err := a.RevokeSession(m, otherID); err != nil {
		t.Fatal(err)
	}
	if err := a.RevokeOtherSessions(m); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(tok2); err == nil {
		t.Fatal("revoked session still works")
	}
	if list, _ := a.ListSessions(m); len(list) != 1 || !list[0].Current {
		t.Fatalf("after revoking others: %+v", list)
	}

	// Password change signs other browsers out.
	tok3, _ := a.Login("new@example.com", "member-pass-1", "1.1.1.3")
	if err := a.ChangePassword(m, "wrong", "member-pass-2"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("password changed with a wrong current one: %v", err)
	}
	if err := a.ChangePassword(m, "member-pass-1", "short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("weak password: %v", err)
	}
	if err := a.ChangePassword(m, "member-pass-1", "member-pass-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(tok3); err == nil {
		t.Fatal("other browser survived a password change")
	}
	if _, err := a.Authenticate(tokenOf(t, a, m)); err != nil {
		t.Fatal("current browser was signed out by its own password change")
	}

	// Owner management of members.
	if err := a.SetUserPassword(m, other.User.ID, "hijacked-pass-1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member set another member's password: %v", err)
	}
	if err := a.RemoveUser(m, other.User.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member removed an account: %v", err)
	}
	if err := a.SetUserPassword(o, o.User.ID, "owner-new-pass-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner password set through member management: %v", err)
	}
	otherTok := tokenOf(t, a, other)
	if err := a.SetUserPassword(o, other.User.ID, "given-by-owner-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(otherTok); err == nil {
		t.Fatal("member stayed signed in after the owner reset their password")
	}
	if _, err := a.Login("tam@example.com", "given-by-owner-1", "1.1.1.4"); err != nil {
		t.Fatal(err)
	}
	users, _ := a.ListUsers()
	if len(users) != 3 || users[0].Role != "owner" {
		t.Fatalf("users: %d", len(users))
	}

	// Deleting: owner never, member only with the right email; data goes with it.
	if err := a.DeleteAccount(o, "owner@example.com"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("owner account deleted: %v", err)
	}
	if err := a.RemoveUser(o, o.User.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner removed through member management: %v", err)
	}
	if err := a.DeleteAccount(m, "someone@example.com"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("delete without confirmation: %v", err)
	}
	a.db.Exec("INSERT INTO games(id,title,created_at,updated_at) VALUES('g1','G',1,1)")
	a.db.Exec("INSERT INTO saves(profile_id,game_id,slot,data,size,created_at,updated_at) VALUES(?,?,?,?,?,1,1)", m.Profile.ID, "g1", "s", []byte("x"), 1)
	if err := a.DeleteAccount(m, "NEW@example.com"); err != nil {
		t.Fatal(err)
	}
	var n int
	a.db.QueryRow("SELECT (SELECT COUNT(*) FROM users WHERE id=?)+(SELECT COUNT(*) FROM profiles WHERE id=?)+(SELECT COUNT(*) FROM saves WHERE profile_id=?)+(SELECT COUNT(*) FROM auth_sessions WHERE user_id=?)",
		m.User.ID, m.Profile.ID, m.Profile.ID, m.User.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows left after deleting the account", n)
	}
	if _, err := a.Login("new@example.com", "member-pass-2", "1.1.1.5"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("deleted account can sign in: %v", err)
	}
}

// tokenOf signs the session's account in again and returns a usable token.
// (Raw tokens are never stored, so tests keep their own.)
func tokenOf(t *testing.T, a *App, s *Session) string {
	t.Helper()
	tok, err := a.newSession(s.Role, s.Profile.ID, "", s.User.ID, "password", accountSessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	// Make the new session the "current" one for the caller by replacing the old row.
	a.db.Exec("DELETE FROM auth_sessions WHERE token_hash=?", s.tokenHash)
	s.tokenHash = hashToken(tok)
	return tok
}

func TestGoogleAccounts(t *testing.T) {
	a := testApp(t)
	o := owner(t, a)
	g := GoogleIdentity{Sub: "g-100", Email: "Lan@Gmail.com", EmailVerified: true, Name: "Lan"}
	if _, err := a.GoogleLogin(g, "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Google created an account while registration is closed: %v", err)
	}
	a.SetRegistration(true)
	if _, err := a.GoogleLogin(GoogleIdentity{Sub: "g-1", Email: "x@gmail.com"}, "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unverified Google email accepted: %v", err)
	}
	tok, err := a.GoogleLogin(g, "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := a.Authenticate(tok)
	if s.Role != "member" || s.User.Email != "lan@gmail.com" || s.User.HasPassword || !s.User.HasGoogle || s.Profile.Name != "Lan" {
		t.Fatalf("google member: %+v", s.User)
	}
	// Same Google account signs in again without creating a second user.
	if _, err := a.GoogleLogin(g, "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	if users, _ := a.ListUsers(); len(users) != 2 {
		t.Fatalf("users: %d", len(users))
	}
	// No password yet: password login fails, Google cannot be disconnected, a first password needs no current one.
	if _, err := a.Login("lan@gmail.com", "", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("empty password accepted for a Google-only account: %v", err)
	}
	if err := a.UnlinkGoogle(s); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Google disconnected from an account without a password: %v", err)
	}
	if err := a.ChangePassword(s, "", "first-password-1"); err != nil {
		t.Fatal(err)
	}
	s, _ = a.Authenticate(tok)
	if err := a.UnlinkGoogle(s); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Login("lan@gmail.com", "first-password-1", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	// A Google sign-in never takes over an existing email account by itself.
	if _, err := a.GoogleLogin(GoogleIdentity{Sub: "g-evil", Email: "owner@example.com", EmailVerified: true}, "1.1.1.1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("Google login merged into the owner account: %v", err)
	}
	// Linking is explicit, and one Google account belongs to one user.
	if err := a.LinkGoogle(o, GoogleIdentity{Sub: "g-owner", Email: "owner@gmail.com", EmailVerified: true}); err != nil {
		t.Fatal(err)
	}
	if err := a.LinkGoogle(s, GoogleIdentity{Sub: "g-owner", Email: "owner@gmail.com", EmailVerified: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("one Google account linked to two users: %v", err)
	}
	tok, err = a.GoogleLogin(GoogleIdentity{Sub: "g-owner", Email: "owner@gmail.com", EmailVerified: true}, "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	if os, _ := a.Authenticate(tok); !os.IsOwner() {
		t.Fatal("linked Google account did not sign the owner in")
	}
}

// A database from before accounts existed keeps its owner, password and
// sessions; the first sign-in attaches an email address.
func TestUpgradeFromSingleOwner(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "flyplay.db")))
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := fs.ReadFile(flyplay.Assets, "migrations/001_init.sql")
	if _, err := db.Exec(string(v1)); err != nil {
		t.Fatal(err)
	}
	oldTok := "old-owner-session-token"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO settings(key,value) VALUES('owner_password_hash',?)", []any{hashPassword("legacy-password")}},
		{"INSERT INTO profiles(id,kind,name,created_at) VALUES('p-owner','owner','Old Owner',100)", nil},
		{"INSERT INTO auth_sessions(token_hash,role,profile_id,csrf,created_at,expires_at) VALUES(?,'owner','p-owner','csrf',100,?)", []any{hashToken(oldTok), now() + 3600}},
		{"PRAGMA user_version=1", nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	cfg := Config{DataDir: dir, Bind: "127.0.0.1", Port: 1, GamePort: 2, MaxUploadMB: 8, MaxGameMB: 4, MaxLibraryMB: 64, MaxFiles: 50, MaxSaveKB: 16}
	a, err := Open(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if !a.SetupDone() || !a.OwnerNeedsEmail() {
		t.Fatal("owner not carried over")
	}
	if s, err := a.Authenticate(oldTok); err != nil || !s.IsOwner() || s.User.Name != "Old Owner" {
		t.Fatalf("existing owner session lost: %v", err)
	}
	if v, _ := a.Setting("owner_password_hash"); v != "" {
		t.Fatal("old password setting left behind")
	}
	if _, err := a.Login("me@example.com", "wrong-password", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("claimed the owner account with a wrong password: %v", err)
	}
	if !a.OwnerNeedsEmail() {
		t.Fatal("a failed sign-in attached an email")
	}
	if _, err := a.Login("Me@Example.com", "legacy-password", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	if a.OwnerNeedsEmail() {
		t.Fatal("email not attached")
	}
	if _, err := a.Login("other@example.com", "legacy-password", "1.1.1.1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner password works with a second email: %v", err)
	}
	if _, err := a.Login("me@example.com", "legacy-password", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
}
