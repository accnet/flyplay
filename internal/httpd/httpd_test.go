package httpd

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"flyplay/internal/app"
)

type env struct {
	t    *testing.T
	a    *app.App
	s    *Server
	app  http.Handler
	game http.Handler
	logs *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	logs := &bytes.Buffer{}
	cfg := app.Config{DataDir: t.TempDir(), Bind: "127.0.0.1", Port: 8484, GamePort: 8485, MaxUploadMB: 8, MaxGameMB: 4, MaxLibraryMB: 64, MaxFiles: 50, MaxSaveKB: 16}
	a, err := app.Open(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	s, err := New(a)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, a: a, s: s, app: s.AppHandler(), game: s.GameHandler(), logs: logs}
}

type req struct {
	method, path string
	cookie       string
	csrf         string
	form         url.Values
	json         string
	hdr          map[string]string
	remote       string
	host         string
}

func (e *env) do(h http.Handler, q req) *httptest.ResponseRecorder {
	e.t.Helper()
	var body io.Reader
	if q.form != nil {
		body = strings.NewReader(q.form.Encode())
	} else if q.json != "" {
		body = strings.NewReader(q.json)
	}
	if q.method == "" {
		q.method = "GET"
	}
	r := httptest.NewRequest(q.method, q.path, body)
	r.RemoteAddr = "127.0.0.1:50000"
	r.Host = "127.0.0.1:8484"
	if q.remote != "" {
		r.RemoteAddr = q.remote
	}
	if q.host != "" {
		r.Host = q.host
	}
	if q.form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if q.json != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if q.cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: q.cookie})
	}
	if q.csrf != "" {
		r.Header.Set("X-CSRF-Token", q.csrf)
	}
	for k, v := range q.hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func (e *env) owner() *app.Session {
	e.t.Helper()
	tok, err := e.a.Setup("Owner", "owner@example.com", "password-123", "", true)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.session(tok)
}

// session returns the session with the raw cookie token stashed for requests.
var rawTokens = map[*app.Session]string{}

func (e *env) session(tok string) *app.Session {
	e.t.Helper()
	s, err := e.a.Authenticate(tok)
	if err != nil {
		e.t.Fatal(err)
	}
	rawTokens[s] = tok
	return s
}

func (e *env) as(s *app.Session, q req) *httptest.ResponseRecorder {
	q.cookie = rawTokens[s]
	if q.method != "" && q.method != "GET" && q.csrf == "" {
		q.csrf = s.CSRF
	}
	return e.do(e.app, q)
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(b))
	}
	zw.Close()
	return buf.Bytes()
}

func (e *env) install(title string, files map[string]string) string {
	e.t.Helper()
	st, err := e.a.Stage(bytes.NewReader(zipOf(e.t, files)), "g.zip")
	if err != nil {
		e.t.Fatal(err)
	}
	id, err := e.a.Commit(st.ID, app.CommitOptions{Meta: app.GameMeta{Title: title}, Entry: "index.html"})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

const page = "<!doctype html><html><head><title>g</title></head><body><script src=\"game.js\"></script></body></html>"

func TestFirstRunSetupGate(t *testing.T) {
	e := newEnv(t)
	if w := e.do(e.app, req{path: "/"}); w.Code != 303 || w.Header().Get("Location") != "/setup" {
		t.Fatalf("first run redirect: %d %s", w.Code, w.Header().Get("Location"))
	}
	form := url.Values{"name": {"Mallory"}, "email": {"mallory@example.com"}, "password": {"password-123"}, "password2": {"password-123"}}
	notLocal := []req{
		{remote: "192.168.1.50:4000", host: "192.168.1.10:8484"},                                            // another device on the LAN
		{hdr: map[string]string{"X-Forwarded-For": "203.0.113.9"}},                                          // through a reverse proxy
		{host: "evil.example:8484"},                                                                         // DNS rebinding
		{remote: "192.168.1.50:4000", host: "192.168.1.10:8484", form: url.Values{"setup_code": {"guess"}}}, // wrong code
	}
	for i, q := range notLocal {
		q.method, q.path = "POST", "/setup"
		f := url.Values{}
		for k, v := range form {
			f[k] = v
		}
		for k, v := range q.form {
			f[k] = v
		}
		q.form = f
		e.do(e.app, q)
		if e.a.SetupDone() {
			t.Fatalf("case %d: setup succeeded without the setup code", i)
		}
	}
	// With the console code, a remote device may set up.
	form.Set("setup_code", e.a.SetupToken())
	w := e.do(e.app, req{method: "POST", path: "/setup", form: form, remote: "192.168.1.50:4000", host: "192.168.1.10:8484"})
	if !e.a.SetupDone() || w.Code != 303 {
		t.Fatalf("setup with code failed: %d", w.Code)
	}
	var c *http.Cookie
	for _, k := range w.Result().Cookies() {
		if k.Name == cookieName {
			c = k
		}
	}
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("session cookie flags: %+v", c)
	}
	// Setup cannot be repeated.
	if w := e.do(e.app, req{method: "POST", path: "/setup", form: form}); w.Code != 403 {
		t.Fatalf("second setup: %d", w.Code)
	}
	if strings.Contains(e.logs.String(), "password-123") || strings.Contains(e.logs.String(), c.Value) {
		t.Fatal("secret written to the log")
	}
}

