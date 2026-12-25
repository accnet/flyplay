// Command flyarcade runs the FlyArcade personal game console server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"flyarcade"
	"flyarcade/internal/app"
	"flyarcade/internal/httpd"
)

func main() {
	envFile := flag.String("env", "", "path to an env file with FLYARCADE_* settings (default: ./flyarcade.env if present)")
	showVersion := flag.Bool("version", false, "print version and exit")
	healthcheck := flag.Bool("healthcheck", false, "query the local health endpoint and exit (for container health checks)")
	resetPw := flag.Bool("reset-password", false, "set a new owner password (reads it from standard input) and exit; stop the server first")
	flag.Parse()
	if *showVersion {
		fmt.Println("flyarcade", flyarcade.Version)
		return
	}
	if *envFile != "" {
		if err := app.LoadEnvFile(*envFile); err != nil {
			fatal("env file: %v", err)
		}
	} else if _, err := os.Stat("flyarcade.env"); err == nil {
		app.LoadEnvFile("flyarcade.env")
	}
	cfg, err := app.ConfigFromEnv()
	if err != nil {
		fatal("configuration: %v", err)
	}
	if *healthcheck {
		c := http.Client{Timeout: 3 * time.Second}
		hcHost := cfg.Bind
		if hcHost == "" || hcHost == "0.0.0.0" || hcHost == "::" {
			hcHost = "127.0.0.1"
		}
		resp, err := c.Get("http://" + net.JoinHostPort(hcHost, strconv.Itoa(cfg.Port)) + "/healthz")
		if err != nil || resp.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a, err := app.Open(cfg, log)
	if err != nil {
		fatal("startup: %v", err)
	}
	if *resetPw {
		fmt.Fprint(os.Stderr, "New owner password (at least 8 characters): ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		err := a.ResetOwnerPassword(strings.TrimRight(line, "\r\n"))
		a.Close()
		if err != nil {
			fatal("reset password: %v", err)
		}
		fmt.Fprintln(os.Stderr, "\nPassword changed. All owner sessions were signed out.")
		return
	}
	a.SweepSessions(true) // sessions left open by a previous run
	srv, err := httpd.New(a)
	if err != nil {
		fatal("startup: %v", err)
	}
	mk := func(port int, h http.Handler) *http.Server {
		return &http.Server{Addr: net.JoinHostPort(cfg.Bind, strconv.Itoa(port)), Handler: h,
			ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	}
	appSrv, gameSrv := mk(cfg.Port, srv.AppHandler()), mk(cfg.GamePort, srv.GameHandler())
	errc := make(chan error, 2)
	for _, hs := range []*http.Server{appSrv, gameSrv} {
		ln, err := net.Listen("tcp", hs.Addr)
		if err != nil {
			fatal("listen %s: %v", hs.Addr, err)
		}
		go func(hs *http.Server) { errc <- hs.Serve(ln) }(hs)
	}

	host := cfg.Bind
	if host == "0.0.0.0" || host == "::" || host == "" {
		host = "localhost"
	}
	url := cfg.PublicURL
	if url == "" {
		url = "http://" + net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	}
	fmt.Fprintf(os.Stderr, "\n  FlyArcade %s is running\n  Open:        %s\n  Game origin: port %d\n  Data:        %s\n", flyarcade.Version, url, cfg.GamePort, a.Cfg.DataDir)
	if !a.SetupDone() {
		fmt.Fprintf(os.Stderr, "\n  First run: open the address above to create the owner account.\n  Setup code (needed only when setting up from another device): %s\n", a.SetupToken())
	}
	fmt.Fprintln(os.Stderr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.Maint.RLock()
				a.SweepSessions(false)
				if n++; n%30 == 0 {
					a.PurgeExpired()
					a.CleanStaging(24 * time.Hour)
				}
				a.Maint.RUnlock()
			}
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server stopped", "err", err)
		}
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	appSrv.Shutdown(sctx)
	gameSrv.Shutdown(sctx)
	a.Maint.Lock()
	a.SweepSessions(true)
	a.Close()
	a.Maint.Unlock()
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "flyarcade: "+format+"\n", args...)
	os.Exit(1)
}
