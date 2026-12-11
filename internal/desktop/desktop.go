// Package desktop contém a janela nativa (Wails/WebView2) da versão desktop.
package desktop

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"edudata/internal/api"
	"edudata/internal/config"
	"edudata/internal/store"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App expõe ao frontend as operações nativas da janela.
type App struct {
	ctx context.Context
	cfg *config.Config
	st  *store.Store
}

func New(cfg *config.Config, st *store.Store) *App { return &App{cfg: cfg, st: st} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if a.cfg.Window.Maximized {
		runtime.WindowMaximise(ctx)
	}
}

func (a *App) shutdown(ctx context.Context) {
	w, h := runtime.WindowGetSize(ctx)
	x, y := runtime.WindowGetPosition(ctx)
	max := runtime.WindowIsMaximised(ctx)
	if w >= 900 && h >= 600 {
		a.cfg.Window.Width, a.cfg.Window.Height = w, h
	}
	a.cfg.Window.X, a.cfg.Window.Y, a.cfg.Window.Maximized = x, y, max
	_ = a.cfg.Save()
}

func (a *App) GetConfig() map[string]any {
	return map[string]any{"dataDir": a.cfg.DataDir, "window": a.cfg.Window, "server": a.cfg.Server}
}

func (a *App) PickDataFolder() (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Escolher pasta de dados"})
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", err
	}
	a.cfg.DataDir = dir
	_ = os.MkdirAll(dir, 0o755)
	a.st.Dir = dir
	_ = a.cfg.Save()
	return dir, nil
}

func (a *App) OpenDataFolder() error {
	dir := a.cfg.DataDir
	if dir == "" {
		return nil
	}
	_ = os.MkdirAll(dir, 0o755)
	runtime.BrowserOpenURL(a.ctx, "file:///"+filepath.ToSlash(dir))
	return nil
}

func (a *App) SetServer(url, chave, tabela string) (map[string]any, error) {
	if strings.TrimSpace(url) != "" {
		a.cfg.Server.URL = strings.TrimSpace(url)
	}
	if strings.TrimSpace(chave) != "" {
		a.cfg.Server.Chave = strings.TrimSpace(chave)
	}
	if strings.TrimSpace(tabela) != "" {
		a.cfg.Server.Tabela = strings.TrimSpace(tabela)
	}
	if err := a.cfg.Save(); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "server": a.cfg.Server}, nil
}

// ResolveAppDir localiza a pasta com o frontend (HTML/JS/CSS).
func ResolveAppDir() string {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	candidates := []string{filepath.Join(exeDir, "app")}
	// Procura a pasta "app" junto do executável e até 3 níveis acima
	// (ex.: goapp/build/bin/edudataw.exe -> goapp/app).
	dir := exeDir
	for i := 0; i < 3; i++ {
		dir = filepath.Dir(dir)
		candidates = append(candidates, filepath.Join(dir, "app"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "app"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	return "app"
}

type assetHandler struct {
	api    http.Handler
	static http.Handler
}

func (h *assetHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		h.api.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/data/") && api.ServeDadosEstaticos(w, r) {
		return
	}
	h.static.ServeHTTP(w, r)
}

// Run arranca a janela nativa. Só regressa quando a aplicação fecha.
func Run() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	_ = cfg.Save()

	st := store.New(cfg.DataDir)
	mux := http.NewServeMux()
	api.Register(mux, st, cfg)

	appDir := ResolveAppDir()
	api.SetFrontendDir(appDir)
	staticMux := http.NewServeMux()
	staticMux.Handle("/", http.FileServer(http.Dir(appDir)))
	handler := &assetHandler{api: mux, static: staticMux}

	app := New(&cfg, st)
	api.JanelaHook = func(a string) bool {
		if app.ctx == nil {
			return false
		}
		switch a {
		case "sair":
			runtime.Quit(app.ctx)
			return true
		case "ecra":
			if runtime.WindowIsFullscreen(app.ctx) {
				runtime.WindowUnfullscreen(app.ctx)
			} else {
				runtime.WindowFullscreen(app.ctx)
			}
			return true
		case "minimizar":
			runtime.WindowMinimise(app.ctx)
			return true
		case "maximizar":
			if runtime.WindowIsMaximised(app.ctx) {
				runtime.WindowUnmaximise(app.ctx)
			} else {
				runtime.WindowMaximise(app.ctx)
			}
			return true
		}
		return false
	}
	api.JanelaEstadoHook = func() map[string]any {
		if app.ctx == nil {
			return map[string]any{"maximizado": false, "ecra": false}
		}
		return map[string]any{
			"maximizado": runtime.WindowIsMaximised(app.ctx),
			"ecra":       runtime.WindowIsFullscreen(app.ctx),
		}
	}
	err = wails.Run(&options.App{
		Title:            "EduData Concept",
		Width:            cfg.Window.Width,
		Height:           cfg.Window.Height,
		MinWidth:         1000,
		MinHeight:        700,
		Frameless:        true,
		BackgroundColour: &options.RGBA{R: 245, G: 247, B: 250, A: 1},
		AssetServer:      &assetserver.Options{Handler: handler},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		Windows:          &windows.Options{Theme: windows.SystemDefault},
	})
	if err != nil {
		log.Fatal(err)
	}
}
