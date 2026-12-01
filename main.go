// Jiraf — een lokale Jira-mock (REST API v2 + Agile 1.0) om flow-dashboards te testen.
// Alleen synthetische data. Start: go run .   (of jiraf.exe)  → GUI op http://localhost:8080/jiraf/
package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

//go:embed assets/gui.html
var guiHTML []byte

//go:embed assets/jiraf.default.json
var defaultConfig []byte

const version = "1.1.0"

type App struct {
	mu     sync.RWMutex
	cfg    *Config
	store  *Store
	path   string
	calls  atomic.Int64
	logMu  sync.Mutex
	log    []logEntry
	logSeq int
}

type logEntry struct {
	Seq    int    `json:"seq"`
	Time   string `json:"time"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	Ms     int64  `json:"ms"`
	Origin string `json:"origin"`
	Note   string `json:"note"`
}

func main() {
	cfgPath := flag.String("config", "jiraf.json", "pad naar het configuratiebestand")
	port := flag.Int("port", 0, "poort (overschrijft server.port)")
	flag.Parse()
	if _, err := os.Stat(*cfgPath); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(*cfgPath, defaultConfig, 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("Standaardconfiguratie geschreven naar %s", *cfgPath)
	}
	cfg, err := loadConfig(*cfgPath)
	if err == nil {
		ensureWWW(cfg.Server.StaticDir)
	}
	if err != nil {
		log.Fatalf("Configuratie: %v", err)
	}
	if *port > 0 {
		cfg.Server.Port = *port
	}
	start := time.Now()
	st, err := generate(cfg)
	if err != nil {
		log.Fatalf("Genereren: %v", err)
	}
	app := &App{cfg: cfg, store: st, path: *cfgPath}
	log.Printf("Jiraf %s: %d issues in %d projecten gegenereerd in %v", version, len(st.issues), len(st.projects), time.Since(start).Round(time.Millisecond))
	if cfg.Server.StaticPort > 0 {
		go func() {
			addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.StaticPort)
			log.Printf("Statische pagina's (tweede origin) op http://%s/www/", addr)
			log.Println(http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				app.mu.RLock()
				c := app.cfg
				app.mu.RUnlock()
				host := strings.Split(r.Host, ":")[0]
				jira := fmt.Sprintf("http://%s:%d%s", host, c.Server.Port, c.Server.ContextPath)
				switch {
				case r.URL.Path == "/jiraf/radix-config.js":
					w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
					fmt.Fprint(w, app.current().radixConfig(jira))
				case strings.HasPrefix(r.URL.Path, "/www/"):
					app.serveWWW(w, r, c, jira)
				default:
					http.NotFound(w, r)
				}
			})))
		}()
	}
	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	log.Printf("GUI:  http://%s/jiraf/", addr)
	log.Printf("Jira: http://%s%s/rest/api/2/myself", addr, cfg.Server.ContextPath)
	log.Fatal(http.ListenAndServe(addr, app))
}

// serveWWW serveert de statische map. Een ontbrekende config.js (in welke submap ook) wordt
// automatisch aangevuld met een configuratie die bij de mockdata past, voor Radix ART
// (window.RADIX_ART_CONFIG) én Radix Scrum (window.RADIX_CONFIG).
func (a *App) serveWWW(w http.ResponseWriter, r *http.Request, cfg *Config, jira string) string {
	rel := strings.TrimPrefix(r.URL.Path, "/www/")
	if path.Base(rel) == "config.js" && !strings.Contains(rel, "..") && !fileExists(cfg.Server.StaticDir, filepath.FromSlash(rel)) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		st := a.current()
		fmt.Fprint(w, st.radixConfig(jira)+"\n"+st.scrumConfig(jira))
		return "automatische Radix-config"
	}
	http.StripPrefix("/www/", noCache(http.FileServer(http.Dir(cfg.Server.StaticDir)))).ServeHTTP(w, r)
	return ""
}

func fileExists(dir, name string) bool {
	st, err := os.Stat(filepath.Join(dir, name))
	return err == nil && !st.IsDir()
}

func (a *App) current() *Store {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.store
}

func (a *App) base(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return scheme + "://" + r.Host + a.cfg.Server.ContextPath
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(c int) {
	r.code = c
	r.ResponseWriter.WriteHeader(c)
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	rec := &recorder{ResponseWriter: w, code: 200}
	note := a.route(rec, r)
	if !strings.HasPrefix(r.URL.Path, "/jiraf/api/log") {
		a.addLog(r, rec.code, time.Since(t0), note)
	}
}

func (a *App) addLog(r *http.Request, code int, d time.Duration, note string) {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	a.logSeq++
	a.log = append(a.log, logEntry{Seq: a.logSeq, Time: time.Now().Format("15:04:05.000"), Method: r.Method, Path: r.URL.RequestURI(), Status: code, Ms: d.Milliseconds(), Origin: r.Header.Get("Origin"), Note: note})
	if len(a.log) > 500 {
		a.log = a.log[len(a.log)-500:]
	}
}

func (a *App) route(w http.ResponseWriter, r *http.Request) string {
	a.mu.RLock()
	cfg := a.cfg
	a.mu.RUnlock()
	p := r.URL.Path
	switch {
	case p == "/" || p == "/jiraf":
		http.Redirect(w, r, "/jiraf/", http.StatusFound)
		return ""
	case p == "/favicon.ico":
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><text y=".9em" font-size="90">🦒</text></svg>`)
		return ""
	case p == "/jiraf/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(guiHTML)
		return ""
	case strings.HasPrefix(p, "/jiraf/"):
		a.guiAPI(w, r)
		return ""
	case strings.HasPrefix(p, "/www/"):
		return a.serveWWW(w, r, cfg, a.base(r))
	}
	// Alles hieronder is "Jira" (eventueel onder een contextpad).
	jp := p
	if cfg.Server.ContextPath != "" {
		if !strings.HasPrefix(p, cfg.Server.ContextPath+"/") {
			notFound(w)
			return "buiten contextpad"
		}
		jp = strings.TrimPrefix(p, cfg.Server.ContextPath)
	}
	a.cors(w, r, cfg)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return "CORS-preflight"
	}
	switch jp {
	case "/login.jsp":
		return a.login(w, r, cfg)
	case "/logout":
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "", Path: "/", MaxAge: -1})
		http.Redirect(w, r, cfg.Server.ContextPath+"/login.jsp", http.StatusFound)
		return "uitgelogd"
	}
	if !strings.HasPrefix(jp, "/rest/") {
		notFound(w)
		return ""
	}
	if note, stop := a.faults(w, r, cfg); stop {
		return note
	}
	if !a.authorized(r, cfg) {
		if cfg.Server.Auth == "basic" {
			w.Header().Set("WWW-Authenticate", `Basic realm="Jiraf"`)
		}
		w.Header().Set("X-Seraph-LoginReason", "AUTHENTICATED_FAILED")
		writeJSON(w, 401, jiraErr("You are not authenticated. Authentication required to perform this operation."))
		return "niet ingelogd"
	}
	w.Header().Set("X-AUSERNAME", cfg.Server.User.Name)
	a.jiraAPI(w, r, a.current(), jp)
	return ""
}

