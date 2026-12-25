package app

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Game struct {
	ID               string
	PackageID        string
	Title            string
	Description      string
	Author           string
	Genres           []string
	Tags             []string
	Orientation      string
	CoverFile        string
	CurrentVersionID string
	Favorite         bool
	AllowNetwork     bool
	Integration      string // basic | sdk | full
	Features         map[string]bool
	Observed         []string
	CreatedAt        int64
	UpdatedAt        int64

	// From the current version.
	Version           string
	Entry             string
	SizeBytes         int64
	FileCount         int
	SDKVersion        string
	SaveSchemaVersion int
	HasManifest       bool

	// Per-profile, filled by ListGames/GetGameFor.
	LastPlayed  int64
	PlaySeconds int64
	LastSave    int64
}

type GameVersion struct {
	ID                string
	Version           string
	Entry             string
	SizeBytes         int64
	FileCount         int
	SDKVersion        string
	SaveSchemaVersion int
	CreatedAt         int64
	Current           bool
}

type ListQuery struct {
	Search     string
	Sort       string // recent | added | title | playtime
	Favorites  bool
	Collection string
	Genre      string
}

const gameCols = `g.id,g.package_id,g.title,g.description,g.author,g.genres,g.tags,g.orientation,g.cover_file,g.current_version_id,
	g.favorite,g.allow_network,g.integration,g.features,g.observed,g.created_at,g.updated_at,
	v.version,v.entry,v.size_bytes,v.file_count,v.sdk_version,v.save_schema_version,v.manifest<>''`

func scanGame(sc interface{ Scan(...any) error }, extra ...any) (*Game, error) {
	g := &Game{}
	var genres, tags, features, observed string
	dst := []any{&g.ID, &g.PackageID, &g.Title, &g.Description, &g.Author, &genres, &tags, &g.Orientation, &g.CoverFile, &g.CurrentVersionID,
		&g.Favorite, &g.AllowNetwork, &g.Integration, &features, &observed, &g.CreatedAt, &g.UpdatedAt,
		&g.Version, &g.Entry, &g.SizeBytes, &g.FileCount, &g.SDKVersion, &g.SaveSchemaVersion, &g.HasManifest}
	if err := sc.Scan(append(dst, extra...)...); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(genres), &g.Genres)
	json.Unmarshal([]byte(tags), &g.Tags)
	json.Unmarshal([]byte(features), &g.Features)
	json.Unmarshal([]byte(observed), &g.Observed)
	if g.Features == nil {
		g.Features = map[string]bool{}
	}
	return g, nil
}

const perProfileCols = `,
	COALESCE((SELECT MAX(started_at) FROM play_sessions s WHERE s.game_id=g.id AND s.profile_id=?1),0),
	COALESCE((SELECT SUM(active_seconds) FROM play_sessions s WHERE s.game_id=g.id AND s.profile_id=?1),0),
	COALESCE((SELECT MAX(updated_at) FROM saves sv WHERE sv.game_id=g.id AND sv.profile_id=?1 AND sv.kind<>'legacy' AND sv.schema_version=v.save_schema_version),0)`

