package app

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration, read from environment variables
// (optionally pre-loaded from an env file).
type Config struct {
	DataDir       string
	Bind          string
	Port          int
	GamePort      int
	PublicURL     string // external URL of the launcher, e.g. https://arcade.example.com
	GamePublicURL string // external URL of the game origin, e.g. https://play.example.com
	TrustProxy    bool
	MaxUploadMB   int64
	MaxGameMB     int64
	MaxLibraryMB  int64
	MaxFiles      int
	MaxSaveKB     int64
}

// LoadEnvFile loads KEY=VALUE lines into the process environment without
// overriding variables that are already set.
func LoadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return sc.Err()
}

func envStr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int64) (int64, error) {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s: invalid number %q", k, v)
	}
	return n, nil
}

// ConfigFromEnv builds the configuration and validates it.
func ConfigFromEnv() (Config, error) {
	c := Config{
		DataDir:       envStr("FLYARCADE_DATA_DIR", "./data"),
		Bind:          envStr("FLYARCADE_BIND", "127.0.0.1"),
		PublicURL:     strings.TrimRight(envStr("FLYARCADE_PUBLIC_URL", ""), "/"),
		GamePublicURL: strings.TrimRight(envStr("FLYARCADE_GAME_PUBLIC_URL", ""), "/"),
		TrustProxy:    envStr("FLYARCADE_TRUST_PROXY", "false") == "true",
	}
	var err error
	var n int64
	if n, err = envInt("FLYARCADE_PORT", 8484); err != nil {
		return c, err
	}
	c.Port = int(n)
	if n, err = envInt("FLYARCADE_GAME_PORT", 8485); err != nil {
		return c, err
	}
	c.GamePort = int(n)
	if c.MaxUploadMB, err = envInt("FLYARCADE_MAX_UPLOAD_MB", 256); err != nil {
		return c, err
	}
	if c.MaxGameMB, err = envInt("FLYARCADE_MAX_GAME_MB", 512); err != nil {
		return c, err
	}
	if c.MaxLibraryMB, err = envInt("FLYARCADE_MAX_LIBRARY_MB", 20480); err != nil {
		return c, err
	}
	if n, err = envInt("FLYARCADE_MAX_FILES", 5000); err != nil {
		return c, err
	}
	c.MaxFiles = int(n)
	if c.MaxSaveKB, err = envInt("FLYARCADE_MAX_SAVE_KB", 1024); err != nil {
		return c, err
	}
	if c.Port == c.GamePort {
		return c, fmt.Errorf("FLYARCADE_PORT and FLYARCADE_GAME_PORT must differ: games are served from a separate origin")
	}
	if (c.PublicURL == "") != (c.GamePublicURL == "") {
		return c, fmt.Errorf("set both FLYARCADE_PUBLIC_URL and FLYARCADE_GAME_PUBLIC_URL, or neither")
	}
	if c.PublicURL != "" {
		a, err1 := url.Parse(c.PublicURL)
		g, err2 := url.Parse(c.GamePublicURL)
		if err1 != nil || err2 != nil || a.Host == "" || g.Host == "" {
			return c, fmt.Errorf("public URLs must be absolute, e.g. https://arcade.example.com")
		}
		if a.Scheme == g.Scheme && a.Host == g.Host {
			return c, fmt.Errorf("the game origin must differ from the launcher origin")
		}
	}
	return c, nil
}
