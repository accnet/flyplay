package httpd

import (
	"archive/zip"
	"io/fs"
	"mime"
	"net/http"
	"runtime"
	"strings"

	"flyarcade"
	"flyarcade/internal/app"
)

var settingsSections = []struct{ ID, Name string }{
	{"general", "General"}, {"appearance", "Appearance"}, {"profiles", "Player Profiles"}, {"controllers", "Controllers"},
	{"storage", "Game Storage"}, {"network", "Network & Security"}, {"developer", "Developer & SDK"},
	{"backup", "Backup & Restore"}, {"about", "About"},
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	sec := r.PathValue("section")
	name := ""
	for _, x := range settingsSections {
		if x.ID == sec {
			name = x.Name
		}
	}
	if name == "" {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	d := map[string]any{"Title": name, "Active": "settings", "Section": sec, "SectionName": name, "Sections": settingsSections}
	switch sec {
	case "general":
		d["LibraryView"] = s.app.SettingOr("library_view", "grid")
	case "appearance":
		d["CoverShape"] = s.app.SettingOr("cover_shape", "portrait")
		d["Accents"] = []string{"#4cc2ff", "#7c8cff", "#b48cff", "#ff7eb6", "#ff8a4c", "#ffd24c", "#5bd68a", "#e6e9ef"}
	case "profiles":
		d["Profiles"], _ = s.app.ListProfiles()
	case "controllers":
		d["Games"], _ = s.app.ListGames("", app.ListQuery{Sort: "title"})
	case "storage":
		rep, err := s.app.Storage()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d["Storage"], d["Cfg"] = rep, s.cfg
	case "network":
		d["Cfg"] = s.cfg
		d["AppOrigin"] = s.scheme(r) + "://" + r.Host
		d["GameOrigin"] = s.gameOrigin(r)
		d["LocalOnly"] = s.cfg.Bind == "127.0.0.1" || s.cfg.Bind == "localhost" || s.cfg.Bind == "::1"
	case "developer":
		d["Features"] = app.KnownFeatures
	case "backup":
		d["Backups"] = s.app.ListBackups()
	case "about":
		d["Go"], d["OS"], d["Schema"], d["Games"] = runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH, s.app.SchemaVersion(), s.app.GameCount()
		d["DataDir"] = s.cfg.DataDir
	}
	s.render(w, r, "settings", d)
}

func (s *Server) settingsGeneral(w http.ResponseWriter, r *http.Request) {
	v := r.FormValue("library_view")
	if v != "list" {
		v = "grid"
	}
	s.back(w, r, "/settings/general", "Settings saved.", s.app.SetSetting("library_view", v))
}

func (s *Server) settingsAppearance(w http.ResponseWriter, r *http.Request) {
	accent := r.FormValue("accent")
	if !reAccent.MatchString(accent) {
		s.back(w, r, "/settings/appearance", "", app.Invalid("pick a valid colour"))
		return
	}
	shape := r.FormValue("cover_shape")
	if shape != "landscape" {
		shape = "portrait"
	}
	err := s.app.SetSetting("accent", accent)
	if err == nil {
		err = s.app.SetSetting("cover_shape", shape)
	}
	s.back(w, r, "/settings/appearance", "Appearance saved.", err)
}

func (s *Server) settingsPassword(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("new") != r.FormValue("new2") {
		s.back(w, r, "/settings/network", "", app.Invalid("the two new passwords do not match"))
		return
	}
	s.back(w, r, "/settings/network", "Password changed. Other devices were signed out.", s.app.ChangePassword(sess(r), r.FormValue("current"), r.FormValue("new")))
}

func (s *Server) profileCreate(w http.ResponseWriter, r *http.Request) {
	_, err := s.app.CreateProfile(r.FormValue("name"))
	s.back(w, r, "/settings/profiles", "Profile created.", err)
}

func (s *Server) profileAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "rename":
		err, msg = s.app.RenameProfile(id, r.FormValue("name")), "Profile renamed."
	case "switch":
		err, msg = s.app.SwitchProfile(sess(r), id), "Switched player."
	case "delete":
		err, msg = s.app.DeleteProfile(sess(r), id), "Profile deleted with its saves and history."
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/settings/profiles", msg, err)
}

func (s *Server) storageAction(w http.ResponseWriter, r *http.Request) {
	var err error
	msg := ""
	switch r.PathValue("action") {
	case "clean-staging":
		n := s.app.CleanStaging(0)
		msg = "Temporary upload files removed."
		if n == 0 {
			msg = "No temporary files to remove."
		}
	case "remove-orphans":
		if r.FormValue("confirm") != "1" {
			err = app.Invalid("confirm the removal")
			break
		}
		var n int
		n, err = s.app.RemoveOrphans()
		msg = "Removed orphaned folders."
		if n == 0 {
			msg = "No orphaned folders found."
		}
	default:
		err = app.ErrNotFound
	}
	s.back(w, r, "/settings/storage", msg, err)
}

