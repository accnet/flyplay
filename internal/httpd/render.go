package httpd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"flyplay"
	"flyplay/internal/app"
)

// View is the data every page template receives.
type View struct {
	Title      string
	Active     string
	Session    *app.Session
	CSRF       string
	Accent     string
	Flash      string
	FlashError bool
	Version    string
	SDKVersion string
	D          map[string]any
}

func fmtDuration(sec int64) string {
	switch {
	case sec <= 0:
		return "0m"
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%dh %02dm", sec/3600, sec%3600/60)
}

func fmtAgo(ts int64) string {
	if ts <= 0 {
		return "never"
	}
	d := time.Since(time.Unix(ts, 0))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return time.Unix(ts, 0).Format("2 Jan 2006")
}

func fmtBytes(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
}

func hue(s string) int {
	h := fnv.New32a()
	h.Write([]byte(s))
	return int(h.Sum32() % 360)
}

func initials(s string) string {
	out := []rune{}
	for _, w := range strings.Fields(s) {
		r := []rune(w)[0]
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, unicode.ToUpper(r))
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

var funcs = template.FuncMap{
	"dur":      fmtDuration,
	"ago":      fmtAgo,
	"bytes":    fmtBytes,
	"hue":      hue,
	"device":   deviceLabel,
	"initials": initials,
	"join":     func(v []string) string { return strings.Join(v, ", ") },
	"date": func(ts int64) string {
		if ts <= 0 {
			return "—"
		}
		return time.Unix(ts, 0).Format("2 Jan 2006, 15:04")
	},
	"iso": func(ts int64) string { return time.Unix(ts, 0).UTC().Format(time.RFC3339) },
	"json": func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	},
	"pct": func(a, b int64) int {
		if b <= 0 {
			return 0
		}
		return int(min(100, a*100/b))
	},
	"first": func(v []string) string {
		if len(v) == 0 {
			return ""
		}
		return v[0]
	},
	"deref": func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	},
	"levelName": func(l string) string {
		switch l {
		case "full":
			return "Full integration"
		case "sdk":
			return "SDK-compatible"
		}
		return "Basic"
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"seq": func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
	},
}

func (s *Server) loadTemplates() error {
	s.tpl = map[string]*template.Template{}
	pages, err := fs.Glob(flyplay.Assets, "web/templates/*.html")
	if err != nil {
		return err
	}
	for _, p := range pages {
		name := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".html")
		if strings.HasPrefix(name, "_") {
			continue
		}
		t, err := template.New(name).Funcs(funcs).ParseFS(flyplay.Assets, "web/templates/_*.html", p)
		if err != nil {
			return fmt.Errorf("template %s: %w", name, err)
		}
		s.tpl[name] = t
	}
	return nil
}

var reAccent = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) view(w http.ResponseWriter, r *http.Request, d map[string]any) *View {
	v := &View{Session: sess(r), Version: flyplay.Version, SDKVersion: flyplay.SDKVersion, D: d,
		Accent: s.app.SettingOr("accent", "#4cc2ff")}
	if !reAccent.MatchString(v.Accent) {
		v.Accent = "#4cc2ff"
	}
	if v.Session != nil {
		v.CSRF = v.Session.CSRF
	}
	if c, err := r.Cookie("fp_flash"); err == nil && c.Value != "" {
		if msg, err := url.QueryUnescape(c.Value); err == nil {
			v.Flash = msg
			if strings.HasPrefix(msg, "!") {
				v.Flash, v.FlashError = msg[1:], true
			}
		}
		http.SetCookie(w, &http.Cookie{Name: "fp_flash", Value: "", Path: "/", MaxAge: -1})
	}
	if t, ok := d["Title"].(string); ok {
		v.Title = t
	}
	if a, ok := d["Active"].(string); ok {
		v.Active = a
	}
	return v
}

