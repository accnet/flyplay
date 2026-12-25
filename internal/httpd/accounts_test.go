package httpd

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func cookieOf(w *httptest.ResponseRecorder, name string) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func TestSignupAndLoginOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.owner()
	form := url.Values{"name": {"Mai"}, "email": {"mai@example.com"}, "password": {"member-pass-1"}, "password2": {"member-pass-1"}}
	// Closed by default: the page says so and the POST is refused.
	if w := e.do(e.app, req{path: "/signup"}); w.Code != 200 || !strings.Contains(w.Body.String(), "turned off") || strings.Contains(w.Body.String(), `action="/signup"`) {
		t.Fatalf("closed signup page: %d", w.Code)
	}
	if w := e.do(e.app, req{method: "POST", path: "/signup", form: form}); w.Code != 303 || cookieOf(w, cookieName) != "" {
		t.Fatalf("signup while closed: %d", w.Code)
	}
	if w := e.do(e.app, req{path: "/login"}); strings.Contains(w.Body.String(), `href="/signup"`) || strings.Contains(w.Body.String(), "/auth/google") {
		t.Fatal("login page offers sign-up or Google although both are off")
	}
	e.a.SetRegistration(true)
	mismatch := url.Values{"name": {"Mai"}, "email": {"mai@example.com"}, "password": {"member-pass-1"}, "password2": {"member-pass-2"}}
	if w := e.do(e.app, req{method: "POST", path: "/signup", form: mismatch}); cookieOf(w, cookieName) != "" {
		t.Fatal("signup with mismatching passwords created a session")
	}
	w := e.do(e.app, req{method: "POST", path: "/signup", form: form, hdr: map[string]string{"User-Agent": "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0 Safari/537.36"}})
	tok := cookieOf(w, cookieName)
	if w.Code != 303 || w.Header().Get("Location") != "/" || tok == "" {
		t.Fatalf("signup: %d %s", w.Code, w.Header().Get("Location"))
	}
	m := e.session(tok)
	if !m.IsMember() {
		t.Fatalf("role after signup: %s", m.Role)
	}
	if w := e.as(m, req{path: "/account"}); w.Code != 200 || !strings.Contains(w.Body.String(), "mai@example.com") || !strings.Contains(w.Body.String(), "Chrome on Windows") {
		t.Fatalf("account page: %d", w.Code)
	}
	// Sign in with email and password; a wrong password gets no cookie.
	bad := e.do(e.app, req{method: "POST", path: "/login", form: url.Values{"email": {"mai@example.com"}, "password": {"wrong-pass-123"}}})
	if cookieOf(bad, cookieName) != "" {
		t.Fatal("wrong password signed in")
	}
	ok := e.do(e.app, req{method: "POST", path: "/login", form: url.Values{"email": {"mai@example.com"}, "password": {"member-pass-1"}}})
	if cookieOf(ok, cookieName) == "" {
		t.Fatal("member could not sign in")
	}
	if strings.Contains(e.logs.String(), "member-pass-1") || strings.Contains(e.logs.String(), tok) {
		t.Fatal("password or session token written to the log")
	}
}

