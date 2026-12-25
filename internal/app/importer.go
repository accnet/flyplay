package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Manifest is the game.json package manifest (schemaVersion 1).
type Manifest struct {
	SchemaVersion     int              `json:"schemaVersion"`
	ID                string           `json:"id"`
	Title             string           `json:"title"`
	Description       string           `json:"description,omitempty"`
	Version           string           `json:"version"`
	Author            string           `json:"author,omitempty"`
	Entry             string           `json:"entry"`
	Cover             string           `json:"cover,omitempty"`
	Screenshots       []string         `json:"screenshots,omitempty"`
	Genres            []string         `json:"genres,omitempty"`
	Tags              []string         `json:"tags,omitempty"`
	Orientation       string           `json:"orientation,omitempty"`
	SDKVersion        string           `json:"sdkVersion,omitempty"`
	SaveSchemaVersion int              `json:"saveSchemaVersion,omitempty"`
	Features          map[string]bool  `json:"features,omitempty"`
	Achievements      []AchievementDef `json:"achievements,omitempty"`
}

type AchievementDef struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

type Issue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

// Report is the validation result shown to the user before import.
type Report struct {
	Errors   []Issue `json:"errors"`
	Warnings []Issue `json:"warnings"`
}

func (r *Report) errf(code, p, format string, a ...any) {
	r.Errors = append(r.Errors, Issue{code, fmt.Sprintf(format, a...), p})
}
func (r *Report) warnf(code, p, format string, a ...any) {
	r.Warnings = append(r.Warnings, Issue{code, fmt.Sprintf(format, a...), p})
}

type Duplicate struct {
	GameID      string `json:"gameId"`
	Title       string `json:"title"`
	Version     string `json:"version"`
	Identical   bool   `json:"identical"`   // same content hash
	SamePackage bool   `json:"samePackage"` // same manifest id
}

// Staged describes an uploaded package that has been extracted and analysed
// but not yet installed.
type Staged struct {
	ID              string          `json:"id"`
	FileName        string          `json:"fileName"`
	Files           int             `json:"files"`
	Size            int64           `json:"size"`
	Hash            string          `json:"hash"`
	Entry           string          `json:"entry"`
	EntryCandidates []string        `json:"entryCandidates"`
	HasManifest     bool            `json:"hasManifest"`
	ManifestValid   bool            `json:"manifestValid"`
	Manifest        *Manifest       `json:"manifest,omitempty"`
	Title           string          `json:"title"`
	Description     string          `json:"description"`
	Author          string          `json:"author"`
	Version         string          `json:"version"`
	Genres          []string        `json:"genres"`
	Tags            []string        `json:"tags"`
	Orientation     string          `json:"orientation"`
	Integration     string          `json:"integration"`
	SDKDetected     bool            `json:"sdkDetected"`
	SDKVersion      string          `json:"sdkVersion"`
	Features        map[string]bool `json:"features"`
	ExternalHosts   []string        `json:"externalHosts"`
	Report          Report          `json:"report"`
	Duplicates      []Duplicate     `json:"duplicates"`
	CreatedAt       int64           `json:"createdAt"`
}

var (
	rePackageID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)
	reVersion     = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,31}$`)
	reAchievement = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	reSDKVersion  = regexp.MustCompile(`VERSION\s*=\s*["'](\d+\.\d+\.\d+)["']`)
	reExternal    = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']?\s*(?:https?:)?//([a-z0-9.-]+)|(?:from|import)\s*\(?\s*["']https?://([a-z0-9.-]+)|(?:fetch|importScripts|XMLHttpRequest|WebSocket|EventSource)[^"'\n]{0,40}["'](?:https?|wss?)://([a-z0-9.-]+)|url\(\s*["']?https?://([a-z0-9.-]+)`)
)

// KnownFeatures are the manifest feature flags understood by schemaVersion 1.
var KnownFeatures = []string{"keyboard", "mouse", "touch", "gamepad", "score", "save", "achievements", "multiplayer"}

var junkNames = map[string]bool{".ds_store": true, "thumbs.db": true, "desktop.ini": true}