func TestSecureCookieBehindHTTPS(t *testing.T) {
	e := newEnv(t)
	e.owner()
	e.s.cfg.TrustProxy = true
	w := e.do(e.app, req{method: "POST", path: "/login", form: url.Values{"email": {"owner@example.com"}, "password": {"password-123"}}, hdr: map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "203.0.113.9"}})
	cs := w.Result().Cookies()
	if len(cs) == 0 || !cs[0].Secure {
		t.Fatalf("cookie not marked Secure behind HTTPS: %+v", cs)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	w := e.as(o, req{path: "/"})
	if w.Code != 200 {
		t.Fatalf("library: %d", w.Code)
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "frame-src http://127.0.0.1:8485", "form-action 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(strings.Split(strings.Split(csp, "script-src")[1], ";")[0], "unsafe") {
		t.Error("launcher allows inline or eval scripts")
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("missing hardening headers")
	}
	if strings.Contains(w.Body.String(), rawTokens[o]) {
		t.Error("session token rendered into the page")
	}
}

func TestCSRFAndCrossOrigin(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	gid := e.install("Victim", map[string]string{"index.html": page})
	del := "/games/" + gid + "/delete"
	exists := func() bool { _, err := e.a.GetGame(gid, ""); return err == nil }

	cases := map[string]req{
		"no token":           {csrf: "-"},
		"wrong token":        {csrf: "AAAAAAAAAAAAAAAAAAAAAAAA"},
		"sandboxed frame":    {hdr: map[string]string{"Origin": "null"}},
		"other site":         {hdr: map[string]string{"Origin": "https://evil.example"}},
		"game origin":        {hdr: map[string]string{"Origin": "http://127.0.0.1:8485"}},
		"fetch metadata":     {hdr: map[string]string{"Sec-Fetch-Site": "cross-site"}},
		"same-site not same": {hdr: map[string]string{"Sec-Fetch-Site": "same-site"}},
	}
	for name, q := range cases {
		q.method, q.path, q.cookie = "POST", del, rawTokens[o]
		switch q.csrf {
		case "-":
			q.csrf = ""
		case "":
			q.csrf = o.CSRF // a valid token must not rescue a cross-origin request
		}
		q.form = url.Values{"confirm": {"REMOVE"}}
		if w := e.do(e.app, q); w.Code != 403 {
			t.Errorf("%s: status %d", name, w.Code)
		}
		if !exists() {
			t.Fatalf("%s: game was deleted", name)
		}
	}
	// A GET never changes state.
	if w := e.as(o, req{path: del}); w.Code == 200 || !exists() {
		t.Fatalf("GET on a mutation route: %d", w.Code)
	}
	// Same origin + token (as a form field) works.
	w := e.do(e.app, req{method: "POST", path: del, cookie: rawTokens[o], form: url.Values{"_csrf": {o.CSRF}, "confirm": {"REMOVE"}},
		hdr: map[string]string{"Origin": "http://127.0.0.1:8484", "Sec-Fetch-Site": "same-origin"}})
	if exists() {
		t.Fatalf("legitimate delete failed: %d %s", w.Code, w.Body.String())
	}
}

