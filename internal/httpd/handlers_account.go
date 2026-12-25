package httpd

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"flyplay/internal/app"
)

const oauthCookie = "fp_oauth"

func (s *Server) signupPage(w http.ResponseWriter, r *http.Request) {
	if !s.app.SetupDone() {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if sess(r).HasAccount() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, "signup", map[string]any{"Title": "Create account", "Open": s.app.RegistrationOpen(), "Google": s.app.GoogleEnabled()})
}

func (s *Server) signupPost(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("password") != r.FormValue("password2") {
		s.back(w, r, "/signup", "", app.Invalid("the two passwords do not match"))
		return
	}
	token, err := s.app.Register(r.FormValue("name"), r.FormValue("email"), r.FormValue("password"), s.clientIP(r))
	if err != nil {
		s.back(w, r, "/signup", "", err)
		return
	}
	s.app.Logout(sess(r))
	s.setSessionCookie(w, r, token, 30*24*time.Hour)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---- Google sign-in (OAuth 2.0 authorization code flow with PKCE) ----

func (s *Server) googleRedirectURI(r *http.Request) string {
	base := s.cfg.PublicURL
	if base == "" {
		base = s.scheme(r) + "://" + r.Host
	}
	return base + "/auth/google/callback"
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request) {
	if !s.app.GoogleEnabled() {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	mode := "login"
	if r.URL.Query().Get("link") == "1" {
		if !sess(r).HasAccount() {
			s.needLogin(w, r)
			return
		}
		mode = "link"
	}
	state, verifier := app.NewID(24), app.NewID(48)
	sum := sha256.Sum256([]byte(verifier))
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: state + "." + verifier + "." + mode, Path: "/auth/google", MaxAge: 600, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.scheme(r) == "https" || strings.HasPrefix(s.cfg.PublicURL, "https://")})
	q := url.Values{"client_id": {s.cfg.GoogleClientID}, "redirect_uri": {s.googleRedirectURI(r)}, "response_type": {"code"},
		"scope": {"openid email profile"}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"}, "prompt": {"select_account"}}
	http.Redirect(w, r, s.cfg.GoogleAuthURL+"?"+q.Encode(), http.StatusSeeOther)
}

// googleExchange trades the authorization code for the identity. The ID token
// arrives straight from Google's token endpoint over TLS, so its claims are
// checked but its signature is not verified a second time.
func (s *Server) googleExchange(r *http.Request, code, verifier string) (app.GoogleIdentity, error) {
	var g app.GoogleIdentity
	form := url.Values{"code": {code}, "client_id": {s.cfg.GoogleClientID}, "client_secret": {s.cfg.GoogleClientSecret},
		"redirect_uri": {s.googleRedirectURI(r)}, "grant_type": {"authorization_code"}, "code_verifier": {verifier}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.GoogleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return g, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return g, fmt.Errorf("%w: Google could not be reached from this server", app.ErrGone)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &tok) != nil || tok.IDToken == "" {
		return g, fmt.Errorf("%w: Google did not accept the sign-in", app.ErrForbidden)
	}
	parts := strings.Split(tok.IDToken, ".")
	if len(parts) != 3 {
		return g, fmt.Errorf("%w: Google sent an unreadable answer", app.ErrForbidden)
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	var c struct {
		Iss           string `json:"iss"`
		Aud           string `json:"aud"`
		Sub           string `json:"sub"`
		Exp           int64  `json:"exp"`
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err != nil || json.Unmarshal(payload, &c) != nil {
		return g, fmt.Errorf("%w: Google sent an unreadable answer", app.ErrForbidden)
	}
	if (c.Iss != "https://accounts.google.com" && c.Iss != "accounts.google.com") || c.Aud != s.cfg.GoogleClientID || c.Exp < time.Now().Unix() || c.Sub == "" {
		return g, fmt.Errorf("%w: the Google sign-in answer was not meant for this console", app.ErrForbidden)
	}
	verified := c.EmailVerified == true || c.EmailVerified == "true"
	return app.GoogleIdentity{Sub: c.Sub, Email: c.Email, EmailVerified: verified, Name: c.Name}, nil
}

func (s *Server) googleCallback(w http.ResponseWriter, r *http.Request) {
	if !s.app.GoogleEnabled() {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	var state, verifier, mode string
	if c, err := r.Cookie(oauthCookie); err == nil {
		if p := strings.Split(c.Value, "."); len(p) == 3 {
			state, verifier, mode = p[0], p[1], p[2]
		}
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: "", Path: "/auth/google", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	ses := sess(r)
	to := "/login"
	if mode == "link" {
		to = "/account"
	}
	q := r.URL.Query()
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
		s.back(w, r, to, "", fmt.Errorf("%w: the Google sign-in was started in another browser or has expired; try again", app.ErrForbidden))
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		s.back(w, r, to, "", app.Invalid("Google sign-in was cancelled"))
		return
	}
	g, err := s.googleExchange(r, q.Get("code"), verifier)
	if err != nil {
		s.back(w, r, to, "", err)
		return
	}
	if mode == "link" {
		if !ses.HasAccount() {
			s.needLogin(w, r)
			return
		}
		s.back(w, r, "/account", "Google connected. You can now sign in with it.", s.app.LinkGoogle(ses, g))
		return
	}
	token, err := s.app.GoogleLogin(g, s.clientIP(r))
	if err != nil {
		s.back(w, r, "/login", "", err)
		return
	}
	s.app.Logout(ses)
	s.setSessionCookie(w, r, token, 30*24*time.Hour)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---- Account page ----

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.ListSessions(sess(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "account", map[string]any{"Title": "Account", "Active": "account", "Sessions": list, "Google": s.app.GoogleEnabled(), "MinPassword": 10})
}

func (s *Server) accountProfile(w http.ResponseWriter, r *http.Request) {
	s.back(w, r, "/account", "Profile saved.", s.app.UpdateAccount(sess(r), r.FormValue("name"), r.FormValue("email"), r.FormValue("current")))
}

func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("new") != r.FormValue("new2") {
		s.back(w, r, "/account", "", app.Invalid("the two new passwords do not match"))
		return
	}
	s.back(w, r, "/account", "Password saved. Other devices were signed out.", s.app.ChangePassword(sess(r), r.FormValue("current"), r.FormValue("new")))
}

func (s *Server) accountGoogleUnlink(w http.ResponseWriter, r *http.Request) {
	s.back(w, r, "/account", "Google disconnected.", s.app.UnlinkGoogle(sess(r)))
}

func (s *Server) accountSessionRevoke(w http.ResponseWriter, r *http.Request) {
	s.back(w, r, "/account", "That device was signed out.", s.app.RevokeSession(sess(r), r.PathValue("id")))
}

func (s *Server) accountSessionsRevokeOthers(w http.ResponseWriter, r *http.Request) {
	s.back(w, r, "/account", "All other devices were signed out.", s.app.RevokeOtherSessions(sess(r)))
}

func (s *Server) accountDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteAccount(sess(r), r.FormValue("confirm")); err != nil {
		s.back(w, r, "/account", "", err)
		return
	}
	s.clearSessionCookie(w)
	s.back(w, r, "/login", "Your account, saves and play history were deleted.", nil)
}

// ---- Settings → Accounts (owner) ----

func (s *Server) settingsRegistration(w http.ResponseWriter, r *http.Request) {
	open := r.FormValue("registration") == "open"
	msg := "New accounts are turned off."
	if open {
		msg = "Anyone who can reach this console can now create an account."
	}
	s.back(w, r, "/settings/accounts", msg, s.app.SetRegistration(open))
}

func (s *Server) settingsUserAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "password":
		err, msg = s.app.SetUserPassword(sess(r), id, r.FormValue("new")), "Password set. Tell them the new password; they were signed out everywhere."
	case "delete":
		err, msg = s.app.RemoveUser(sess(r), id), "Account deleted with its saves and history."
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/settings/accounts", msg, err)
}

// deviceLabel turns a User-Agent into "Browser on System" for the device list.
func deviceLabel(ua string) string {
	has := func(x string) bool { return strings.Contains(ua, x) }
	browser, system := "Browser", ""
	switch {
	case has("Edg/"):
		browser = "Edge"
	case has("OPR/"):
		browser = "Opera"
	case has("Firefox/"):
		browser = "Firefox"
	case has("Chrome/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	}
	switch {
	case has("iPhone"):
		system = "iPhone"
	case has("iPad"):
		system = "iPad"
	case has("Android"):
		system = "Android"
	case has("Windows"):
		system = "Windows"
	case has("Mac OS X"):
		system = "Mac"
	case has("CrOS"):
		system = "ChromeOS"
	case has("Linux"):
		system = "Linux"
	}
	if ua == "" {
		return "Unknown device"
	}
	if system == "" {
		return browser
	}
	return browser + " on " + system
}
