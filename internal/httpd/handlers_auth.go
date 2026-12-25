package httpd

import (
	"net/http"
	"time"

	"flyplay/internal/app"
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ses := sess(r)
	switch {
	case ses == nil:
		s.needLogin(w, r)
	case ses.HasAccount():
		s.libraryPage(w, r)
	default:
		http.Redirect(w, r, "/guest", http.StatusSeeOther)
	}
}

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	if s.app.SetupDone() {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, "setup", map[string]any{"Title": "Welcome", "Local": s.isLocal(r)})
}

func (s *Server) setupPost(w http.ResponseWriter, r *http.Request) {
	if s.app.SetupDone() {
		s.fail(w, r, app.ErrForbidden)
		return
	}
	if r.FormValue("password") != r.FormValue("password2") {
		s.back(w, r, "/setup", "", app.Invalid("the two passwords do not match"))
		return
	}
	token, err := s.app.Setup(r.FormValue("name"), r.FormValue("email"), r.FormValue("password"), r.FormValue("setup_code"), s.isLocal(r))
	if err != nil {
		s.back(w, r, "/setup", "", err)
		return
	}
	s.setSessionCookie(w, r, token, 30*24*time.Hour)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if !s.app.SetupDone() {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if ses := sess(r); ses != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, "login", map[string]any{"Title": "Sign in", "Google": s.app.GoogleEnabled(), "Open": s.app.RegistrationOpen(), "NeedsEmail": s.app.OwnerNeedsEmail()})
}

func (s *Server) loginPost(w http.ResponseWriter, r *http.Request) {
	token, err := s.app.Login(r.FormValue("email"), r.FormValue("password"), s.clientIP(r))
	if err != nil {
		s.back(w, r, "/login", "", err)
		return
	}
	s.setSessionCookie(w, r, token, 30*24*time.Hour)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.app.Logout(sess(r))
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) joinPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "join", map[string]any{"Title": "Join a game", "Code": r.URL.Query().Get("code")})
}

func (s *Server) joinPost(w http.ResponseWriter, r *http.Request) {
	token, _, err := s.app.Redeem(r.FormValue("code"), r.FormValue("name"), s.clientIP(r))
	if err != nil {
		s.back(w, r, "/join", "", err)
		return
	}
	// Redeeming replaces whatever session this browser had.
	s.app.Logout(sess(r))
	s.setSessionCookie(w, r, token, 30*24*time.Hour)
	http.Redirect(w, r, "/guest", http.StatusSeeOther)
}

func (s *Server) guestHome(w http.ResponseWriter, r *http.Request) {
	ses := sess(r)
	if ses.HasAccount() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	g, err := s.app.GetGame(ses.GuestGameID, ses.Profile.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.app.Stats(ses.Profile.ID, g)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "guest", map[string]any{"Title": g.Title, "Game": g, "Stats": st})
}