func TestAnonymousSeesNothing(t *testing.T) {
	e := newEnv(t)
	e.owner()
	gid := e.install("Secret Game", map[string]string{"index.html": page})
	gets := []string{"/", "/library/grid", "/add", "/games/" + gid, "/games/" + gid + "/export", "/history", "/invitations", "/settings/general",
		"/settings/backup", "/dev/sdk/flyplay.js", "/dev/template.zip", "/play/" + gid, "/media/cover/" + gid, "/guest", "/api/controllers"}
	for _, p := range gets {
		w := e.do(e.app, req{path: p})
		if w.Code == 200 || strings.Contains(w.Body.String(), "Secret Game") {
			t.Errorf("anonymous GET %s: %d", p, w.Code)
		}
	}
	posts := []string{"/games/" + gid + "/delete", "/invitations", "/settings/backup/create", "/api/play/start", "/api/import/stage", "/account/password", "/account/delete", "/settings/accounts/registration"}
	for _, p := range posts {
		if w := e.do(e.app, req{method: "POST", path: p, json: `{"gameId":"` + gid + `"}`}); w.Code != 401 {
			t.Errorf("anonymous POST %s: %d", p, w.Code)
		}
	}
	if w := e.do(e.app, req{path: "/", cookie: "forged-session-token"}); w.Code != 303 {
		t.Errorf("forged cookie: %d", w.Code)
	}
	if w := e.do(e.app, req{path: "/healthz"}); w.Code != 200 || strings.Contains(w.Body.String(), "Secret") {
		t.Errorf("healthz: %d", w.Code)
	}
}