// ListGames returns the library with per-profile play info.
func (a *App) ListGames(profileID string, q ListQuery) ([]*Game, error) {
	sqlText := "SELECT " + gameCols + perProfileCols + " FROM games g JOIN game_versions v ON v.id=g.current_version_id WHERE 1=1"
	args := []any{profileID}
	for _, term := range strings.Fields(strings.ToLower(q.Search)) {
		args = append(args, "%"+likeEscape(term)+"%")
		sqlText += fmt.Sprintf(" AND g.search_text LIKE ?%d ESCAPE '\\'", len(args))
	}
	if q.Favorites {
		sqlText += " AND g.favorite=1"
	}
	if q.Genre != "" {
		args = append(args, q.Genre)
		sqlText += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM json_each(g.genres) WHERE lower(value)=lower(?%d))", len(args))
	}
	if q.Collection != "" {
		args = append(args, q.Collection)
		sqlText += fmt.Sprintf(" AND g.id IN (SELECT game_id FROM collection_games WHERE collection_id=?%d)", len(args))
	}
	rows, err := a.db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Game
	for rows.Next() {
		var lp, ps, ls int64
		g, err := scanGame(rows, &lp, &ps, &ls)
		if err != nil {
			return nil, err
		}
		g.LastPlayed, g.PlaySeconds, g.LastSave = lp, ps, ls
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byTitle := func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) }
	switch q.Sort {
	case "title":
		sort.SliceStable(out, byTitle)
	case "added":
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	case "playtime":
		sort.SliceStable(out, func(i, j int) bool { return out[i].PlaySeconds > out[j].PlaySeconds })
	default:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].LastPlayed != out[j].LastPlayed {
				return out[i].LastPlayed > out[j].LastPlayed
			}
			return out[i].CreatedAt > out[j].CreatedAt
		})
	}
	return out, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// GetGame loads one game with play info for the given profile ("" for none).
func (a *App) GetGame(id, profileID string) (*Game, error) {
	var lp, ps, ls int64
	g, err := scanGame(a.db.QueryRow("SELECT "+gameCols+perProfileCols+" FROM games g JOIN game_versions v ON v.id=g.current_version_id WHERE g.id=?2", profileID, id), &lp, &ps, &ls)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	g.LastPlayed, g.PlaySeconds, g.LastSave = lp, ps, ls
	return g, nil
}

func (a *App) GameCount() int {
	var n int
	a.db.QueryRow("SELECT COUNT(*) FROM games").Scan(&n)
	return n
}

// GameManifest returns the parsed manifest of the current version (nil if none).
func (a *App) GameManifest(g *Game) *Manifest {
	var raw string
	if a.db.QueryRow("SELECT manifest FROM game_versions WHERE id=?", g.CurrentVersionID).Scan(&raw) != nil || raw == "" {
		return nil
	}
	var m Manifest
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return &m
}

func (a *App) ListVersions(g *Game) ([]GameVersion, error) {
	rows, err := a.db.Query("SELECT id,version,entry,size_bytes,file_count,sdk_version,save_schema_version,created_at FROM game_versions WHERE game_id=? ORDER BY created_at DESC, rowid DESC", g.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GameVersion
	for rows.Next() {
		var v GameVersion
		if err := rows.Scan(&v.ID, &v.Version, &v.Entry, &v.SizeBytes, &v.FileCount, &v.SDKVersion, &v.SaveSchemaVersion, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.Current = v.ID == g.CurrentVersionID
		out = append(out, v)
	}
	return out, rows.Err()
}

// GameMeta is the user-editable metadata.
type GameMeta struct {
	Title       string
	Description string
	Author      string
	Genres      []string
	Tags        []string
	Orientation string
}

var reSpaces = regexp.MustCompile(`\s+`)

func cleanList(in []string, max int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.ToLower(cleanName(s, 32))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) == max {
			break
		}
	}
	return out
}

// SplitList parses a comma separated form field.
func SplitList(s string) []string { return strings.Split(s, ",") }

func (m *GameMeta) normalize() error {
	m.Title = cleanName(m.Title, 100)
	if m.Title == "" {
		return Invalid("the game needs a title")
	}
	m.Description = strings.TrimSpace(m.Description)
	if len(m.Description) > 4000 {
		m.Description = m.Description[:4000]
	}
	m.Author = cleanName(m.Author, 80)
	m.Genres = cleanList(m.Genres, 12)
	m.Tags = cleanList(m.Tags, 12)
	switch m.Orientation {
	case "landscape", "portrait":
	default:
		m.Orientation = "any"
	}
	return nil
}