func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request) {
	_, err := s.app.CreateBackup()
	s.back(w, r, "/settings/backup", "Backup created.", err)
}

func (s *Server) backupUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, (s.cfg.MaxLibraryMB+1100)<<20)
	file, _, err := uploadPart(r)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	name, err := s.app.SaveUploadedBackup(file)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"name": name})
}

func (s *Server) backupDownload(w http.ResponseWriter, r *http.Request) {
	p, err := s.app.BackupPath(r.PathValue("name"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": r.PathValue("name")}))
	http.ServeFile(w, r, p)
}

func (s *Server) backupAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	switch r.PathValue("action") {
	case "delete":
		s.back(w, r, "/settings/backup", "Backup deleted.", s.app.DeleteBackup(name))
	case "restore":
		if r.FormValue("confirm") != "RESTORE" {
			s.back(w, r, "/settings/backup", "", app.Invalid("type RESTORE to confirm"))
			return
		}
		// Runs without the shared maintenance lock (see wrap); Restore takes it exclusively.
		if err := s.app.Restore(name); err != nil {
			s.back(w, r, "/settings/backup", "", err)
			return
		}
		// Sessions come from the restored database, so this browser signs in again.
		s.clearSessionCookie(w)
		s.back(w, r, "/login", "Restore complete. Sign in with the password from the backup.", nil)
	default:
		s.fail(w, r, app.ErrNotFound)
	}
}

// ---- Developer & SDK ----

func (s *Server) devSDK(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if file != "flyarcade.js" && file != "flyarcade-"+flyarcade.SDKVersion+".js" {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	b, _ := fs.ReadFile(flyarcade.Assets, "sdk/flyarcade.js")
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="flyarcade.js"`)
	}
	w.Write(b)
}

// writeTemplateZip builds the starter package from the embedded template and SDK.
func writeTemplateZip(zw *zip.Writer) error {
	err := fs.WalkDir(flyarcade.Assets, "sdk/template", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(flyarcade.Assets, p)
		if err != nil {
			return err
		}
		f, err := zw.Create(strings.TrimPrefix(p, "sdk/template/"))
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	})
	if err != nil {
		return err
	}
	b, err := fs.ReadFile(flyarcade.Assets, "sdk/flyarcade.js")
	if err != nil {
		return err
	}
	f, err := zw.Create("sdk/flyarcade.js")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return err
}

func (s *Server) devTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="flyarcade-starter-game.zip"`)
	zw := zip.NewWriter(w)
	if err := writeTemplateZip(zw); err != nil {
		s.log.Error("template zip", "err", err)
	}
	zw.Close()
}

func (s *Server) devSchema(w http.ResponseWriter, r *http.Request) {
	b, _ := fs.ReadFile(flyarcade.Assets, "sdk/game.schema.json")
	w.Header().Set("Content-Type", "application/schema+json")
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="game.schema.json"`)
	}
	w.Write(b)
}

var devDocs = map[string][2]string{"sdk": {"docs/SDK.md", "FlyArcade SDK"}, "format": {"docs/GAME-FORMAT.md", "Game Package Format"}}

func (s *Server) devDoc(w http.ResponseWriter, r *http.Request) {
	doc, ok := devDocs[r.PathValue("doc")]
	if !ok {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	b, _ := fs.ReadFile(flyarcade.Assets, doc[0])
	s.render(w, r, "doc", map[string]any{"Title": doc[1], "Active": "settings", "HTML": renderMarkdown(string(b)), "Doc": r.PathValue("doc")})
}

func (s *Server) devDocRaw(w http.ResponseWriter, r *http.Request) {
	doc, ok := devDocs[r.PathValue("doc")]
	if !ok {
		s.fail(w, r, app.ErrNotFound)
		return
	}
	b, _ := fs.ReadFile(flyarcade.Assets, doc[0])
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.TrimPrefix(doc[0], "docs/")+`"`)
	}
	w.Write(b)
}

// devValidate runs the import validator without installing anything.
func (s *Server) devValidate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUploadMB<<20+1<<20)
	file, name, err := uploadPart(r)
	if err != nil {
		s.jsonError(w, r, err)
		return
	}
	st, err := s.app.Stage(file, name)
	if err != nil {
		// A rejected archive is itself a validation result.
		writeJSON(w, 200, map[string]any{"rejected": s.publicMessage(r, err)})
		return
	}
	s.app.DiscardStaged(st.ID)
	writeJSON(w, 200, map[string]any{"stage": st})
}
