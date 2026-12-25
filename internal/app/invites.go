package app

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Invitation codes use an unambiguous alphabet (no 0/O, 1/I/L) and carry
// 60 bits of entropy: XXXX-XXXX-XXXX.
const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

func newInviteCode() string {
	const n = 12
	out := make([]byte, 0, n+2)
	buf := make([]byte, 1)
	for len(out) < n+2 {
		if len(out) == 4 || len(out) == 9 {
			out = append(out, '-')
			continue
		}
		rand.Read(buf)
		// Rejection sampling keeps the distribution uniform.
		if int(buf[0]) < 256-256%len(codeAlphabet) {
			out = append(out, codeAlphabet[int(buf[0])%len(codeAlphabet)])
		}
	}
	return string(out)
}

// normalizeCode strips separators and maps look-alike characters.
func normalizeCode(s string) string {
	s = strings.ToUpper(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 'O':
			b.WriteByte('0')
		case r == 'I' || r == 'L':
			b.WriteByte('1')
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		}
	}
	return b.String()
}

type Invitation struct {
	ID        string
	GameID    string
	GameTitle string
	Hint      string
	Label     string
	MaxUses   int
	Uses      int
	ExpiresAt int64
	RevokedAt int64
	CreatedAt int64
	Guests    []Profile
}

func (i *Invitation) Status() string {
	switch {
	case i.RevokedAt > 0:
		return "revoked"
	case i.ExpiresAt <= now():
		return "expired"
	case i.Uses >= i.MaxUses:
		return "used up"
	}
	return "active"
}

// CreateInvitation returns the plaintext code exactly once; only a keyed hash
// is stored.
func (a *App) CreateInvitation(gameID, label string, maxUses int, ttl time.Duration) (inv *Invitation, code string, err error) {
	if maxUses < 1 || maxUses > 50 {
		return nil, "", Invalid("uses must be between 1 and 50")
	}
	if ttl < time.Hour || ttl > 90*24*time.Hour {
		return nil, "", Invalid("expiry must be between 1 hour and 90 days")
	}
	var title string
	if err := a.db.QueryRow("SELECT title FROM games WHERE id=?", gameID).Scan(&title); err != nil {
		return nil, "", ErrNotFound
	}
	code = newInviteCode()
	norm := normalizeCode(code)
	inv = &Invitation{ID: NewID(10), GameID: gameID, GameTitle: title, Hint: norm[len(norm)-4:], Label: cleanName(label, 60),
		MaxUses: maxUses, ExpiresAt: time.Now().Add(ttl).Unix(), CreatedAt: now()}
	_, err = a.db.Exec("INSERT INTO invitations(id,game_id,code_hmac,code_hint,label,max_uses,expires_at,created_at) VALUES(?,?,?,?,?,?,?,?)",
		inv.ID, gameID, a.hmacHex("invite", norm), inv.Hint, inv.Label, maxUses, inv.ExpiresAt, inv.CreatedAt)
	return inv, code, err
}

func (a *App) ListInvitations() ([]*Invitation, error) {
	rows, err := a.db.Query(`SELECT i.id,i.game_id,g.title,i.code_hint,i.label,i.max_uses,i.uses,i.expires_at,COALESCE(i.revoked_at,0),i.created_at
		FROM invitations i JOIN games g ON g.id=i.game_id ORDER BY i.created_at DESC, i.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Invitation
	byID := map[string]*Invitation{}
	for rows.Next() {
		i := &Invitation{}
		if err := rows.Scan(&i.ID, &i.GameID, &i.GameTitle, &i.Hint, &i.Label, &i.MaxUses, &i.Uses, &i.ExpiresAt, &i.RevokedAt, &i.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
		byID[i.ID] = i
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	guests, err := a.ListProfiles("guest")
	if err != nil {
		return nil, err
	}
	for _, g := range guests {
		if i := byID[g.InvitationID]; i != nil {
			i.Guests = append(i.Guests, g)
		}
	}
	return out, nil
}

// RevokeInvitation disables the code and immediately ends every guest
// session and game-file token that came from it. Guest progress is kept.
func (a *App) RevokeInvitation(id string) error {
	var hashes []string
	err := a.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE invitations SET revoked_at=? WHERE id=? AND revoked_at IS NULL", now(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		rows, err := tx.Query("SELECT token_hash FROM auth_sessions WHERE invitation_id=?", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var h string
			rows.Scan(&h)
			hashes = append(hashes, h)
		}
		rows.Close()
		_, err = tx.Exec("DELETE FROM auth_sessions WHERE invitation_id=?", id)
		return err
	})
	if err != nil {
		return err
	}
	set := map[string]bool{}
	for _, h := range hashes {
		set[h] = true
	}
	a.tokens.revoke(func(t *playToken) bool { return set[t.AuthHash] })
	return nil
}

// DeleteInvitation removes a revoked/expired invitation from the list.
// Guest profiles (and their progress) stay until deleted in Player Profiles.
func (a *App) DeleteInvitation(id string) error {
	if err := a.RevokeInvitation(id); err != nil && err != ErrNotFound {
		return err
	}
	_, err := a.db.Exec("DELETE FROM invitations WHERE id=?", id)
	return err
}

// Redeem exchanges an invitation code for a guest session. The use counter
// is incremented with a single conditional UPDATE, so concurrent redemptions
// can never exceed max_uses. Failed attempts are rate limited per client and
// globally.
func (a *App) Redeem(code, name, ip string) (token string, gameID string, err error) {
	key := "redeem:" + ip
	if a.limiter.blocked(key, 8) || a.limiter.blocked("redeem:*", 200) {
		return "", "", ErrRateLimit
	}
	name = cleanName(name, 30)
	if name == "" {
		return "", "", Invalid("enter a display name")
	}
	norm := normalizeCode(code)
	fail := func() (string, string, error) {
		a.limiter.fail(key, 10*time.Minute)
		a.limiter.fail("redeem:*", 10*time.Minute)
		return "", "", fmt.Errorf("%w: this invitation code is not valid", ErrForbidden)
	}
	if len(norm) != 12 {
		return fail()
	}
	var invID string
	var expires int64
	pid := NewID(10)
	err = a.tx(func(tx *sql.Tx) error {
		ts := now()
		err := tx.QueryRow(`UPDATE invitations SET uses=uses+1 WHERE code_hmac=? AND revoked_at IS NULL AND expires_at>? AND uses<max_uses
			RETURNING id, game_id, expires_at`, a.hmacHex("invite", norm), ts).Scan(&invID, &gameID, &expires)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO profiles(id,kind,name,color,invitation_id,created_at) VALUES(?,?,?,?,?,?)", pid, "guest", name, "", invID, ts); err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO invitation_redemptions(invitation_id,profile_id,redeemed_at) VALUES(?,?,?)", invID, pid, ts)
		return err
	})
	if err == sql.ErrNoRows {
		return fail()
	}
	if err != nil {
		return "", "", err
	}
	ttl := min(time.Until(time.Unix(expires, 0)), guestSessionTTL)
	token, err = a.newSession("guest", pid, invID, "", "invite", ttl)
	return token, gameID, err
}