func (m *GameMeta) searchText() string {
	return strings.ToLower(strings.Join(append(append([]string{m.Title, m.Author}, m.Genres...), m.Tags...), " "))
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (a *App) UpdateGameMeta(id string, m GameMeta) error {
	if err := m.normalize(); err != nil {
		return err
	}
	res, err := a.db.Exec("UPDATE games SET title=?,description=?,author=?,genres=?,tags=?,orientation=?,search_text=?,updated_at=? WHERE id=?",
		m.Title, m.Description, m.Author, mustJSON(m.Genres), mustJSON(m.Tags), m.Orientation, m.searchText(), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (a *App) SetFavorite(id string, fav bool) error {
	_, err := a.db.Exec("UPDATE games SET favorite=? WHERE id=?", fav, id)
	return err
}

// SetAllowNetwork toggles the controlled-compatibility switch that lets a
// game load resources from external HTTPS hosts.
func (a *App) SetAllowNetwork(id string, allow bool) error {
	_, err := a.db.Exec("UPDATE games SET allow_network=? WHERE id=?", allow, id)
	return err
}

var imageTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

// sniffImage validates raster image content (SVG is rejected: it can carry scripts).
func sniffImage(head []byte) (ext string, ok bool) {
	ext, ok = imageTypes[http.DetectContentType(head)]
	return
}

// SetCover stores a new cover image for the game.
func (a *App) SetCover(id string, r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, 8<<20+1))
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return fmt.Errorf("%w: cover images are limited to 8 MB", ErrTooLarge)
	}
	ext, ok := sniffImage(data)
	if !ok {
		return Invalid("cover must be a PNG, JPEG, WebP or GIF image")
	}
	var old string
	if err := a.db.QueryRow("SELECT cover_file FROM games WHERE id=?", id).Scan(&old); err != nil {
		return ErrNotFound
	}
	name := id + "-" + NewID(4) + ext
	if err := writeFileAtomic(a.dir("covers", name), data); err != nil {
		return err
	}
	if _, err := a.db.Exec("UPDATE games SET cover_file=?, updated_at=? WHERE id=?", name, now(), id); err != nil {
		os.Remove(a.dir("covers", name))
		return err
	}
	if old != "" {
		os.Remove(a.dir("covers", filepath.Base(old)))
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp-" + NewID(4)
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// CoverPath returns the on-disk cover path or "".
func (a *App) CoverPath(g *Game) string {
	if g.CoverFile == "" {
		return ""
	}
	return a.dir("covers", filepath.Base(g.CoverFile))
}

// VersionDir is the directory holding one installed version.
func (a *App) VersionDir(gameID, versionID string) string {
	return a.dir("games", gameID, versionID)
}

// OpenGameFile opens a file of the game's current version without allowing
// the path to escape the version directory.
func (a *App) OpenGameFile(gameID, versionID, rel string) (*os.File, error) {
	if !validID(gameID) || !validID(versionID) || !fs.ValidPath(rel) {
		return nil, ErrNotFound
	}
	root, err := os.OpenRoot(a.VersionDir(gameID, versionID))
	if err != nil {
		return nil, ErrNotFound
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, ErrNotFound
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

var reID = regexp.MustCompile(`^[a-z2-7]{6,64}$`)

func validID(s string) bool { return reID.MatchString(s) }

// DeleteGame removes a game, its files, saves, scores, sessions and invitations.
func (a *App) DeleteGame(id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	a.importMu.Lock()
	defer a.importMu.Unlock()
	var cover string
	if err := a.db.QueryRow("SELECT cover_file FROM games WHERE id=?", id).Scan(&cover); err != nil {
		return ErrNotFound
	}
	if _, err := a.db.Exec("DELETE FROM games WHERE id=?", id); err != nil {
		return err
	}
	a.tokens.revoke(func(t *playToken) bool { return t.GameID == id })
	if cover != "" {
		os.Remove(a.dir("covers", filepath.Base(cover)))
	}
	return os.RemoveAll(a.dir("games", id))
}

// ActivateVersion makes an installed version current (rollback / roll forward).
func (a *App) ActivateVersion(gameID, versionID string) error {
	res, err := a.db.Exec("UPDATE games SET current_version_id=?2, updated_at=?3 WHERE id=?1 AND EXISTS (SELECT 1 FROM game_versions WHERE id=?2 AND game_id=?1)", gameID, versionID, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	a.tokens.revoke(func(t *playToken) bool { return t.GameID == gameID })
	return nil
}

// DeleteVersion removes a non-current version and its files.
func (a *App) DeleteVersion(gameID, versionID string) error {
	if !validID(gameID) || !validID(versionID) {
		return ErrNotFound
	}
	res, err := a.db.Exec("DELETE FROM game_versions WHERE id=? AND game_id=? AND id NOT IN (SELECT current_version_id FROM games)", versionID, gameID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Invalid("the current version cannot be deleted")
	}
	return os.RemoveAll(a.VersionDir(gameID, versionID))
}

// ExportGame writes the current version as an importable ZIP. Games imported
// without a manifest get one generated from the library metadata.
func (a *App) ExportGame(g *Game, w io.Writer) error {
	zw := zip.NewWriter(w)
	root := a.VersionDir(g.ID, g.CurrentVersionID)
	hasManifest := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == "game.json" {
			hasManifest = true
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		zf, err := zw.Create(rel)
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err
	})
	if err != nil {
		return err
	}
	if !hasManifest {
		m := Manifest{SchemaVersion: 1, ID: g.PackageID, Title: g.Title, Description: g.Description, Version: g.Version, Author: g.Author,
			Entry: g.Entry, Genres: g.Genres, Tags: g.Tags, Orientation: g.Orientation, SaveSchemaVersion: g.SaveSchemaVersion, Features: g.Features}
		if m.ID == "" {
			m.ID = slugify(g.Title)
		}
		if m.Version == "" {
			m.Version = "1.0.0"
		}
		b, _ := json.MarshalIndent(m, "", "  ")
		zf, err := zw.Create("game.json")
		if err != nil {
			return err
		}
		if _, err := io.Copy(zf, bytes.NewReader(b)); err != nil {
			return err
		}
	}
	return zw.Close()
}

var reSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.Trim(reSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if len(s) < 3 {
		s = "game-" + NewID(4)
	}
	return s
}

// ---- collections ----

type Collection struct {
	ID    string
	Name  string
	Count int
	Has   bool // set by GameCollections
}

func (a *App) ListCollections() ([]Collection, error) {
	return a.collections("")
}

// GameCollections lists all collections, marking those containing the game.
func (a *App) GameCollections(gameID string) ([]Collection, error) {
	return a.collections(gameID)
}

func (a *App) collections(gameID string) ([]Collection, error) {
	rows, err := a.db.Query(`SELECT c.id,c.name,(SELECT COUNT(*) FROM collection_games cg WHERE cg.collection_id=c.id),
		EXISTS(SELECT 1 FROM collection_games cg WHERE cg.collection_id=c.id AND cg.game_id=?) FROM collections c ORDER BY c.name COLLATE NOCASE`, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Name, &c.Count, &c.Has); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (a *App) CreateCollection(name string) (string, error) {
	name = cleanName(name, 40)
	if name == "" {
		return "", Invalid("enter a collection name")
	}
	id := NewID(8)
	_, err := a.db.Exec("INSERT INTO collections(id,name,created_at) VALUES(?,?,?)", id, name, now())
	return id, err
}

func (a *App) DeleteCollection(id string) error {
	_, err := a.db.Exec("DELETE FROM collections WHERE id=?", id)
	return err
}

func (a *App) SetGameInCollection(collectionID, gameID string, in bool) error {
	if in {
		_, err := a.db.Exec("INSERT OR IGNORE INTO collection_games(collection_id,game_id) SELECT c.id,g.id FROM collections c, games g WHERE c.id=? AND g.id=?", collectionID, gameID)
		return err
	}
	_, err := a.db.Exec("DELETE FROM collection_games WHERE collection_id=? AND game_id=?", collectionID, gameID)
	return err
}
