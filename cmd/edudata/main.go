package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"edudata/internal/api"
	"edudata/internal/config"
	"edudata/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	st := store.New(cfg.DataDir)

	mux := http.NewServeMux()
	api.Register(mux, st, cfg)

	// Serve the frontend (the existing app) as static files.
	appDir := resolveAppDir()
	api.SetFrontendDir(appDir)
	fs := http.FileServer(http.Dir(appDir))
	mux.Handle("/", spaFallback(fs, appDir))

	addr := "127.0.0.1:8787"
	if p := strings.TrimSpace(os.Getenv("EDUDATA_PORT")); p != "" {
		addr = "127.0.0.1:" + p
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// if fixed port busy, pick a free one
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			log.Fatalf("não foi possível iniciar o servidor: %v", err)
		}
	}
	url := "http://" + ln.Addr().String()
	fmt.Println("EduData Concept (Go) a correr em:", url)
	fmt.Println("Pasta de dados:", cfg.DataDir)

	if os.Getenv("EDUDATA_NO_BROWSER") == "" {
		go openBrowser(url)
	}

	srv := &http.Server{
		Handler:           logRequests(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("servidor terminou com erro: %v", err)
	}
}

func resolveAppDir() string {
	// Prefer ./app next to the executable, then next to cwd.
	exe, _ := os.Executable()
	candidates := []string{
		filepath.Join(filepath.Dir(exe), "app"),
		filepath.Join(".", "app"),
	}
	// also handle `go run` from goapp dir
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "app"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	// fallback
	return "app"
}

// spaFallback serves static files; for unknown paths without extension it returns index.html.
func spaFallback(fs http.Handler, appDir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// let /api/* be handled elsewhere (mux already matched first for exact patterns, but just in case)
		if len(p) >= 4 && p[:4] == "/api" {
			http.NotFound(w, r)
			return
		}
		// dados de base: pacote instalado em <Dados>/Base tem prioridade sobre app/data
		if len(p) >= 6 && p[:6] == "/data/" && api.ServeDadosEstaticos(w, r) {
			return
		}
		clean := filepath.Clean(p)
		full := filepath.Join(appDir, clean)
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		// if it looks like a file request that doesn't exist, 404
		if filepath.Ext(clean) != "" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(appDir, "index.html"))
	})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// keep logs quiet for static assets; log api calls
		if len(r.URL.Path) >= 4 && r.URL.Path[:4] == "/api" {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

func openBrowser(url string) {
	// give server a moment
	time.Sleep(300 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