func TestGuestCannotReachOwnerSurface(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	shared := e.install("Shared Game", map[string]string{"index.html": page, "game.js": "1"})
	private := e.install("Private Game", map[string]string{"index.html": page})
	inv, code, err := e.a.CreateInvitation(shared, "", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := e.do(e.app, req{method: "POST", path: "/join", form: url.Values{"code": {code}, "name": {"Guest"}}, remote: "192.168.1.77:5000", host: "192.168.1.10:8484"})
	if w.Code != 303 || w.Header().Get("Location") != "/guest" {
		t.Fatalf("join: %d %s", w.Code, w.Body.String())
	}
	g := e.session(w.Result().Cookies()[0].Value)
	if g.IsOwner() {
		t.Fatal("guest got an owner session")
	}
	if strings.Contains(e.logs.String(), code) || strings.Contains(e.logs.String(), strings.ReplaceAll(code, "-", "")) {
		t.Fatal("invitation code written to the log")
	}

	// What a guest may do.
	if w := e.as(g, req{path: "/guest"}); w.Code != 200 || !strings.Contains(w.Body.String(), "Shared Game") || strings.Contains(w.Body.String(), "Private Game") {
		t.Fatalf("guest home: %d", w.Code)
	}
	if w := e.as(g, req{path: "/play/" + shared}); w.Code != 200 {
		t.Fatalf("guest play page: %d", w.Code)
	}

	// Owner-only pages and data, addressed directly.
	ownerGets := []string{"/library/grid", "/library/grid?q=Private", "/add", "/games/" + shared, "/games/" + private, "/games/" + shared + "/export",
		"/history", "/invitations", "/settings", "/settings/general", "/settings/profiles", "/settings/storage", "/settings/network", "/settings/backup",
		"/settings/developer", "/dev/sdk/flyplay.js", "/dev/template.zip", "/dev/game.schema.json", "/dev/docs/sdk", "/import/anything",
		"/settings/backup/flyplay-backup-20200101-000000.zip/download"}
	for _, p := range ownerGets {
		w := e.as(g, req{path: p})
		if w.Code != 403 || strings.Contains(w.Body.String(), "Private Game") {
			t.Errorf("guest GET %s: %d", p, w.Code)
		}
	}
	if w := e.as(g, req{path: "/"}); w.Code != 303 || w.Header().Get("Location") != "/guest" {
		t.Errorf("guest at /: %d", w.Code)
	}
	ownerPosts := []string{"/games/" + shared + "/delete", "/games/" + shared + "/meta", "/games/" + shared + "/network", "/games/" + shared + "/favorite",
		"/games/" + private + "/delete", "/invitations", "/invitations/" + inv.ID + "/revoke", "/invitations/" + inv.ID + "/delete",
		"/settings/general", "/account/password", "/account/delete", "/account/profile", "/settings/accounts/registration", "/settings/profiles", "/settings/profiles/" + o.Profile.ID + "/delete",
		"/settings/profiles/" + o.Profile.ID + "/switch", "/settings/storage/orphans", "/settings/backup/create", "/settings/backup/x.zip/restore",
		"/api/import/stage", "/api/backup/upload", "/api/dev/validate", "/collections", "/import/x", "/games/" + shared + "/saves/delete"}
	for _, p := range ownerPosts {
		if w := e.as(g, req{method: "POST", path: p, form: url.Values{"confirm": {"REMOVE"}, "password": {"hacked-12345"}, "name": {"x"}}}); w.Code != 403 {
			t.Errorf("guest POST %s: %d", p, w.Code)
		}
	}
	if e.a.GameCount() != 2 {
		t.Fatal("a guest request changed the library")
	}
	if _, err := e.a.Login("owner@example.com", "password-123", "1.1.1.1"); err != nil {
		t.Fatal("a guest request changed the owner password")
	}

	// Other games: same answer as for a game that does not exist.
	for _, p := range []string{"/play/" + private, "/media/cover/" + private, "/media/shot/" + private + "/0", "/play/doesnotexist"} {
		if w := e.as(g, req{path: p}); w.Code != 404 {
			t.Errorf("guest GET %s: %d", p, w.Code)
		}
	}
	if w := e.as(g, req{method: "POST", path: "/api/play/start", json: `{"gameId":"` + private + `","mode":"new"}`}); w.Code != 404 {
		t.Errorf("guest started a private game: %d", w.Code)
	}

	// The owner's play session is not usable by id.
	ops, _ := e.a.StartPlay(o, shared, "new")
	e.a.RPC(o, ops.SessionID, "save.set", json.RawMessage(`{"slot":"checkpoint","data":{"owner":true}}`))
	for _, q := range []req{
		{path: "/api/play/" + ops.SessionID + "/rpc", json: `{"method":"save.get","params":{"slot":"checkpoint"}}`},
		{path: "/api/play/" + ops.SessionID + "/rpc", json: `{"method":"save.delete","params":{"slot":"checkpoint"}}`},
		{path: "/api/play/" + ops.SessionID + "/heartbeat", json: `{"active":true}`},
		{path: "/api/play/" + ops.SessionID + "/end", json: `{}`},
	} {
		q.method = "POST"
		if w := e.as(g, q); w.Code != 404 && w.Code != 403 {
			t.Errorf("guest on owner session %s: %d %s", q.path, w.Code, w.Body.String())
		}
	}
	if _, ok := e.a.ResolveToken(ops.Token); !ok {
		t.Fatal("guest ended the owner's session")
	}

	// Guest plays the shared game; the start response carries nothing sensitive.
	w = e.as(g, req{method: "POST", path: "/api/play/start", json: `{"gameId":"` + shared + `","mode":"new"}`})
	if w.Code != 200 {
		t.Fatalf("guest start: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, secret := range []string{rawTokens[g], g.CSRF, rawTokens[o], "password"} {
		if strings.Contains(body, secret) {
			t.Fatalf("play start response leaks %q", secret)
		}
	}
	var started struct {
		SessionID string `json:"sessionId"`
		URL       string `json:"url"`
	}
	json.Unmarshal(w.Body.Bytes(), &started)
	u, err := url.Parse(started.URL)
	if err != nil || u.Host != "192.168.1.10:8485" && u.Host != "127.0.0.1:8485" {
		t.Fatalf("game url: %q", started.URL)
	}
	if w := e.do(e.game, req{path: u.Path, host: u.Host}); w.Code != 200 {
		t.Fatalf("guest game file: %d", w.Code)
	}
	if w := e.as(g, req{method: "POST", path: "/api/play/" + started.SessionID + "/rpc", json: `{"method":"save.get","params":{"slot":"checkpoint"}}`}); w.Code != 200 || strings.Contains(w.Body.String(), "owner") {
		t.Fatalf("guest read the owner's save: %d %s", w.Code, w.Body.String())
	}

	// Revoke: everything stops at once.
	if w := e.as(o, req{method: "POST", path: "/invitations/" + inv.ID + "/revoke"}); w.Code >= 400 {
		t.Fatalf("revoke: %d", w.Code)
	}
	if w := e.do(e.game, req{path: u.Path, host: u.Host}); w.Code != 403 {
		t.Errorf("game file after revoke: %d", w.Code)
	}
	if w := e.do(e.app, req{path: "/guest", cookie: rawTokens[g]}); w.Code != 303 {
		t.Errorf("guest page after revoke: %d", w.Code)
	}
	if w := e.do(e.app, req{method: "POST", path: "/api/play/" + started.SessionID + "/rpc", cookie: rawTokens[g], csrf: g.CSRF, json: `{"method":"save.list"}`}); w.Code != 401 {
		t.Errorf("guest rpc after revoke: %d", w.Code)
	}
}

func TestGameOrigin(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	gid := e.install("Web Game", map[string]string{"index.html": page, "game.js": "console.log(1)", "mod/data.json": "{}", "a.wasm": "\x00asm", "x.unknownext": "?"})
	other := e.install("Other", map[string]string{"index.html": page, "secret.txt": "other game"})
	ps, err := e.a.StartPlay(o, gid, "new")
	if err != nil {
		t.Fatal(err)
	}
	base := "/g/" + ps.Token + "/"
	get := func(p string, hdr map[string]string) *httptest.ResponseRecorder {
		return e.do(e.game, req{path: p, host: "127.0.0.1:8485", hdr: hdr})
	}

	w := get(base+"index.html", map[string]string{"Cookie": cookieName + "=" + rawTokens[o]})
	if w.Code != 200 {
		t.Fatalf("index: %d", w.Code)
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"sandbox allow-scripts allow-pointer-lock", "frame-ancestors http://127.0.0.1:8484", "object-src 'none'", "form-action 'none'", "connect-src http://127.0.0.1:8485 data: blob:;"} {
		if !strings.Contains(csp, want) {
			t.Errorf("game CSP lacks %q:\n%s", want, csp)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "https:") || strings.Contains(csp, "*") {
		t.Errorf("game CSP too permissive: %s", csp)
	}
	body := w.Body.String()
	if !strings.Contains(body, "__flyplay") && !strings.Contains(body, "localStorage") {
		t.Error("compatibility shim not injected")
	}
	if strings.Index(body, "<script") > strings.Index(body, `src="game.js"`) {
		t.Error("shim must run before game scripts")
	}
	for _, secret := range []string{rawTokens[o], o.CSRF, o.Profile.ID} {
		if strings.Contains(body, secret) {
			t.Errorf("game document contains launcher secret %q", secret)
		}
	}
	if len(w.Result().Cookies()) != 0 {
		t.Error("game origin sets cookies")
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Error("game origin allows credentialed CORS")
	}

	types := map[string]string{"game.js": "text/javascript", "mod/data.json": "application/json", "a.wasm": "application/wasm", "x.unknownext": "application/octet-stream"}
	for f, ct := range types {
		w := get(base+f, nil)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), ct) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %s", f, w.Code, w.Header().Get("Content-Type"))
		}
		if w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s served without CSP", f)
		}
	}

	g, _ := e.a.GetGame(other, "")
	escapes := []string{base + "../../flyplay.db", base + "..%2f..%2fflyplay.db", base + "%2e%2e/%2e%2e/flyplay.db", base + "..\\..\\flyplay.db",
		base + "../" + g.CurrentVersionID + "/secret.txt", base + "../../" + other + "/" + g.CurrentVersionID + "/secret.txt", base + "secret.txt",
		"/g/" + other + "/index.html", "/g/" + gid + "/index.html", "/g//index.html", "/flyplay.db", "/", "/api/play/start", "/settings/general"}
	for _, p := range escapes {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8485/", nil)
		r.URL.Opaque = p // keep the raw path exactly as an attacker would send it
		r.RequestURI = p
		if u, err := url.ParseRequestURI(p); err == nil {
			r.URL = u
		}
		w := httptest.NewRecorder()
		e.game.ServeHTTP(w, r)
		b := w.Body.String()
		if w.Code == 200 && (strings.Contains(b, "other game") || strings.Contains(b, "SQLite format")) {
			t.Errorf("escape via %q", p)
		}
		if w.Code == 200 && !strings.Contains(b, "<title>g</title>") {
			t.Errorf("unexpected 200 for %q", p)
		}
	}
	if w := e.do(e.game, req{method: "POST", path: base + "index.html"}); w.Code != 405 {
		t.Errorf("POST to game origin: %d", w.Code)
	}

	// The launcher never serves game files and the game origin never serves the launcher.
	if w := e.as(o, req{path: base + "index.html"}); w.Code != 404 {
		t.Errorf("launcher origin served a game file: %d", w.Code)
	}

	// Network toggle widens only what it says.
	if err := e.a.SetAllowNetwork(gid, true); err != nil {
		t.Fatal(err)
	}
	ps2, _ := e.a.StartPlay(o, gid, "new")
	csp = get("/g/"+ps2.Token+"/index.html", nil).Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src http://127.0.0.1:8485 data: blob: https:") || !strings.Contains(csp, "sandbox allow-scripts allow-pointer-lock") || strings.Contains(csp, "allow-same-origin") {
		t.Errorf("CSP with network allowed: %s", csp)
	}

	// Tokens die with the session.
	e.a.EndPlay(o, ps.SessionID, true, nil)
	w = get(base+"index.html", nil)
	if w.Code != 403 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("ended session: %d", w.Code)
	}
	if w := get("/g/"+strings.Repeat("A", len(ps.Token))+"/index.html", nil); w.Code != 403 {
		t.Errorf("guessed token: %d", w.Code)
	}
}