func (a *App) cors(w http.ResponseWriter, r *http.Request, cfg *Config) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	ok := false
	for _, o := range cfg.Server.CORSOrigins {
		if o == "*" || strings.EqualFold(strings.TrimRight(o, "/"), origin) {
			ok = true
		}
	}
	if !ok {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Credentials", "true")
	h.Add("Vary", "Origin")
	h.Set("Access-Control-Expose-Headers", "Retry-After, X-AUSERNAME")
	if r.Method == http.MethodOptions {
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if req := r.Header.Get("Access-Control-Request-Headers"); req != "" {
			h.Set("Access-Control-Allow-Headers", req)
		}
		h.Set("Access-Control-Max-Age", "600")
	}
}

func (a *App) authorized(r *http.Request, cfg *Config) bool {
	switch cfg.Server.Auth {
	case "open":
		return true
	case "cookie":
		c, err := r.Cookie("JSESSIONID")
		return err == nil && c.Value == "jiraf-sessie"
	case "basic":
		if c, err := r.Cookie("JSESSIONID"); err == nil && c.Value == "jiraf-sessie" {
			return true
		}
		h := r.Header.Get("Authorization")
		if strings.HasPrefix(h, "Basic ") {
			b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
			return string(b) == cfg.Server.User.Name+":"+cfg.Server.Password
		}
	}
	return false
}