// render executes template `name` ("page" block) or, for "name#block", a partial.
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, d map[string]any) {
	block := "page"
	if i := strings.IndexByte(name, '#'); i > 0 {
		name, block = name[:i], name[i+1:]
	}
	t := s.tpl[name]
	if t == nil {
		http.Error(w, "missing template "+name, 500)
		return
	}
	if d == nil {
		d = map[string]any{}
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, block, s.view(w, r, d)); err != nil {
		s.log.Error("render", "template", name, "err", err)
		http.Error(w, "template error", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

// ---- minimal Markdown renderer for the bundled SDK docs ----

var (
	reInlineCode = regexp.MustCompile("`([^`]+)`")
	reBold       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reLink       = regexp.MustCompile(`\[([^\]]+)\]\(((?:https://|/|#)[^)\s]*)\)`)
)

func mdInline(s string) string {
	s = html.EscapeString(s)
	s = reInlineCode.ReplaceAllString(s, "<code>$1</code>")
	s = reBold.ReplaceAllString(s, "<strong>$1</strong>")
	s = reLink.ReplaceAllString(s, `<a href="$2">$1</a>`)
	return s
}

func renderMarkdown(src string) template.HTML {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	inCode, inList, inTable := false, "", false
	var para []string
	flush := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + mdInline(strings.Join(para, " ")) + "</p>\n")
			para = nil
		}
	}
	closeBlocks := func() {
		flush()
		if inList != "" {
			b.WriteString("</" + inList + ">\n")
			inList = ""
		}
		if inTable {
			b.WriteString("</tbody></table></div>\n")
			inTable = false
		}
	}
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		if strings.HasPrefix(ln, "```") {
			if inCode {
				b.WriteString("</code></pre>\n")
			} else {
				closeBlocks()
				b.WriteString("<pre><code>")
			}
			inCode = !inCode
			continue
		}
		if inCode {
			b.WriteString(html.EscapeString(ln) + "\n")
			continue
		}
		t := strings.TrimSpace(ln)
		switch {
		case t == "":
			closeBlocks()
		case strings.HasPrefix(t, "#"):
			closeBlocks()
			n := len(t) - len(strings.TrimLeft(t, "#"))
			if n > 4 {
				n = 4
			}
			txt := strings.TrimSpace(t[n:])
			b.WriteString(fmt.Sprintf("<h%d id=\"%s\">%s</h%d>\n", n, slug(txt), mdInline(txt), n))
		case strings.HasPrefix(t, "|"):
			flush()
			cells := strings.Split(strings.Trim(t, "|"), "|")
			if !inTable {
				if inList != "" {
					b.WriteString("</" + inList + ">\n")
					inList = ""
				}
				b.WriteString("<div class=\"table-wrap\"><table><thead><tr>")
				for _, c := range cells {
					b.WriteString("<th>" + mdInline(strings.TrimSpace(c)) + "</th>")
				}
				b.WriteString("</tr></thead><tbody>\n")
				inTable = true
				if i+1 < len(lines) && strings.Contains(lines[i+1], "---") {
					i++
				}
				continue
			}
			b.WriteString("<tr>")
			for _, c := range cells {
				b.WriteString("<td>" + mdInline(strings.TrimSpace(c)) + "</td>")
			}
			b.WriteString("</tr>\n")
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* "):
			flush()
			if inList != "ul" {
				closeBlocks()
				b.WriteString("<ul>\n")
				inList = "ul"
			}
			b.WriteString("<li>" + mdInline(t[2:]) + "</li>\n")
		case len(t) > 2 && t[0] >= '0' && t[0] <= '9' && strings.Contains(t[:min(4, len(t))], ". "):
			flush()
			if inList != "ol" {
				closeBlocks()
				b.WriteString("<ol>\n")
				inList = "ol"
			}
			b.WriteString("<li>" + mdInline(t[strings.Index(t, ". ")+2:]) + "</li>\n")
		default:
			if inList != "" && strings.HasPrefix(ln, "  ") {
				b.WriteString(" " + mdInline(t))
				continue
			}
			para = append(para, t)
		}
	}
	closeBlocks()
	return template.HTML(b.String())
}

var reSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(reSlugChars.ReplaceAllString(strings.ToLower(s), "-"), "-")
}