// cleanEntryName validates an archive member name and returns the safe
// slash-separated relative path, or ok=false to skip harmless junk.
func cleanEntryName(name string) (clean string, skip bool, err error) {
	if strings.ContainsRune(name, 0) {
		return "", false, errors.New("contains a NUL byte")
	}
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", false, errors.New("absolute path")
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return "", false, errors.New("path traversal (..)")
		}
	}
	clean = path.Clean(name)
	if clean == "." {
		return "", true, nil
	}
	if !fs.ValidPath(clean) || !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", false, errors.New("unsafe path")
	}
	if len(clean) > 240 || strings.Count(clean, "/") > 24 {
		return "", false, errors.New("path too long or too deep")
	}
	first, _, _ := strings.Cut(clean, "/")
	if first == "__MACOSX" || junkNames[strings.ToLower(path.Base(clean))] {
		return "", true, nil
	}
	return clean, false, nil
}

// extractZip safely unpacks an archive into dst (which must not exist yet).
// Limits are enforced on the bytes actually written, not on header claims.
func extractZip(zipPath, dst string, maxFiles int, maxBytes int64) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Invalid("the file is not a readable ZIP archive")
	}
	defer zr.Close()
	if len(zr.File) > maxFiles*2 {
		return fmt.Errorf("%w: archive has too many entries (limit %d files)", ErrTooLarge, maxFiles)
	}
	var declared uint64
	for _, f := range zr.File {
		declared += f.UncompressedSize64
	}
	if declared > uint64(maxBytes) {
		return fmt.Errorf("%w: archive expands to %d MB (limit %d MB)", ErrTooLarge, declared>>20, maxBytes>>20)
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := map[string]bool{}
	files := 0
	remaining := maxBytes
	for _, f := range zr.File {
		clean, skip, err := cleanEntryName(f.Name)
		if err != nil {
			return Invalid("unsafe archive entry %q: %v", f.Name, err)
		}
		if skip {
			continue
		}
		mode := f.Mode()
		isDir := mode.IsDir() || strings.HasSuffix(f.Name, "/")
		if !isDir && !mode.IsRegular() {
			return Invalid("unsafe archive entry %q: symbolic links and special files are not allowed", f.Name)
		}
		key := strings.ToLower(clean)
		if isDir {
			if err := root.MkdirAll(filepath.FromSlash(clean), 0o750); err != nil {
				return Invalid("cannot create folder %q", clean)
			}
			continue
		}
		if seen[key] {
			return Invalid("archive contains duplicate file name %q", clean)
		}
		seen[key] = true
		files++
		if files > maxFiles {
			return fmt.Errorf("%w: archive has more than %d files", ErrTooLarge, maxFiles)
		}
		if d := path.Dir(clean); d != "." {
			if err := root.MkdirAll(filepath.FromSlash(d), 0o750); err != nil {
				return Invalid("cannot create folder %q", d)
			}
		}
		rc, err := f.Open()
		if err != nil {
			return Invalid("cannot read %q from the archive (encrypted or corrupt)", clean)
		}
		out, err := root.OpenFile(filepath.FromSlash(clean), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if err != nil {
			rc.Close()
			return Invalid("cannot write %q", clean)
		}
		n, err := io.Copy(out, io.LimitReader(rc, remaining+1))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return Invalid("archive entry %q is corrupt", clean)
		}
		remaining -= n
		if remaining < 0 {
			return fmt.Errorf("%w: archive expands beyond the %d MB game limit", ErrTooLarge, maxBytes>>20)
		}
	}
	if files == 0 {
		return Invalid("the archive is empty")
	}
	return nil
}

// flattenSingleRoot lifts the content of a lone top-level folder.
func flattenSingleRoot(dir string) error {
	for i := 0; i < 5; i++ {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(ents) != 1 || !ents[0].IsDir() {
			return nil
		}
		tmp := dir + ".lift"
		if err := os.Rename(filepath.Join(dir, ents[0].Name()), tmp); err != nil {
			return err
		}
		if err := os.Remove(dir); err != nil {
			return err
		}
		if err := os.Rename(tmp, dir); err != nil {
			return err
		}
	}
	return nil
}

type fileInfo struct {
	rel  string
	size int64
}

func listFiles(dir string) ([]fileInfo, int64, error) {
	var out []fileInfo
	var total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected special file %s", d.Name())
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, fileInfo{filepath.ToSlash(rel), st.Size()})
		total += st.Size()
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, total, err
}