func (a *App) login(w http.ResponseWriter, r *http.Request, cfg *Config) string {
	if r.Method == http.MethodPost {
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "jiraf-sessie", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		dest := r.URL.Query().Get("os_destination")
		if dest == "" || !strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "//") {
			dest = "/jiraf/"
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return "ingelogd"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Log in - Jiraf</title><body style="font-family:sans-serif;max-width:420px;margin:60px auto">
<h2>Jiraf — inloggen (mock)</h2><p>Dit is een nep-loginpagina. Klik om een sessiecookie te krijgen als <b>%s</b>.</p>
<form method="post"><button style="padding:8px 16px">Inloggen</button></form></body>`, cfg.Server.User.DisplayName)
	return "loginpagina"
}

// faults simuleert netwerk- en serverproblemen. true = antwoord al verstuurd.
func (a *App) faults(w http.ResponseWriter, r *http.Request, cfg *Config) (string, bool) {
	f := cfg.Faults
	n := a.calls.Add(1)
	if f.HangPaths != "" {
		if re, err := regexp.Compile(f.HangPaths); err == nil && re.MatchString(r.URL.Path) {
			select {
			case <-time.After(90 * time.Second):
			case <-r.Context().Done():
				return "hang afgebroken door client", true
			}
		}
	}
	if d := f.LatencyMs; d > 0 || f.JitterMs > 0 {
		j := 0
		if f.JitterMs > 0 {
			j = rand.Intn(f.JitterMs)
		}
		time.Sleep(time.Duration(d+j) * time.Millisecond)
	}
	switch {
	case f.Force401:
		writeJSON(w, 401, jiraErr("You are not authenticated. Authentication required to perform this operation."))
		return "fout: 401 geforceerd", true
	case f.SSORedirect:
		http.Redirect(w, r, cfg.Server.ContextPath+"/login.jsp?os_destination="+r.URL.Path, http.StatusFound)
		return "fout: SSO-redirect", true
	case f.HTMLLogin:
		w.Header().Set("Content-Type", "text/html;charset=UTF-8")
		w.WriteHeader(200)
		io.WriteString(w, "<!DOCTYPE html><html><head><title>Log in - Jira</title></head><body>Sessie verlopen. Log opnieuw in.</body></html>")
		return "fout: HTML-loginpagina", true
	case f.Rate429Every > 0 && n%int64(f.Rate429Every) == 0:
		w.Header().Set("Retry-After", fmt.Sprint(f.RetryAfterSec))
		writeJSON(w, 429, jiraErr("Rate limit exceeded."))
		return "fout: 429", true
	case f.Error500Rate > 0 && rand.Float64() < f.Error500Rate:
		writeJSON(w, 500, jiraErr("Internal server error (gesimuleerd door Jiraf)."))
		return "fout: 500", true
	}
	return "", false
}

// ---------- GUI-API ----------

func (a *App) guiAPI(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/jiraf")
	switch {
	case p == "/radix-config.js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		a.mu.RLock()
		cfg := a.cfg
		a.mu.RUnlock()
		a.cors(w, r, cfg)
		fmt.Fprint(w, a.current().radixConfig(a.base(r)))
	case p == "/api/config" && r.Method == http.MethodGet:
		a.mu.RLock()
		defer a.mu.RUnlock()
		writeJSON(w, 200, map[string]any{"config": a.cfg, "path": a.path, "version": version})
	case p == "/api/config" && r.Method == http.MethodPut:
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		cfg, err := parseConfig(b)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		a.mu.RLock()
		oldPort, oldStatic := a.cfg.Server.Port, a.cfg.Server.StaticPort
		a.mu.RUnlock()
		t0 := time.Now()
		st, err := generate(cfg)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		msg := fmt.Sprintf("%d issues gegenereerd in %v", len(st.issues), time.Since(t0).Round(time.Millisecond))
		if r.URL.Query().Get("save") == "1" {
			if err := cfg.save(a.path); err != nil {
				writeJSON(w, 500, map[string]any{"error": "opslaan mislukt: " + err.Error()})
				return
			}
			msg += "; opgeslagen in " + a.path
		}
		if cfg.Server.Port != oldPort || cfg.Server.StaticPort != oldStatic {
			msg += "; let op: poortwijzigingen werken pas na herstart"
		}
		a.mu.Lock()
		a.cfg, a.store = cfg, st
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
	case p == "/api/faults" && r.Method == http.MethodPut:
		var f Faults
		if err := json.NewDecoder(r.Body).Decode(&f); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if f.HangPaths != "" {
			if _, err := regexp.Compile(f.HangPaths); err != nil {
				writeJSON(w, 400, map[string]any{"error": "hangPaths is geen geldige regex"})
				return
			}
		}
		a.mu.Lock()
		c := *a.cfg
		c.Faults = f
		a.cfg = &c
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "message": "Foutsimulatie bijgewerkt (direct actief, niet opgeslagen)"})
	case p == "/api/reload" && r.Method == http.MethodPost:
		cfg, err := loadConfig(a.path)
		if err == nil {
			var st *Store
			if st, err = generate(cfg); err == nil {
				a.mu.Lock()
				a.cfg, a.store = cfg, st
				a.mu.Unlock()
				writeJSON(w, 200, map[string]any{"ok": true, "message": fmt.Sprintf("Opnieuw geladen uit %s: %d issues", a.path, len(st.issues))})
				return
			}
		}
		writeJSON(w, 400, map[string]any{"error": err.Error()})
	case p == "/api/default" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		w.Write(defaultConfig)
	case p == "/api/stats":
		writeJSON(w, 200, a.current().stats())
	case p == "/api/log" && r.Method == http.MethodDelete:
		a.logMu.Lock()
		a.log = nil
		a.logMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
	case p == "/api/log":
		a.logMu.Lock()
		out := append([]logEntry(nil), a.log...)
		a.logMu.Unlock()
		writeJSON(w, 200, out)
	default:
		notFound(w)
	}
}
