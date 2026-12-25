package httpd

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"flyplay/internal/app"
)

func (s *Server) libraryData(r *http.Request) (map[string]any, error) {
	ses := sess(r)
	q := r.URL.Query()
	lq := app.ListQuery{Search: q.Get("q"), Sort: q.Get("sort"), Favorites: q.Get("fav") == "1", Collection: q.Get("collection"), Genre: q.Get("genre")}
	if lq.Sort == "" {
		lq.Sort = "recent"
	}
	games, err := s.app.ListGames(ses.Profile.ID, lq)
	if err != nil {
		return nil, err
	}
	view := q.Get("view")
	if view != "list" && view != "grid" {
		view = s.app.SettingOr("library_view", "grid")
	}
	return map[string]any{"Games": games, "Query": lq, "ViewMode": view, "Filtered": lq.Search != "" || lq.Favorites || lq.Collection != "" || lq.Genre != "",
		"CoverShape": s.app.SettingOr("cover_shape", "portrait")}, nil
}

func (s *Server) libraryPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.libraryData(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ses := sess(r)
	all, err := s.app.ListGames(ses.Profile.ID, app.ListQuery{Sort: "recent"})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var cont, recent []*app.Game
	for _, g := range all {
		if g.LastSave > 0 && len(cont) < 4 {
			cont = append(cont, g)
		}
		if g.LastPlayed > 0 && len(recent) < 8 {
			recent = append(recent, g)
		}
	}
	// Continue Playing is ordered by the most recent checkpoint.
	for i := 1; i < len(cont); i++ {
		for j := i; j > 0 && cont[j].LastSave > cont[j-1].LastSave; j-- {
			cont[j], cont[j-1] = cont[j-1], cont[j]
		}
	}
	cols, _ := s.app.ListCollections()
	// Genre shelves: the most common genres in the library, at most eight.
	count, genres := map[string]int{}, []string{}
	for _, g := range all {
		for _, x := range g.Genres {
			k := strings.ToLower(x)
			if count[k] == 0 {
				genres = append(genres, x)
			}
			count[k]++
		}
	}
	sort.SliceStable(genres, func(i, j int) bool { return count[strings.ToLower(genres[i])] > count[strings.ToLower(genres[j])] })
	if len(genres) > 8 {
		genres = genres[:8]
	}
	d["Genres"] = genres
	d["Title"], d["Active"] = "My Library", "library"
	d["Continue"], d["Recent"], d["Collections"], d["Total"] = cont, recent, cols, len(all)
	s.render(w, r, "library", d)
}

func (s *Server) libraryGrid(w http.ResponseWriter, r *http.Request) {
	d, err := s.libraryData(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d["Total"] = s.app.GameCount()
	s.render(w, r, "library#grid", d)
}

func (s *Server) addPage(w http.ResponseWriter, r *http.Request) {
	d := map[string]any{"Title": "Add Game", "Active": "add", "MaxUploadMB": s.cfg.MaxUploadMB}
	if id := r.URL.Query().Get("update"); id != "" {
		g, err := s.app.GetGame(id, "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d["Update"], d["Title"] = g, "Update "+g.Title
	}
	s.render(w, r, "add", d)
}

// uploadPart returns the first file part of a multipart upload as a stream.
func uploadPart(r *http.Request) (io.Reader, string, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", app.Invalid("expected a file upload")
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return nil, "", app.Invalid("no file was uploaded")
		}
		if p.FormName() == "file" && p.FileName() != "" {
			return p, p.FileName(), nil
		}
	}
}

func (s *Server) importStage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUploadMB<<20+1<<20)
	file, name, err := uploadPart(r)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	st, err := s.app.Stage(file, name)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	next := "/import/" + st.ID
	if u := r.URL.Query().Get("update"); u != "" {
		next += "?update=" + url.QueryEscape(u)
	}
	writeJSON(w, 200, map[string]any{"stage": st, "next": next})
}

func (s *Server) importPreview(w http.ResponseWriter, r *http.Request) {
	st, err := s.app.LoadStaged(r.PathValue("stage"))
	if err != nil {
		s.back(w, r, "/add", "", app.Invalid("that upload is no longer available; upload the game again"))
		return
	}
	d := map[string]any{"Title": "Import " + st.Title, "Active": "add", "Stage": st}
	if id := r.URL.Query().Get("update"); id != "" {
		g, err := s.app.GetGame(id, "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		imp, _ := s.app.UpdateImpact(st, id)
		d["Update"], d["Impact"] = g, imp
	}
	s.render(w, r, "import", d)
}

func (s *Server) importCommit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("stage")
	opt := app.CommitOptions{
		Meta: app.GameMeta{Title: r.FormValue("title"), Description: r.FormValue("description"), Author: r.FormValue("author"),
			Genres: app.SplitList(r.FormValue("genres")), Tags: app.SplitList(r.FormValue("tags")), Orientation: r.FormValue("orientation")},
		Entry:        r.FormValue("entry"),
		UpdateGameID: r.FormValue("update"),
	}
	gid, err := s.app.Commit(id, opt)
	if err != nil {
		to := "/import/" + id
		if opt.UpdateGameID != "" {
			to += "?update=" + opt.UpdateGameID
		}
		s.back(w, r, to, "", err)
		return
	}
	msg := "Game added to your library."
	if opt.UpdateGameID != "" {
		msg = "Game updated. Existing saves were kept."
	}
	s.back(w, r, "/games/"+gid, msg, nil)
}