func hashTree(dir string, files []fileInfo) (string, error) {
	h := sha256.New()
	for _, f := range files {
		fh := sha256.New()
		r, err := os.Open(filepath.Join(dir, filepath.FromSlash(f.rel)))
		if err != nil {
			return "", err
		}
		_, err = io.Copy(fh, r)
		r.Close()
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00%x\n", f.rel, f.size, fh.Sum(nil))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isHTML(name string) bool {
	e := strings.ToLower(path.Ext(name))
	return e == ".html" || e == ".htm"
}

func safeRel(p string) (string, bool) {
	p = strings.TrimPrefix(strings.ReplaceAll(p, `\`, "/"), "./")
	if p == "" || !fs.ValidPath(p) || strings.HasPrefix(p, "/") {
		return "", false
	}
	return p, true
}

// ValidateManifest checks a manifest against schemaVersion 1. Problems are
// reported as warnings; valid reports whether the manifest can be trusted
// for platform features.
func ValidateManifest(raw []byte, has func(rel string) bool, rep *Report) (m *Manifest, valid bool) {
	m = &Manifest{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(m); err != nil {
		rep.warnf("manifest_json", "game.json", "game.json is not valid JSON (%v); importing in Compatibility Mode", err)
		return nil, false
	}
	valid = true
	bad := func(code, format string, a ...any) {
		valid = false
		rep.warnf(code, "game.json", format, a...)
	}
	if m.SchemaVersion != 1 {
		bad("manifest_schema", "schemaVersion must be 1 (found %d)", m.SchemaVersion)
	}
	if !rePackageID.MatchString(m.ID) {
		bad("manifest_id", "id must be 3-64 characters of a-z, 0-9 and '-'")
		m.ID = ""
	}
	if t := cleanName(m.Title, 100); t == "" {
		bad("manifest_title", "title is required")
	} else {
		m.Title = t
	}
	if !reVersion.MatchString(m.Version) {
		bad("manifest_version", "version is required, e.g. \"1.0.0\"")
		m.Version = ""
	}
	if e, ok := safeRel(m.Entry); !ok || !isHTML(e) || !has(e) {
		bad("manifest_entry", "entry %q must be an HTML file inside the package", m.Entry)
		m.Entry = ""
	} else {
		m.Entry = e
	}
	if m.Cover != "" {
		if c, ok := safeRel(m.Cover); !ok || !has(c) {
			rep.warnf("manifest_cover", "game.json", "cover %q was not found in the package", m.Cover)
			m.Cover = ""
		} else {
			m.Cover = c
		}
	}
	shots := []string{}
	for _, s := range m.Screenshots {
		if c, ok := safeRel(s); ok && has(c) && len(shots) < 12 {
			shots = append(shots, c)
		} else {
			rep.warnf("manifest_screenshot", "game.json", "screenshot %q was not found or exceeds the limit of 12", s)
		}
	}
	m.Screenshots = shots
	m.Genres, m.Tags = cleanList(m.Genres, 12), cleanList(m.Tags, 12)
	switch m.Orientation {
	case "", "any", "landscape", "portrait":
	default:
		bad("manifest_orientation", "orientation must be landscape, portrait or any")
		m.Orientation = ""
	}
	if m.SaveSchemaVersion == 0 {
		m.SaveSchemaVersion = 1
	}
	if m.SaveSchemaVersion < 1 || m.SaveSchemaVersion > 1_000_000 {
		bad("manifest_save_schema", "saveSchemaVersion must be a positive integer")
		m.SaveSchemaVersion = 1
	}
	if m.SDKVersion != "" {
		var maj, min, patch int
		if n, _ := fmt.Sscanf(m.SDKVersion, "%d.%d.%d", &maj, &min, &patch); n != 3 {
			bad("manifest_sdk", "sdkVersion must look like \"1.0.0\"")
			m.SDKVersion = ""
		} else if maj != 1 {
			rep.warnf("sdk_major", "game.json", "the game targets SDK %s; this FlyArcade speaks SDK 1.x, so platform features may not work", m.SDKVersion)
		}
	}
	known := map[string]bool{}
	for _, k := range KnownFeatures {
		known[k] = true
	}
	for k := range m.Features {
		if !known[k] {
			rep.warnf("manifest_feature", "game.json", "unknown feature flag %q is ignored", k)
			delete(m.Features, k)
		}
	}
	if len(m.Achievements) > 200 {
		bad("manifest_achievements", "at most 200 achievements are allowed")
		m.Achievements = m.Achievements[:200]
	}
	seen := map[string]bool{}
	ach := m.Achievements[:0]
	for _, ad := range m.Achievements {
		if !reAchievement.MatchString(ad.ID) || seen[ad.ID] {
			bad("manifest_achievement_id", "achievement id %q is invalid or duplicated", ad.ID)
			continue
		}
		seen[ad.ID] = true
		ad.Title, ad.Description = cleanName(ad.Title, 80), cleanName(ad.Description, 240)
		if ad.Title == "" {
			ad.Title = ad.ID
		}
		ach = append(ach, ad)
	}
	m.Achievements = ach
	m.Description = strings.TrimSpace(m.Description)
	m.Author = cleanName(m.Author, 80)
	return m, valid
}

func (a *App) stageDir(id string) string { return a.dir("staging", id) }

// Stage stores an upload in the staging area, extracts and analyses it.
// Nothing is installed until Commit is called.
func (a *App) Stage(r io.Reader, fileName string) (*Staged, error) {
	id := NewID(10)
	dir := a.stageDir(id)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	upload := filepath.Join(dir, "upload.bin")
	f, err := os.OpenFile(upload, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return nil, err
	}
	maxUp := a.Cfg.MaxUploadMB << 20
	n, err := io.Copy(f, io.LimitReader(r, maxUp+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}
	if n > maxUp {
		return nil, fmt.Errorf("%w: uploads are limited to %d MB", ErrTooLarge, a.Cfg.MaxUploadMB)
	}
	if n == 0 {
		return nil, Invalid("the uploaded file is empty")
	}
	head := make([]byte, 2048)
	hf, _ := os.Open(upload)
	hn, _ := io.ReadFull(hf, head)
	hf.Close()
	head = head[:hn]
	content := filepath.Join(dir, "content")
	lower := strings.ToLower(string(head))
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		if err := extractZip(upload, content, a.Cfg.MaxFiles, a.Cfg.MaxGameMB<<20); err != nil {
			return nil, err
		}
		if err := flattenSingleRoot(content); err != nil {
			return nil, err
		}
	case isHTML(fileName) || strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html"):
		if n > a.Cfg.MaxGameMB<<20 {
			return nil, fmt.Errorf("%w: the game exceeds the %d MB limit", ErrTooLarge, a.Cfg.MaxGameMB)
		}
		if err := os.MkdirAll(content, 0o750); err != nil {
			return nil, err
		}
		if err := os.Rename(upload, filepath.Join(content, "index.html")); err != nil {
			return nil, err
		}
	default:
		return nil, Invalid("unsupported file: upload a single .html file or a .zip package")
	}
	os.Remove(upload)
	st, err := a.analyse(content)
	if err != nil {
		return nil, err
	}
	st.ID, st.FileName, st.CreatedAt = id, cleanName(filepath.Base(fileName), 120), now()
	if st.Title == "" {
		base := strings.TrimSuffix(st.FileName, filepath.Ext(st.FileName))
		words := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(base))
		for i, w := range words {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
		st.Title = cleanName(strings.Join(words, " "), 100)
		if st.Title == "" || st.Title == "index" {
			st.Title = "Untitled Game"
		}
	}
	a.findDuplicates(st)
	if err := writeFileAtomic(filepath.Join(dir, "stage.json"), []byte(mustJSON(st))); err != nil {
		return nil, err
	}
	ok = true
	return st, nil
}

func (a *App) analyse(content string) (*Staged, error) {
	files, total, err := listFiles(content)
	if err != nil {
		return nil, Invalid("the package contains unsupported files")
	}
	st := &Staged{Files: len(files), Size: total, Orientation: "any", Integration: "basic",
		Features: map[string]bool{}, Genres: []string{}, Tags: []string{}, EntryCandidates: []string{}, ExternalHosts: []string{}, Duplicates: []Duplicate{}}
	st.Report.Errors, st.Report.Warnings = []Issue{}, []Issue{}
	set := map[string]bool{}
	for _, f := range files {
		set[f.rel] = true
		if isHTML(f.rel) {
			st.EntryCandidates = append(st.EntryCandidates, f.rel)
		}
	}
	has := func(rel string) bool { return set[rel] }
	sort.SliceStable(st.EntryCandidates, func(i, j int) bool {
		di, dj := strings.Count(st.EntryCandidates[i], "/"), strings.Count(st.EntryCandidates[j], "/")
		if di != dj {
			return di < dj
		}
		return st.EntryCandidates[i] < st.EntryCandidates[j]
	})
	if st.Hash, err = hashTree(content, files); err != nil {
		return nil, err
	}
	if has("game.json") {
		st.HasManifest = true
		raw, err := os.ReadFile(filepath.Join(content, "game.json"))
		if err != nil || len(raw) > 256<<10 {
			st.Report.warnf("manifest_size", "game.json", "game.json is unreadable or larger than 256 KB; importing in Compatibility Mode")
		} else if m, valid := ValidateManifest(raw, has, &st.Report); m != nil {
			st.Manifest, st.ManifestValid = m, valid
			st.Title, st.Description, st.Author, st.Version = m.Title, m.Description, m.Author, m.Version
			st.Genres, st.Tags, st.SDKVersion = m.Genres, m.Tags, m.SDKVersion
			if m.Orientation != "" {
				st.Orientation = m.Orientation
			}
			st.Entry = m.Entry
			if valid && m.Features != nil {
				st.Features = m.Features
			}
		}
	} else {
		st.Report.warnf("no_manifest", "", "No game.json manifest: the game will run in Compatibility Mode (play, fullscreen and session statistics only, unless it uses the SDK).")
	}
	if st.Entry == "" {
		switch {
		case has("index.html"):
			st.Entry = "index.html"
		case len(st.EntryCandidates) == 1:
			st.Entry = st.EntryCandidates[0]
		case len(st.EntryCandidates) > 1:
			st.Report.warnf("entry_choice", "", "Several HTML files were found and none is index.html: choose the entry point.")
		}
	}
	if len(st.EntryCandidates) == 0 {
		st.Report.errf("no_entry", "", "No HTML file found: a game needs an HTML entry point such as index.html.")
	}
	// Scan text sources for SDK usage and external network references.
	hosts := map[string]bool{}
	scanned := 0
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f.rel))
		switch ext {
		case ".html", ".htm", ".js", ".mjs", ".css":
		case ".exe", ".dll", ".bat", ".cmd", ".sh", ".ps1", ".msi", ".php", ".py", ".jar", ".app", ".com", ".scr":
			st.Report.warnf("inert_file", f.rel, "%s is never executed by FlyArcade; server-side code and executables in a package are ignored.", f.rel)
			continue
		default:
			continue
		}
		if f.size > 8<<20 || scanned > 400 {
			continue
		}
		scanned++
		b, err := os.ReadFile(filepath.Join(content, filepath.FromSlash(f.rel)))
		if err != nil {
			continue
		}
		if bytes.Contains(b, []byte("FlyArcade.init")) || bytes.Contains(b, []byte("flyarcade.js")) {
			st.SDKDetected = true
		}
		if f.rel == "sdk/flyarcade.js" || path.Base(f.rel) == "flyarcade.js" {
			if mm := reSDKVersion.FindSubmatch(b); mm != nil && st.SDKVersion == "" {
				st.SDKVersion = string(mm[1])
			}
			continue
		}
		for _, mm := range reExternal.FindAllSubmatch(b, 200) {
			for _, h := range mm[1:] {
				if hs := strings.ToLower(string(h)); hs != "" && hs != "www.w3.org" && strings.Contains(hs, ".") {
					hosts[hs] = true
				}
			}
		}
	}
	for h := range hosts {
		st.ExternalHosts = append(st.ExternalHosts, h)
	}
	sort.Strings(st.ExternalHosts)
	if len(st.ExternalHosts) > 0 {
		st.Report.warnf("external_network", "", "The game references external hosts (%s). External network access is blocked by default, so it may not load until you enable \"Allow external network\" for this game. It will not work offline.", strings.Join(st.ExternalHosts, ", "))
	}
	switch {
	case st.SDKDetected && st.ManifestValid && st.Features["save"] && st.Features["score"] && st.Features["gamepad"]:
		st.Integration = "full"
	case st.SDKDetected:
		st.Integration = "sdk"
	}
	if st.ManifestValid && (st.Features["save"] || st.Features["score"] || st.Features["achievements"]) && !st.SDKDetected {
		st.Report.warnf("sdk_missing", "", "The manifest declares save/score/achievements but no FlyArcade SDK usage was found; those features will not work.")
	}
	return st, nil
}

func (a *App) findDuplicates(st *Staged) {
	pkg := ""
	if st.Manifest != nil {
		pkg = st.Manifest.ID
	}
	rows, err := a.db.Query(`SELECT g.id, g.title, cur.version,
		EXISTS(SELECT 1 FROM game_versions v WHERE v.game_id=g.id AND v.content_hash=?1),
		(?2<>'' AND g.package_id=?2)
		FROM games g JOIN game_versions cur ON cur.id=g.current_version_id
		WHERE (?2<>'' AND g.package_id=?2) OR EXISTS(SELECT 1 FROM game_versions v WHERE v.game_id=g.id AND v.content_hash=?1)`, st.Hash, pkg)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d Duplicate
		if rows.Scan(&d.GameID, &d.Title, &d.Version, &d.Identical, &d.SamePackage) == nil {
			st.Duplicates = append(st.Duplicates, d)
		}
	}
}

// LoadStaged reads a staged import by id.
func (a *App) LoadStaged(id string) (*Staged, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(a.stageDir(id), "stage.json"))
	if err != nil {
		return nil, ErrNotFound
	}
	st := &Staged{}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, ErrNotFound
	}
	return st, nil
}

// DiscardStaged removes a staged upload.
func (a *App) DiscardStaged(id string) {
	if validID(id) {
		os.RemoveAll(a.stageDir(id))
	}
}

// CleanStaging removes staged uploads older than maxAge (0 = all).
func (a *App) CleanStaging(maxAge time.Duration) int {
	ents, _ := os.ReadDir(a.dir("staging"))
	n := 0
	for _, e := range ents {
		if info, err := e.Info(); err == nil && (maxAge == 0 || time.Since(info.ModTime()) > maxAge) {
			if os.RemoveAll(a.dir("staging", e.Name())) == nil {
				n++
			}
		}
	}
	return n
}

// CommitOptions carries the user's choices from the import preview.
type CommitOptions struct {
	Meta         GameMeta
	Entry        string
	UpdateGameID string // install as a new version of this game
}

// SaveImpact describes what an update means for existing saves.
type SaveImpact struct {
	OldSchema, NewSchema int
	Compatible           int // saves that stay loadable
	Incompatible         int // saves kept but not offered to the new version
}

// UpdateImpact previews the effect of installing st as an update of gameID.
func (a *App) UpdateImpact(st *Staged, gameID string) (SaveImpact, error) {
	imp := SaveImpact{NewSchema: 1}
	if st.Manifest != nil && st.ManifestValid {
		imp.NewSchema = st.Manifest.SaveSchemaVersion
	}
	if err := a.db.QueryRow("SELECT v.save_schema_version FROM games g JOIN game_versions v ON v.id=g.current_version_id WHERE g.id=?", gameID).Scan(&imp.OldSchema); err != nil {
		return imp, ErrNotFound
	}
	a.db.QueryRow("SELECT COALESCE(SUM(schema_version=?1),0), COALESCE(SUM(schema_version<>?1),0) FROM saves WHERE game_id=?2 AND kind<>'legacy'", imp.NewSchema, gameID).Scan(&imp.Compatible, &imp.Incompatible)
	return imp, nil
}

// Commit installs a staged package as a new game or as a new version of an
// existing game. Files move into place with an atomic rename and the
// database is updated in one transaction; on failure everything is rolled back.
func (a *App) Commit(stageID string, opt CommitOptions) (gameID string, err error) {
	a.importMu.Lock()
	defer a.importMu.Unlock()
	st, err := a.LoadStaged(stageID)
	if err != nil {
		return "", err
	}
	if len(st.Report.Errors) > 0 {
		return "", Invalid("the package has blocking problems: %s", st.Report.Errors[0].Message)
	}
	entry := opt.Entry
	if entry == "" {
		entry = st.Entry
	}
	okEntry := false
	for _, c := range st.EntryCandidates {
		okEntry = okEntry || c == entry
	}
	if !okEntry {
		return "", Invalid("choose the HTML entry point of the game")
	}
	if err := opt.Meta.normalize(); err != nil {
		return "", err
	}
	if lim := a.Cfg.MaxLibraryMB << 20; lim > 0 {
		if used, _ := dirSize(a.dir("games")); used+st.Size > lim {
			return "", fmt.Errorf("%w: the library storage limit of %d MB would be exceeded", ErrTooLarge, a.Cfg.MaxLibraryMB)
		}
	}
	content := filepath.Join(a.stageDir(stageID), "content")
	// Re-hash so a staged tree that changed on disk is never installed under a stale hash.
	files, _, err := listFiles(content)
	if err != nil {
		return "", err
	}
	if h, err := hashTree(content, files); err != nil || h != st.Hash {
		return "", fmt.Errorf("%w: staged files changed, upload the package again", ErrConflict)
	}

	update := opt.UpdateGameID != ""
	gameID = opt.UpdateGameID
	if update {
		var n int
		if !validID(gameID) || a.db.QueryRow("SELECT COUNT(*) FROM games WHERE id=?", gameID).Scan(&n) != nil || n == 0 {
			return "", ErrNotFound
		}
	} else {
		gameID = NewID(8)
	}
	versionID := NewID(8)
	gameDir := a.dir("games", gameID)
	if err := os.MkdirAll(gameDir, 0o750); err != nil {
		return "", err
	}
	dst := filepath.Join(gameDir, versionID)
	if err := os.Rename(content, dst); err != nil {
		if !update {
			os.Remove(gameDir)
		}
		return "", fmt.Errorf("install files: %w", err)
	}
	rollback := func() {
		if update {
			os.RemoveAll(dst)
		} else {
			os.RemoveAll(gameDir)
		}
	}

	pkgID, manifestJSON, saveSchema := "", "", 1
	features := st.Features
	if st.Manifest != nil {
		pkgID = st.Manifest.ID
		manifestJSON = mustJSON(st.Manifest)
		if st.ManifestValid {
			saveSchema = st.Manifest.SaveSchemaVersion
		}
	}
	version := st.Version
	ts := now()
	err = a.tx(func(tx *sql.Tx) error {
		m := opt.Meta
		if update {
			if _, err := tx.Exec(`INSERT INTO game_versions(id,game_id,version,entry,manifest,content_hash,size_bytes,file_count,sdk_version,save_schema_version,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?)`, versionID, gameID, version, entry, manifestJSON, st.Hash, st.Size, st.Files, st.SDKVersion, saveSchema, ts); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE games SET title=?,description=?,author=?,genres=?,tags=?,orientation=?,search_text=?,current_version_id=?,integration=?,features=?,
				package_id=CASE WHEN ?<>'' THEN ? ELSE package_id END, updated_at=? WHERE id=?`,
				m.Title, m.Description, m.Author, mustJSON(m.Genres), mustJSON(m.Tags), m.Orientation, m.searchText(), versionID, st.Integration, mustJSON(features), pkgID, pkgID, ts, gameID)
			return err
		}
		if _, err := tx.Exec(`INSERT INTO games(id,package_id,title,description,author,genres,tags,search_text,orientation,current_version_id,integration,features,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, gameID, pkgID, m.Title, m.Description, m.Author, mustJSON(m.Genres), mustJSON(m.Tags), m.searchText(), m.Orientation, versionID, st.Integration, mustJSON(features), ts, ts); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO game_versions(id,game_id,version,entry,manifest,content_hash,size_bytes,file_count,sdk_version,save_schema_version,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, versionID, gameID, version, entry, manifestJSON, st.Hash, st.Size, st.Files, st.SDKVersion, saveSchema, ts)
		return err
	})
	if err != nil {
		rollback()
		return "", fmt.Errorf("install game: %w", err)
	}
	os.RemoveAll(a.stageDir(stageID))
	if update {
		a.tokens.revoke(func(t *playToken) bool { return t.GameID == gameID })
	}
	// Cover from the manifest: best effort, never fails the import.
	if st.Manifest != nil && st.Manifest.Cover != "" {
		var cur string
		a.db.QueryRow("SELECT cover_file FROM games WHERE id=?", gameID).Scan(&cur)
		if cur == "" || update {
			if f, err := a.OpenGameFile(gameID, versionID, st.Manifest.Cover); err == nil {
				if err := a.SetCover(gameID, f); err != nil {
					a.Log.Warn("manifest cover not used", "game", gameID, "err", err)
				}
				f.Close()
			}
		}
	}
	return gameID, nil
}

func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if st, err := d.Info(); err == nil {
				total += st.Size()
			}
		}
		return nil
	})
	return total, err
}