func TestMemberCannotReachOwnerSurface(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	gid := e.install("Family Game", map[string]string{"index.html": page})
	e.a.SetRegistration(true)
	tok, err := e.a.Register("Mai", "mai@example.com", "member-pass-1", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	m := e.session(tok)
	tok2, _ := e.a.Register("Tam", "tam@example.com", "member-pass-1", "1.1.1.2")
	other := e.session(tok2)

	// What a member may do: library, game page, history, play, own account.
	for _, p := range []string{"/", "/library/grid", "/games/" + gid, "/history", "/play/" + gid, "/account", "/media/cover/" + gid} {
		if w := e.as(m, req{path: p}); w.Code != 200 && !(p == "/media/cover/"+gid && w.Code == 404) {
			t.Errorf("member GET %s: %d", p, w.Code)
		}
	}
	lib := e.as(m, req{path: "/"}).Body.String()
	for _, hidden := range []string{`href="/add"`, `href="/settings"`, `href="/invitations"`, "/collections"} {
		if strings.Contains(lib, hidden) {
			t.Errorf("member library shows %s", hidden)
		}
	}
	gp := e.as(m, req{path: "/games/" + gid}).Body.String()
	for _, hidden := range []string{"/delete", "/meta", "/cover\"", "/export", "Invite to Play", "/favorite"} {
		if strings.Contains(gp, hidden) {
			t.Errorf("member game page shows %s", hidden)
		}
	}
	// What a member may not do: every owner page and action.
	for _, p := range []string{"/add", "/invitations", "/settings", "/settings/general", "/settings/accounts", "/settings/backup", "/settings/profiles",
		"/games/" + gid + "/export", "/dev/sdk/flyplay.js", "/dev/template.zip", "/guest", "/history?who=all"} {
		w := e.as(m, req{path: p})
		if p == "/history?who=all" {
			if strings.Contains(w.Body.String(), "All players") {
				t.Error("member can browse other players' history")
			}
			continue
		}
		if p == "/guest" {
			if w.Code != 303 {
				t.Errorf("member GET /guest: %d", w.Code)
			}
			continue
		}
		if w.Code != 403 {
			t.Errorf("member GET %s: %d", p, w.Code)
		}
	}
	posts := map[string]url.Values{
		"/games/" + gid + "/delete":                         {"confirm": {"REMOVE"}},
		"/games/" + gid + "/meta":                           {"title": {"Hacked"}},
		"/games/" + gid + "/favorite":                       {},
		"/games/" + gid + "/network":                        {"allow": {"1"}},
		"/invitations":                                      {"game": {gid}},
		"/collections":                                      {"name": {"x"}},
		"/settings/general":                                 {"library_view": {"list"}},
		"/settings/accounts/registration":                   {"registration": {"closed"}},
		"/settings/accounts/" + other.User.ID + "/delete":   {},
		"/settings/accounts/" + other.User.ID + "/password": {"new": {"taken-over-pass-1"}},
		"/settings/accounts/" + o.User.ID + "/password":     {"new": {"taken-over-pass-1"}},
		"/settings/profiles":                                {"name": {"x"}},
		"/settings/profiles/" + o.Profile.ID + "/switch":    {},
		"/settings/backup/create":                           {},
		"/settings/storage/clean-staging":                   {},
	}
	for p, f := range posts {
		if w := e.as(m, req{method: "POST", path: p, form: f}); w.Code != 403 {
			t.Errorf("member POST %s: %d", p, w.Code)
		}
	}
	if w := e.as(m, req{method: "POST", path: "/api/import/stage"}); w.Code != 403 {
		t.Errorf("member upload: %d", w.Code)
	}
	if g, err := e.a.GetGame(gid, ""); err != nil || g.Title != "Family Game" {
		t.Fatal("a member changed or removed the game")
	}
	if !e.a.RegistrationOpen() {
		t.Fatal("a member changed the registration setting")
	}
	if _, err := e.a.Login("tam@example.com", "member-pass-1", "3.3.3.3"); err != nil {
		t.Fatal("a member changed another member's password")
	}
	if _, err := e.a.Login("owner@example.com", "password-123", "3.3.3.4"); err != nil {
		t.Fatal("a member changed the owner's password")
	}

	// Account actions only ever touch the caller's own account.
	list, _ := e.a.ListSessions(other)
	if w := e.as(m, req{method: "POST", path: "/account/sessions/" + list[0].ID + "/revoke"}); w.Code != 303 {
		t.Errorf("revoke: %d", w.Code)
	}
	if _, err := e.a.Authenticate(rawTokens[other]); err != nil {
		t.Fatal("a member signed another member out")
	}
	if w := e.as(m, req{method: "POST", path: "/account/delete", form: url.Values{"confirm": {"tam@example.com"}}}); w.Code != 303 {
		t.Errorf("delete: %d", w.Code)
	}
	if _, err := e.a.Authenticate(rawTokens[m]); err != nil {
		t.Fatal("account deleted with someone else's email as confirmation")
	}
	// CSRF protects account actions too.
	if w := e.do(e.app, req{method: "POST", path: "/account/delete", cookie: rawTokens[m], form: url.Values{"confirm": {"mai@example.com"}}}); w.Code != 403 {
		t.Errorf("account delete without CSRF token: %d", w.Code)
	}
	// A guest has no account pages.
	_, code, _ := e.a.CreateInvitation(gid, "", 1, time.Hour)
	jw := e.do(e.app, req{method: "POST", path: "/join", form: url.Values{"code": {code}, "name": {"Guest"}}})
	g := e.session(cookieOf(jw, cookieName))
	for _, p := range []string{"/account", "/history", "/games/" + gid, "/"} {
		if w := e.as(g, req{path: p}); w.Code == 200 {
			t.Errorf("guest GET %s: %d", p, w.Code)
		}
	}
	if w := e.as(g, req{method: "POST", path: "/account/password", form: url.Values{"new": {"guest-pass-123"}, "new2": {"guest-pass-123"}}}); w.Code != 403 {
		t.Errorf("guest POST /account/password: %d", w.Code)
	}
	// Owner manages members from Settings.
	if w := e.as(o, req{path: "/settings/accounts"}); w.Code != 200 || !strings.Contains(w.Body.String(), "tam@example.com") {
		t.Fatalf("owner accounts page: %d", w.Code)
	}
	if w := e.as(o, req{method: "POST", path: "/settings/accounts/" + other.User.ID + "/delete"}); w.Code != 303 {
		t.Fatalf("owner delete member: %d", w.Code)
	}
	if _, err := e.a.Authenticate(rawTokens[other]); err == nil {
		t.Fatal("deleted member still signed in")
	}
}

// fakeGoogle stands in for Google's two endpoints.
type fakeGoogle struct {
	srv      *httptest.Server
	claims   map[string]any
	gotCode  string
	gotVerif string
	secretOK bool
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.gotCode, f.gotVerif = r.PostForm.Get("code"), r.PostForm.Get("code_verifier")
		f.secretOK = r.PostForm.Get("client_secret") == "test-secret" && r.PostForm.Get("client_id") == "test-client"
		if f.gotCode != "good-code" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		payload, _ := json.Marshal(f.claims)
		tok := "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
		json.NewEncoder(w).Encode(map[string]string{"id_token": tok, "access_token": "at"})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestGoogleSignInFlow(t *testing.T) {
	e := newEnv(t)
	// Off unless configured.
	if w := e.do(e.app, req{path: "/auth/google"}); w.Code != 404 {
		t.Fatalf("google start while not configured: %d", w.Code)
	}
	f := newFakeGoogle(t)
	e.s.cfg.GoogleClientID, e.s.cfg.GoogleClientSecret = "test-client", "test-secret"
	e.s.cfg.GoogleAuthURL, e.s.cfg.GoogleTokenURL = "https://accounts.example/auth", f.srv.URL
	e.a.Cfg = e.s.cfg
	o := e.owner()
	e.a.SetRegistration(true)
	if w := e.do(e.app, req{path: "/login"}); !strings.Contains(w.Body.String(), `href="/auth/google"`) {
		t.Fatal("login page has no Google button although Google is configured")
	}

	start := func(path, cookie string) (state, oauth string) {
		w := e.do(e.app, req{path: path, cookie: cookie})
		if w.Code != 303 {
			t.Fatalf("start %s: %d", path, w.Code)
		}
		u, _ := url.Parse(w.Header().Get("Location"))
		q := u.Query()
		if u.Host != "accounts.example" || q.Get("client_id") != "test-client" || q.Get("redirect_uri") != "http://127.0.0.1:8484/auth/google/callback" ||
			q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || strings.Contains(u.RawQuery, "test-secret") {
			t.Fatalf("authorization redirect: %s", u)
		}
		return q.Get("state"), cookieOf(w, oauthCookie)
	}
	callback := func(state, oauth, code, session string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/auth/google/callback?state="+url.QueryEscape(state)+"&code="+code, nil)
		r.RemoteAddr, r.Host = "127.0.0.1:50000", "127.0.0.1:8484"
		if oauth != "" {
			r.AddCookie(&http.Cookie{Name: oauthCookie, Value: oauth})
		}
		if session != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		}
		w := httptest.NewRecorder()
		e.app.ServeHTTP(w, r)
		return w
	}
	good := map[string]any{"iss": "https://accounts.google.com", "aud": "test-client", "sub": "g-42", "exp": time.Now().Add(time.Hour).Unix(),
		"email": "lan@gmail.com", "email_verified": true, "name": "Lan"}

	// Forged or missing state never reaches the token endpoint.
	f.claims = good
	state, oauth := start("/auth/google", "")
	if w := callback("forged", oauth, "good-code", ""); cookieOf(w, cookieName) != "" || f.gotCode != "" {
		t.Fatal("callback accepted a forged state")
	}
	if w := callback(state, "", "good-code", ""); cookieOf(w, cookieName) != "" || f.gotCode != "" {
		t.Fatal("callback accepted a request without the state cookie")
	}
	// Wrong audience, expired, wrong issuer, unverified email: all refused.
	for name, mut := range map[string]func(m map[string]any){
		"audience":   func(m map[string]any) { m["aud"] = "someone-else" },
		"expired":    func(m map[string]any) { m["exp"] = time.Now().Add(-time.Minute).Unix() },
		"issuer":     func(m map[string]any) { m["iss"] = "https://evil.example" },
		"unverified": func(m map[string]any) { m["email_verified"] = false },
	} {
		c := map[string]any{}
		for k, v := range good {
			c[k] = v
		}
		mut(c)
		f.claims = c
		state, oauth = start("/auth/google", "")
		if w := callback(state, oauth, "good-code", ""); cookieOf(w, cookieName) != "" {
			t.Errorf("signed in with a bad token (%s)", name)
		}
	}
	f.claims = good
	state, oauth = start("/auth/google", "")
	if w := callback(state, oauth, "bad-code", ""); cookieOf(w, cookieName) != "" {
		t.Fatal("signed in although Google rejected the code")
	}
	// The real thing: code + PKCE verifier + secret go to Google, a member account appears.
	state, oauth = start("/auth/google", "")
	w := callback(state, oauth, "good-code", "")
	tok := cookieOf(w, cookieName)
	if w.Code != 303 || w.Header().Get("Location") != "/" || tok == "" {
		t.Fatalf("google sign-in: %d %s", w.Code, w.Header().Get("Location"))
	}
	if !f.secretOK || f.gotVerif != strings.Split(oauth, ".")[1] {
		t.Fatal("token request lacked the client secret or PKCE verifier")
	}
	m := e.session(tok)
	if !m.IsMember() || m.User.Email != "lan@gmail.com" || !m.User.HasGoogle {
		t.Fatalf("google member: %+v", m.User)
	}
	// A state is single-use: the cookie is cleared by the first callback.
	if c := w.Result().Cookies(); len(c) == 0 {
		t.Fatal("no cookies set")
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == oauthCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("state cookie not cleared after use")
	}

	// Linking: only while signed in, and it lands on the signed-in account.
	if w := e.do(e.app, req{path: "/auth/google?link=1"}); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous link start: %d", w.Code)
	}
	f.claims = map[string]any{"iss": "accounts.google.com", "aud": "test-client", "sub": "g-owner", "exp": time.Now().Add(time.Hour).Unix(),
		"email": "boss@gmail.com", "email_verified": "true", "name": "Boss"}
	state, oauth = start("/auth/google?link=1", rawTokens[o])
	if w := callback(state, oauth, "good-code", rawTokens[o]); w.Code != 303 || w.Header().Get("Location") != "/account" {
		t.Fatalf("link callback: %d %s", w.Code, w.Header().Get("Location"))
	}
	if page := e.as(o, req{path: "/account"}).Body.String(); !strings.Contains(page, "Connected as boss@gmail.com") {
		t.Fatal("account page does not show the connected Google account")
	}
	state, oauth = start("/auth/google", "")
	if s := e.session(cookieOf(callback(state, oauth, "good-code", ""), cookieName)); !s.IsOwner() {
		t.Fatal("owner could not sign in with the linked Google account")
	}
	if w := e.as(o, req{method: "POST", path: "/account/google/unlink"}); w.Code != 303 {
		t.Fatalf("unlink: %d", w.Code)
	}
	if page := e.as(o, req{path: "/account"}).Body.String(); strings.Contains(page, "Connected as") {
		t.Fatal("Google still connected after disconnect")
	}
	if strings.Contains(e.logs.String(), "test-secret") || strings.Contains(e.logs.String(), "good-code") {
		t.Fatal("OAuth secret or code written to the log")
	}
}
