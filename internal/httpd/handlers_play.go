package httpd

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"flyarcade"
	"flyarcade/internal/app"
)

func (s *Server) playPage(w http.ResponseWriter, r *http.Request) {
	ses := sess(r)
	id := r.PathValue("id")
	if !s.app.CanPlay(ses, id) {
		// Same response whether or not the game exists.
		s.fail(w, r, app.ErrNotFound)
		return
	}
	g, err := s.app.GetGame(id, ses.Profile.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mode := "new"
	if r.URL.Query().Get("mode") == "continue" {
		mode = "continue"
	}
	exit := "/games/" + g.ID
	if !ses.IsOwner() {
		exit = "/guest"
	}
	s.render(w, r, "play", map[string]any{"Title": g.Title, "Game": g, "Mode": mode, "Exit": exit, "Sandbox": gameSandbox})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return app.Invalid("malformed JSON body")
	}
	return nil
}

func (s *Server) playStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		GameID string `json:"gameId"`
		Mode   string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		s.jsonError(w, r, err)
		return
	}
	ses := sess(r)
	if !s.app.CanPlay(ses, in.GameID) {
		s.jsonError(w, r, app.ErrNotFound)
		return
	}
	ps, err := s.app.StartPlay(ses, in.GameID, in.Mode)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	segs := strings.Split(ps.Entry, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	g := ps.Game
	pkg := g.PackageID
	if pkg == "" {
		pkg = "local-" + g.ID
	}
	writeJSON(w, 200, map[string]any{
		"sessionId":        ps.SessionID,
		"url":              s.gameOrigin(r) + "/g/" + ps.Token + "/" + strings.Join(segs, "/"),
		"heartbeatSeconds": 10,
		// Everything the game is told about the platform. No ids, tokens or
		// credentials of the launcher are included.
		"platform": map[string]any{
			"protocol":     flyarcade.ProtocolVersion,
			"sdkVersion":   flyarcade.SDKVersion,
			"host":         map[string]any{"name": "FlyArcade", "version": flyarcade.Version},
			"player":       map[string]any{"name": ses.Profile.Name, "guest": !ses.IsOwner()},
			"game":         map[string]any{"id": pkg, "title": g.Title, "version": g.Version, "saveSchemaVersion": g.SaveSchemaVersion},
			"launch":       ps.Launch,
			"limits":       map[string]any{"saveBytes": s.cfg.MaxSaveKB << 10, "saveSlots": 20},
			"capabilities": map[string]bool{"score": true, "save": true, "achievements": true, "input": true, "lifecycle": true, "audio": true},
		},
	})
}

func (s *Server) playHeartbeat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Active bool `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		s.jsonError(w, r, err)
		return
	}
	if err := s.app.Heartbeat(sess(r), r.PathValue("sid"), in.Active); err != nil {
		s.jsonError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) playEnd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Active   bool     `json:"active"`
		Observed []string `json:"observed"`
	}
	if err := readJSON(r, &in); err != nil {
		s.jsonError(w, r, err)
		return
	}
	if len(in.Observed) > 32 {
		in.Observed = in.Observed[:32]
	}
	if err := s.app.EndPlay(sess(r), r.PathValue("sid"), in.Active, in.Observed); err != nil {
		s.jsonError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) playRPC(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := readJSON(r, &in); err != nil {
		s.jsonError(w, r, err)
		return
	}
	res, err := s.app.RPC(sess(r), r.PathValue("sid"), in.Method, in.Params)
	if err != nil {
		code := "error"
		switch s.status(err) {
		case 400:
			code = "invalid"
		case 403, 404:
			code = "forbidden"
		case 410:
			code = "session_ended"
		case 413:
			code = "too_large"
		}
		writeJSON(w, s.status(err), map[string]any{"error": s.publicMessage(r, err), "code": code})
		return
	}
	writeJSON(w, 200, map[string]any{"result": res})
}

func (s *Server) controllersGet(w http.ResponseWriter, r *http.Request) {
	m, err := s.app.ControllerMappings(sess(r).Profile.ID)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"mappings": m})
}

func (s *Server) controllersPut(w http.ResponseWriter, r *http.Request) {
	var in struct {
		GameID       string          `json:"gameId"`
		ControllerID string          `json:"controllerId"`
		Mapping      json.RawMessage `json:"mapping"`
	}
	if err := readJSON(r, &in); err != nil {
		s.jsonError(w, r, err)
		return
	}
	ses := sess(r)
	if in.GameID != "" && !s.app.CanPlay(ses, in.GameID) {
		s.jsonError(w, r, app.ErrNotFound)
		return
	}
	if err := s.app.SetControllerMapping(ses.Profile.ID, in.GameID, in.ControllerID, in.Mapping); err != nil {
		s.jsonError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
