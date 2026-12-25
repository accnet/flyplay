package httpd

import (
	"bytes"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"flyarcade/internal/app"
)

// Content types are fixed here rather than read from the host's MIME
// database, so behaviour is identical on Windows, Linux and in containers.
var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".cjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".map": "application/json",
	".wasm": "application/wasm", ".txt": "text/plain; charset=utf-8", ".xml": "application/xml", ".csv": "text/csv",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".svg": "image/svg+xml", ".ico": "image/x-icon", ".bmp": "image/bmp", ".ktx2": "image/ktx2",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".flac": "audio/flac", ".opus": "audio/ogg",
	".mp4": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".glb": "model/gltf-binary", ".gltf": "model/gltf+json", ".obj": "text/plain; charset=utf-8", ".mtl": "text/plain; charset=utf-8",
	".fnt": "text/plain; charset=utf-8", ".atlas": "text/plain; charset=utf-8", ".glsl": "text/plain; charset=utf-8",
	".vert": "text/plain; charset=utf-8", ".frag": "text/plain; charset=utf-8", ".wgsl": "text/plain; charset=utf-8",
	".tmx": "application/xml", ".tsx": "application/xml", ".webmanifest": "application/manifest+json",
}

// gameSandbox is applied both on the iframe element and (as a CSP directive)
// on every game document, so a game opened directly in a tab is sandboxed too.
// There is deliberately no allow-same-origin: the game runs in an opaque origin.
const gameSandbox = "allow-scripts allow-pointer-lock"

func (s *Server) gameCSP(r *http.Request, allowNetwork bool) string {
	self := s.gameOrigin2(r)
	ext := ""
	if allowNetwork {
		ext = " https:"
	}
	return "default-src " + self + " data: blob:" + ext +
		"; script-src " + self + " 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:" + ext +
		"; style-src " + self + " 'unsafe-inline' data:" + ext +
		"; img-src " + self + " data: blob:" + ext +
		"; media-src " + self + " data: blob:" + ext +
		"; font-src " + self + " data:" + ext +
		"; connect-src " + self + " data: blob:" + ext +
		"; worker-src " + self + " blob: data:" +
		"; frame-src " + self + " data: blob:" +
		"; object-src 'none'; form-action 'none'; base-uri " + self +
		"; frame-ancestors " + s.appOrigin(r) +
		"; sandbox " + gameSandbox
}

// gameOrigin2 is the game origin as seen from a request to the game server itself.
func (s *Server) gameOrigin2(r *http.Request) string {
	if s.cfg.GamePublicURL != "" {
		return s.cfg.GamePublicURL
	}
	return s.scheme(r) + "://" + r.Host
}

// GameHandler serves installed game files on the dedicated game origin.
// Access is granted by an unguessable per-session play token in the path;
// cookies are neither needed nor read here.
func (s *Server) GameHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/g/{token}/{path...}", s.serveGameFile)
	m.HandleFunc("GET /healthz", s.health)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.app.Maint.RLock()
		defer s.app.Maint.RUnlock()
		m.ServeHTTP(w, r)
	})
}

var reHead = regexp.MustCompile(`(?i)<head[^>]*>`)
var reHTMLTag = regexp.MustCompile(`(?i)<html[^>]*>`)
var reDoctype = regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`)

func (s *Server) serveGameFile(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	// Sandboxed documents have an opaque origin, so their own sub-resource
	// requests (ES modules, fetch, WebAssembly, fonts) are cross-origin and
	// need CORS. The token in the URL is the access control.
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=(), payment=(), usb=(), serial=(), hid=(), bluetooth=(), display-capture=()")
	switch r.Method {
	case http.MethodOptions:
		h.Set("Access-Control-Allow-Methods", "GET, HEAD")
		h.Set("Access-Control-Allow-Headers", "*")
		h.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	gf, ok := s.app.ResolveToken(r.PathValue("token"))
	if !ok {
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		http.Error(w, "This play session has ended. Return to FlyArcade and start the game again.", http.StatusForbidden)
		return
	}
	h.Set("Content-Security-Policy", s.gameCSP(r, gf.AllowNetwork))
	rel := path.Clean("/" + r.PathValue("path"))[1:]
	if rel == "" || strings.HasSuffix(r.URL.Path, "/") {
		rel = path.Join(rel, "index.html")
	}
	f, err := s.app.OpenGameFile(gf.GameID, gf.VersionID, rel)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	ext := strings.ToLower(path.Ext(rel))
	ctype := mimeTypes[ext]
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h.Set("Content-Type", ctype)
	if (ext == ".html" || ext == ".htm") && st.Size() <= 16<<20 {
		src, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "read error", 500)
			return
		}
		h.Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(s.injectShim(src, gf)))
		return
	}
	h.Set("Cache-Control", "private, max-age=600")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// injectShim adds the compatibility bootstrap (emulated localStorage for the
// opaque origin, seeded with this profile's stored snapshot) before any game
// script runs. The stored file is not modified.
func (s *Server) injectShim(src []byte, gf app.GameFile) []byte {
	snapshot := s.app.LegacyStorage(gf.ProfileID, gf.GameID)
	// json output is safe inside <script>: encoding/json escapes <, > and &.
	var safe bytes.Buffer
	safe.WriteString("<script>window.__FLYARCADE_BOOT__={storage:")
	safe.Write(escapeScriptJSON(snapshot))
	safe.WriteString("};</script><script>")
	safe.WriteString(s.shim)
	safe.WriteString("</script>")
	at := 0
	if loc := reHead.FindIndex(src); loc != nil {
		at = loc[1]
	} else if loc := reHTMLTag.FindIndex(src); loc != nil {
		at = loc[1]
	} else if loc := reDoctype.FindIndex(src); loc != nil {
		at = loc[1]
	}
	out := make([]byte, 0, len(src)+safe.Len())
	out = append(out, src[:at]...)
	out = append(out, safe.Bytes()...)
	return append(out, src[at:]...)
}

func escapeScriptJSON(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("<"), []byte(`\u003c`))
	b = bytes.ReplaceAll(b, []byte(">"), []byte(`\u003e`))
	b = bytes.ReplaceAll(b, []byte("\u2028"), []byte(`\u2028`))
	b = bytes.ReplaceAll(b, []byte("\u2029"), []byte(`\u2029`))
	return b
}
