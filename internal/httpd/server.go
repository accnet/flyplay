// Package httpd is the HTTP transport: the launcher (admin origin) and the
// isolated game file server (game origin).
package httpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flyplay"
	"flyplay/internal/app"
)

type Server struct {
	app    *app.App
	cfg    app.Config
	log    *slog.Logger
	tpl    map[string]*template.Template
	static fs.FS
	shim   string
}

type ctxKey int

const sessKey ctxKey = 1

const cookieName = "fp_session"

func New(a *app.App) (*Server, error) {
	s := &Server{app: a, cfg: a.Cfg, log: a.Log}
	var err error
	if s.static, err = fs.Sub(flyplay.Assets, "web/static"); err != nil {
		return nil, err
	}
	shim, err := fs.ReadFile(s.static, "js/compat-shim.js")
	if err != nil {
		return nil, err
	}
	s.shim = string(shim)
	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	return s, nil
}

func sess(r *http.Request) *app.Session {
	v, _ := r.Context().Value(sessKey).(*app.Session)
	return v
}

// ---- origins ----

func (s *Server) scheme(r *http.Request) string {
	if r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		return "https"
	}
	return "http"
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		if strings.Contains(h, ":") {
			return "[" + h + "]"
		}
		return h
	}
	return hostport
}

// gameOrigin is the origin games are loaded from: never the launcher origin.
func (s *Server) gameOrigin(r *http.Request) string {
	if s.cfg.GamePublicURL != "" {
		return s.cfg.GamePublicURL
	}
	return fmt.Sprintf("%s://%s:%d", s.scheme(r), hostOnly(r.Host), s.cfg.GamePort)
}

// appOrigin is the launcher origin as seen from a request to the game server.
func (s *Server) appOrigin(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL
	}
	return fmt.Sprintf("%s://%s:%d", s.scheme(r), hostOnly(r.Host), s.cfg.Port)
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// isLocal reports a direct connection from this machine (no proxy in between).
func (s *Server) isLocal(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Real-IP") != "" {
		return false
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	// The address bar must also name this machine; otherwise a web page that
	// re-points its own hostname at 127.0.0.1 (DNS rebinding) would count as local.
	host := strings.Trim(hostOnly(r.Host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	hip := net.ParseIP(host)
	return hip != nil && hip.IsLoopback()
}

// ---- responses ----

func (s *Server) status(err error) int {
	switch {
	case err == nil:
		return 200
	case errors.Is(err, app.ErrNotFound):
		return 404
	case errors.Is(err, app.ErrForbidden):
		return 403
	case errors.Is(err, app.ErrInvalid):
		return 400
	case errors.Is(err, app.ErrConflict):
		return 409
	case errors.Is(err, app.ErrRateLimit):
		return 429
	case errors.Is(err, app.ErrTooLarge):
		return 413
	case errors.Is(err, app.ErrGone):
		return 410
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return 413
	}
	return 500
}

// publicMessage hides internal details of unexpected errors.
func (s *Server) publicMessage(r *http.Request, err error) string {
	code := s.status(err)
	if code == 500 {
		s.log.Error("request failed", "path", r.URL.Path, "err", err)
		return "Something went wrong on the server. Check the server log for details."
	}
	msg := err.Error()
	for _, p := range []string{"invalid input: ", "forbidden: ", "conflict: ", "too large: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	if msg == "" {
		msg = http.StatusText(code)
	}
	return strings.ToUpper(msg[:1]) + msg[1:]
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) jsonError(w http.ResponseWriter, r *http.Request, err error) {
	writeJSON(w, s.status(err), map[string]any{"error": s.publicMessage(r, err)})
}

func wantsJSON(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json")
}

// fail renders an error as JSON, an HTMX-friendly fragment or a full page.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if wantsJSON(r) {
		s.jsonError(w, r, err)
		return
	}
	code := s.status(err)
	msg := s.publicMessage(r, err)
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Reswap", "none")
		w.Header().Set("HX-Trigger", `{"fp-toast":`+strconv.Quote(msg)+`}`)
		w.WriteHeader(code)
		return
	}
	w.WriteHeader(code)
	s.render(w, r, "error", map[string]any{"Code": code, "Message": msg})
}