func (s *Server) importDiscard(w http.ResponseWriter, r *http.Request) {
	s.app.DiscardStaged(r.PathValue("stage"))
	s.back(w, r, "/", "Import cancelled.", nil)
}

func (s *Server) gamePage(w http.ResponseWriter, r *http.Request) {
	ses := sess(r)
	g, err := s.app.GetGame(r.PathValue("id"), ses.Profile.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.app.Stats(ses.Profile.ID, g)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	versions, _ := s.app.ListVersions(g)
	cols, _ := s.app.GameCollections(g.ID)
	m := s.app.GameManifest(g)
	shots := 0
	if m != nil {
		shots = len(m.Screenshots)
	}
	s.render(w, r, "game", map[string]any{"Title": g.Title, "Active": "library", "Game": g, "Stats": st, "Versions": versions,
		"Collections": cols, "Shots": shots, "Features": app.KnownFeatures})
}

func (s *Server) gameMeta(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.app.UpdateGameMeta(id, app.GameMeta{Title: r.FormValue("title"), Description: r.FormValue("description"), Author: r.FormValue("author"),
		Genres: app.SplitList(r.FormValue("genres")), Tags: app.SplitList(r.FormValue("tags")), Orientation: r.FormValue("orientation")})
	s.back(w, r, "/games/"+id, "Details saved.", err)
}

func (s *Server) gameCover(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	f, _, err := r.FormFile("cover")
	if err != nil {
		s.back(w, r, "/games/"+id, "", app.Invalid("choose an image file"))
		return
	}
	defer f.Close()
	s.back(w, r, "/games/"+id, "Cover updated.", s.app.SetCover(id, f))
}

func (s *Server) gameFavorite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.app.GetGame(id, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.app.SetFavorite(id, !g.Favorite); err != nil {
		s.fail(w, r, err)
		return
	}
	g.Favorite = !g.Favorite
	if r.Header.Get("HX-Request") != "" {
		s.render(w, r, "game#favorite", map[string]any{"Game": g})
		return
	}
	s.back(w, r, "/games/"+id, "", nil)
}

func (s *Server) gameNetwork(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	allow := r.FormValue("allow") == "1"
	msg := "External network access blocked for this game."
	if allow {
		msg = "External network access allowed for this game."
	}
	s.back(w, r, "/games/"+id, msg, s.app.SetAllowNetwork(id, allow))
}

func (s *Server) gameDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.app.GetGame(id, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(r.FormValue("confirm")) != "REMOVE" {
		s.back(w, r, "/games/"+id, "", app.Invalid("type REMOVE to confirm"))
		return
	}
	if err := s.app.DeleteGame(id); err != nil {
		s.back(w, r, "/games/"+id, "", err)
		return
	}
	s.back(w, r, "/", g.Title+" was removed.", nil)
}

func (s *Server) gameExport(w http.ResponseWriter, r *http.Request) {
	g, err := s.app.GetGame(r.PathValue("id"), "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := g.PackageID
	if name == "" {
		name = "game-" + g.ID
	}
	if g.Version != "" {
		name += "-" + g.Version
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	if err := s.app.ExportGame(g, w); err != nil {
		s.log.Error("export", "game", g.ID, "err", err)
	}
}

func (s *Server) gameVersionAction(w http.ResponseWriter, r *http.Request) {
	id, vid := r.PathValue("id"), r.PathValue("vid")
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "activate":
		err, msg = s.app.ActivateVersion(id, vid), "Version activated."
	case "delete":
		err, msg = s.app.DeleteVersion(id, vid), "Version deleted."
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/games/"+id, msg, err)
}

func (s *Server) gameCollections(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.ParseForm()
	want := map[string]bool{}
	for _, c := range r.Form["collection"] {
		want[c] = true
	}
	cols, err := s.app.ListCollections()
	if err == nil {
		for _, c := range cols {
			if err = s.app.SetGameInCollection(c.ID, id, want[c.ID]); err != nil {
				break
			}
		}
	}
	s.back(w, r, "/games/"+id, "Collections updated.", err)
}

func (s *Server) gameSaveAction(w http.ResponseWriter, r *http.Request) {
	id, slot := r.PathValue("id"), r.FormValue("slot")
	pid := sess(r).Profile.ID
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "delete":
		_, err = s.app.DeleteSave(pid, id, slot)
		msg = "Save removed. Its last state can still be restored."
	case "restore":
		err, msg = s.app.RestoreSaveBackup(pid, id, slot), "Previous save state restored."
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/games/"+id, msg, err)
}

func (s *Server) collectionCreate(w http.ResponseWriter, r *http.Request) {
	_, err := s.app.CreateCollection(r.FormValue("name"))
	to := r.FormValue("return")
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		to = "/"
	}
	s.back(w, r, to, "Collection created.", err)
}

func (s *Server) collectionDelete(w http.ResponseWriter, r *http.Request) {
	s.back(w, r, "/", "Collection deleted. The games stay in your library.", s.app.DeleteCollection(r.PathValue("id")))
}

func (s *Server) historyPage(w http.ResponseWriter, r *http.Request) {
	ses := sess(r)
	who := r.URL.Query().Get("who")
	pid := ses.Profile.ID
	if !ses.IsOwner() {
		who = "me" // members see their own history only
	} else if who == "all" {
		pid = ""
	} else if who != "" && who != "me" {
		pid = who
	}
	page := max(formInt(r, "page", 1), 1)
	const per = 50
	list, err := s.app.History(pid, per+1, (page-1)*per)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	more := len(list) > per
	if more {
		list = list[:per]
	}
	profiles, _ := s.app.ListProfiles()
	s.render(w, r, "history", map[string]any{"Title": "Play History", "Active": "history", "Entries": list, "Who": who, "Profiles": profiles,
		"Page": page, "More": more, "Next": page + 1, "Prev": page - 1})
}

func (s *Server) invitationsPage(w http.ResponseWriter, r *http.Request) {
	s.renderInvitations(w, r, "", nil)
}

func (s *Server) renderInvitations(w http.ResponseWriter, r *http.Request, code string, created *app.Invitation) {
	list, err := s.app.ListInvitations()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	games, _ := s.app.ListGames("", app.ListQuery{Sort: "title"})
	base := s.cfg.PublicURL
	if base == "" {
		base = s.scheme(r) + "://" + r.Host
	}
	s.render(w, r, "invitations", map[string]any{"Title": "Invitations", "Active": "invitations", "Invitations": list, "Games": games,
		"NewCode": code, "Created": created, "JoinURL": base + "/join", "Preselect": r.URL.Query().Get("game"),
		"LocalOnly": s.cfg.Bind == "127.0.0.1" || s.cfg.Bind == "localhost" || s.cfg.Bind == "::1"})
}

func (s *Server) invitationCreate(w http.ResponseWriter, r *http.Request) {
	hours := formInt(r, "hours", 72)
	inv, code, err := s.app.CreateInvitation(r.FormValue("game"), r.FormValue("label"), formInt(r, "uses", 1), time.Duration(hours)*time.Hour)
	if err != nil {
		s.back(w, r, "/invitations", "", err)
		return
	}
	// The plaintext code is rendered once, directly in this response, and never stored.
	s.renderInvitations(w, r, code, inv)
}

func (s *Server) invitationAction(w http.ResponseWriter, r *http.Request) {
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "revoke":
		err, msg = s.app.RevokeInvitation(r.PathValue("id")), "Invitation revoked. Its guests were signed out."
	case "delete":
		err, msg = s.app.DeleteInvitation(r.PathValue("id")), "Invitation deleted."
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/invitations", msg, err)
}

// ---- media (launcher origin, access checked per game) ----

func (s *Server) mediaCover(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.app.CanPlay(sess(r), id) {
		http.NotFound(w, r)
		return
	}
	g, err := s.app.GetGame(id, "")
	if err != nil || g.CoverFile == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, s.app.CoverPath(g))
}

func (s *Server) mediaShot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.app.CanPlay(sess(r), id) {
		http.NotFound(w, r)
		return
	}
	g, err := s.app.GetGame(id, "")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	m := s.app.GameManifest(g)
	n, err := strconv.Atoi(r.PathValue("n"))
	if m == nil || err != nil || n < 0 || n >= len(m.Screenshots) {
		http.NotFound(w, r)
		return
	}
	f, err := s.app.OpenGameFile(g.ID, g.CurrentVersionID, m.Screenshots[n])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	// Game files are untrusted: only real raster images are served from the launcher origin.
	head := make([]byte, 512)
	hn, _ := io.ReadFull(f, head)
	ctype := http.DetectContentType(head[:hn])
	switch ctype {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		http.NotFound(w, r)
		return
	}
	f.Seek(0, io.SeekStart)
	st, _ := f.Stat()
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

var _ = fmt.Sprintf