func TestMetadataIsEscaped(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	evil := `"><script>alert(1)</script><img src=x onerror=alert(2)>`
	gid := e.install(evil, map[string]string{"index.html": page})
	e.a.UpdateGameMeta(gid, app.GameMeta{Title: evil, Description: evil, Author: evil, Genres: []string{evil}})
	for _, p := range []string{"/", "/library/grid?q=script", "/games/" + gid, "/play/" + gid, "/history", "/invitations", "/settings/storage"} {
		w := e.as(o, req{path: p})
		if w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
			continue
		}
		b := w.Body.String()
		if strings.Contains(b, "<script>alert(1)") || strings.Contains(b, "<img src=x onerror") {
			t.Errorf("%s renders unescaped metadata", p)
		}
	}
}

func TestPlayAPIOverHTTP(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	gid := e.install("Api Game", map[string]string{"index.html": page})
	w := e.as(o, req{method: "POST", path: "/api/play/start", json: `{"gameId":"` + gid + `","mode":"new"}`})
	var st struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(w.Body.Bytes(), &st)
	if w.Code != 200 || st.SessionID == "" {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	rpc := func(body string) (int, map[string]any) {
		w := e.as(o, req{method: "POST", path: "/api/play/" + st.SessionID + "/rpc", json: body})
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if c, out := rpc(`{"method":"score.submit","params":{"value":42}}`); c != 200 || out["result"].(map[string]any)["best"].(float64) != 42 {
		t.Fatalf("score: %d %v", c, out)
	}
	if c, out := rpc(`{"method":"score.submit","params":{"value":"x"}}`); c != 400 || out["code"] != "invalid" {
		t.Fatalf("bad score: %d %v", c, out)
	}
	if c, out := rpc(`{"method":"library.list"}`); c != 400 || out["code"] != "invalid" {
		t.Fatalf("unknown method: %d %v", c, out)
	}
	if c, _ := rpc(`not json`); c != 400 {
		t.Fatalf("garbage body: %d", c)
	}
	if c, out := rpc(`{"method":"save.set","params":{"slot":"big","data":"` + strings.Repeat("x", 20<<10) + `"}}`); c != 413 || out["code"] != "too_large" {
		t.Fatalf("oversized save: %d %v", c, out)
	}
	if w := e.as(o, req{method: "POST", path: "/api/play/" + st.SessionID + "/end", json: `{}`}); w.Code >= 400 {
		t.Fatalf("end: %d", w.Code)
	}
	if c, out := rpc(`{"method":"score.submit","params":{"value":1}}`); c != 410 || out["code"] != "session_ended" {
		t.Fatalf("rpc after end: %d %v", c, out)
	}
}

func TestHealthAndStatic(t *testing.T) {
	e := newEnv(t)
	for _, h := range []http.Handler{e.app, e.game} {
		if w := e.do(h, req{path: "/healthz"}); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok"`) {
			t.Fatalf("healthz: %d", w.Code)
		}
	}
	if w := e.do(e.app, req{path: "/static/js/app.js"}); w.Code != 200 {
		t.Fatalf("static: %d", w.Code)
	}
	if w := e.do(e.app, req{path: "/static/../../go.mod"}); w.Code == 200 {
		t.Fatal("static traversal")
	}
}