// back redirects with a flash message (used after form posts).
func (s *Server) back(w http.ResponseWriter, r *http.Request, to, flash string, err error) {
	if err != nil {
		flash = "!" + s.publicMessage(r, err)
	}
	if flash != "" {
		http.SetCookie(w, &http.Cookie{Name: "fp_flash", Value: url.QueryEscape(flash), Path: "/", MaxAge: 30, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Redirect", to)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", MaxAge: int(ttl.Seconds()), HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.scheme(r) == "https" || strings.HasPrefix(s.cfg.PublicURL, "https://")})
	s.app.TagSession(token, r.UserAgent())
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// ---- middleware ----

// streamRoutes accept large bodies and therefore must carry the CSRF token in a header.
func isStreamRoute(p string) bool {
	return p == "/api/import/stage" || p == "/api/dev/validate" || p == "/api/backup/upload"
}

func (s *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic", "path", r.URL.Path, "err", rec)
				http.Error(w, "internal error", 500)
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=(), payment=(), usb=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; "+
			"connect-src 'self'; frame-src "+s.gameOrigin(r)+"; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'")

		// The restore handler takes the maintenance lock exclusively itself.
		if !(r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/settings/backup/") && strings.HasSuffix(r.URL.Path, "/restore")) {
			s.app.Maint.RLock()
			defer s.app.Maint.RUnlock()
		}

		unsafe := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if unsafe {
			if !s.sameOrigin(r) {
				http.Error(w, "cross-origin request rejected", http.StatusForbidden)
				return
			}
			if !isStreamRoute(r.URL.Path) {
				r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
			}
		}
		if c, err := r.Cookie(cookieName); err == nil {
			if ses, err := s.app.Authenticate(c.Value); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), sessKey, ses))
			} else if !errors.Is(err, app.ErrNotFound) {
				s.fail(w, r, err)
				return
			}
		}
		if ses := sess(r); unsafe && ses != nil {
			tok := r.Header.Get("X-CSRF-Token")
			if tok == "" && !isStreamRoute(r.URL.Path) {
				tok = r.FormValue("_csrf")
			}
			if tok == "" || tok != ses.CSRF {
				http.Error(w, "invalid or missing CSRF token; reload the page", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects state-changing requests issued by another origin
// (including the opaque "null" origin of sandboxed game frames).
func (s *Server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true // non-browser client or same-origin navigation without Origin
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Host == r.Host {
		return true
	}
	if s.cfg.PublicURL != "" {
		if p, err := url.Parse(s.cfg.PublicURL); err == nil && p.Host == u.Host && p.Scheme == u.Scheme {
			return true
		}
	}
	return false
}

func (s *Server) owner(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ses := sess(r)
		switch {
		case ses == nil:
			s.needLogin(w, r)
		case !ses.IsOwner():
			// Guests get the same answer for existing and missing admin resources.
			s.fail(w, r, app.ErrForbidden)
		default:
			h(w, r)
		}
	}
}

// account admits the owner and members: people who signed in with an
// account. Invitation guests are refused like on owner routes.
func (s *Server) account(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ses := sess(r)
		switch {
		case ses == nil:
			s.needLogin(w, r)
		case !ses.HasAccount():
			s.fail(w, r, app.ErrForbidden)
		default:
			h(w, r)
		}
	}
}

func (s *Server) player(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sess(r) == nil {
			s.needLogin(w, r)
			return
		}
		h(w, r)
	}
}

func (s *Server) needLogin(w http.ResponseWriter, r *http.Request) {
	if wantsJSON(r) || r.Method != http.MethodGet {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in required."})
		return
	}
	to := "/login"
	if !s.app.SetupDone() {
		to = "/setup"
	}
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Redirect", to)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// AppHandler serves the launcher UI and API.
func (s *Server) AppHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", s.health)
	m.Handle("GET /static/", http.StripPrefix("/static/", s.staticHandler()))
	m.HandleFunc("GET /setup", s.setupPage)
	m.HandleFunc("POST /setup", s.setupPost)
	m.HandleFunc("GET /login", s.loginPage)
	m.HandleFunc("POST /login", s.loginPost)
	m.HandleFunc("POST /logout", s.logout)
	m.HandleFunc("GET /join", s.joinPage)
	m.HandleFunc("POST /join", s.joinPost)

	m.HandleFunc("GET /{$}", s.home)
	m.HandleFunc("GET /signup", s.signupPage)
	m.HandleFunc("POST /signup", s.signupPost)
	m.HandleFunc("GET /auth/google", s.googleStart)
	m.HandleFunc("GET /auth/google/callback", s.googleCallback)
	m.HandleFunc("GET /account", s.account(s.accountPage))
	m.HandleFunc("POST /account/profile", s.account(s.accountProfile))
	m.HandleFunc("POST /account/password", s.account(s.accountPassword))
	m.HandleFunc("POST /account/google/unlink", s.account(s.accountGoogleUnlink))
	m.HandleFunc("POST /account/sessions/revoke-others", s.account(s.accountSessionsRevokeOthers))
	m.HandleFunc("POST /account/sessions/{id}/revoke", s.account(s.accountSessionRevoke))
	m.HandleFunc("POST /account/delete", s.account(s.accountDelete))
	m.HandleFunc("GET /library/grid", s.account(s.libraryGrid))
	m.HandleFunc("GET /add", s.owner(s.addPage))
	m.HandleFunc("POST /api/import/stage", s.owner(s.importStage))
	m.HandleFunc("GET /import/{stage}", s.owner(s.importPreview))
	m.HandleFunc("POST /import/{stage}", s.owner(s.importCommit))
	m.HandleFunc("POST /import/{stage}/discard", s.owner(s.importDiscard))

	m.HandleFunc("GET /games/{id}", s.account(s.gamePage))
	m.HandleFunc("POST /games/{id}/meta", s.owner(s.gameMeta))
	m.HandleFunc("POST /games/{id}/cover", s.owner(s.gameCover))
	m.HandleFunc("POST /games/{id}/favorite", s.owner(s.gameFavorite))
	m.HandleFunc("POST /games/{id}/network", s.owner(s.gameNetwork))
	m.HandleFunc("POST /games/{id}/delete", s.owner(s.gameDelete))
	m.HandleFunc("GET /games/{id}/export", s.owner(s.gameExport))
	m.HandleFunc("POST /games/{id}/versions/{vid}/{action}", s.owner(s.gameVersionAction))
	m.HandleFunc("POST /games/{id}/collections", s.owner(s.gameCollections))
	m.HandleFunc("POST /games/{id}/saves/{action}", s.account(s.gameSaveAction))
	m.HandleFunc("POST /collections", s.owner(s.collectionCreate))
	m.HandleFunc("POST /collections/{id}/delete", s.owner(s.collectionDelete))

	m.HandleFunc("GET /history", s.account(s.historyPage))
	m.HandleFunc("GET /invitations", s.owner(s.invitationsPage))
	m.HandleFunc("POST /invitations", s.owner(s.invitationCreate))
	m.HandleFunc("POST /invitations/{id}/{action}", s.owner(s.invitationAction))

	m.HandleFunc("GET /settings", s.owner(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/settings/general", http.StatusSeeOther)
	}))
	m.HandleFunc("GET /settings/{section}", s.owner(s.settingsPage))
	m.HandleFunc("POST /settings/general", s.owner(s.settingsGeneral))
	m.HandleFunc("POST /settings/appearance", s.owner(s.settingsAppearance))
	m.HandleFunc("POST /settings/accounts/registration", s.owner(s.settingsRegistration))
	m.HandleFunc("POST /settings/accounts/{id}/{action}", s.owner(s.settingsUserAction))
	m.HandleFunc("POST /settings/profiles", s.owner(s.profileCreate))
	m.HandleFunc("POST /settings/profiles/{id}/{action}", s.owner(s.profileAction))
	m.HandleFunc("POST /settings/storage/{action}", s.owner(s.storageAction))
	m.HandleFunc("POST /settings/backup/create", s.owner(s.backupCreate))
	m.HandleFunc("POST /api/backup/upload", s.owner(s.backupUpload))
	m.HandleFunc("GET /settings/backup/{name}/download", s.owner(s.backupDownload))
	m.HandleFunc("POST /settings/backup/{name}/{action}", s.owner(s.backupAction))

	m.HandleFunc("GET /dev/sdk/{file}", s.owner(s.devSDK))
	m.HandleFunc("GET /dev/template.zip", s.owner(s.devTemplate))
	m.HandleFunc("GET /dev/game.schema.json", s.owner(s.devSchema))
	m.HandleFunc("GET /dev/docs/{doc}", s.owner(s.devDoc))
	m.HandleFunc("GET /dev/docs/{doc}/raw", s.owner(s.devDocRaw))
	m.HandleFunc("POST /api/dev/validate", s.owner(s.devValidate))

	m.HandleFunc("GET /guest", s.player(s.guestHome))
	m.HandleFunc("GET /play/{id}", s.player(s.playPage))
	m.HandleFunc("POST /api/play/start", s.player(s.playStart))
	m.HandleFunc("POST /api/play/{sid}/heartbeat", s.player(s.playHeartbeat))
	m.HandleFunc("POST /api/play/{sid}/end", s.player(s.playEnd))
	m.HandleFunc("POST /api/play/{sid}/rpc", s.player(s.playRPC))
	m.HandleFunc("GET /api/controllers", s.player(s.controllersGet))
	m.HandleFunc("PUT /api/controllers", s.player(s.controllersPut))
	m.HandleFunc("GET /media/cover/{id}", s.player(s.mediaCover))
	m.HandleFunc("GET /media/shot/{id}/{n}", s.player(s.mediaShot))

	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.fail(w, r, app.ErrNotFound) })
	return s.wrap(m)
}

func (s *Server) staticHandler() http.Handler {
	fsrv := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fsrv.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.app.Ping(); err != nil {
		writeJSON(w, 503, map[string]any{"status": "error"})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "ok", "version": flyplay.Version})
}

func formInt(r *http.Request, key string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.FormValue(key)))
	if err != nil {
		return def
	}
	return n
}
