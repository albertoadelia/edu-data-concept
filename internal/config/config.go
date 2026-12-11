package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type WindowConfig struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Maximized bool `json:"maximized"`
}

type ServerConfig struct {
	URL    string `json:"url"`
	Chave  string `json:"chave"`
	Tabela string `json:"tabela"`
}

type Config struct {
	DataDir string       `json:"dataDir"`
	// Mode: "desktop" (janela Wails/binário local) ou "web" (servidor servido no
	// navegador). No modo web cada gravação tem de ser confirmada no Google Drive.
	Mode        string       `json:"mode"`
	DriveFolder string       `json:"driveFolder"`
	Window      WindowConfig `json:"window"`
	Server      ServerConfig `json:"server"`
}

func DefaultServer() ServerConfig {
	return ServerConfig{
		URL:    "https://dvwttxtugxvvwtmablhc.supabase.co",
		Chave:  "sb_publishable_J1RkZ-iN1llte8P3z1WlHA_Q4z-yJ6R",
		Tabela: "educstat_docs",
	}
}

func DefaultDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	candidates := []string{
		filepath.Join(home, "Documents", "EduData Concept", "Dados"),
		filepath.Join(home, "Documentos", "EduData Concept", "Dados"),
		filepath.Join(home, "Documents", "EduStat Tete", "Dados"),
		filepath.Join(home, "Documentos", "EduStat Tete", "Dados"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c, nil
		}
	}
	base := filepath.Join(home, "Documents")
	if _, err := os.Stat(filepath.Join(home, "Documentos")); err == nil {
		base = filepath.Join(home, "Documentos")
	}
	return filepath.Join(base, "EduData Concept", "Dados"), nil
}

func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "EduDataConcept", "config.json"), nil
}

// Load lê a configuração e permite trocar a pasta de dados pela variável de
// ambiente EDUDATA_DATA (útil para testes e para uma segunda instalação).
func Load() (Config, error) {
	cfg, err := load()
	if err != nil {
		return cfg, err
	}
	if d := strings.TrimSpace(os.Getenv("EDUDATA_DATA")); d != "" {
		cfg.DataDir = d
	}
	if m := strings.TrimSpace(os.Getenv("EDUDATA_MODE")); m != "" {
		cfg.Mode = normalizeMode(m)
	}
	if d := strings.TrimSpace(os.Getenv("EDUDATA_DRIVE_FOLDER")); d != "" {
		cfg.DriveFolder = d
	}
	return cfg, nil
}

func normalizeMode(m string) string {
	if strings.EqualFold(strings.TrimSpace(m), "web") {
		return "web"
	}
	return "desktop"
}

func load() (Config, error) {
	var cfg Config
	cfg.Window = WindowConfig{Width: 1360, Height: 860}
	cfg.Server = DefaultServer()
	cfg.Mode = "desktop"
	p, err := ConfigPath()
	if err != nil {
		return cfg, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		dd, derr := DefaultDataDir()
		if derr != nil {
			return cfg, derr
		}
		cfg.DataDir = dd
		return cfg, nil
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		dd, derr := DefaultDataDir()
		if derr != nil {
			return cfg, derr
		}
		cfg.DataDir = dd
		cfg.Server = DefaultServer()
		return cfg, nil
	}
	if cfg.DataDir == "" {
		dd, derr := DefaultDataDir()
		if derr != nil {
			return cfg, derr
		}
		cfg.DataDir = dd
	}
	if cfg.Window.Width < 900 {
		cfg.Window.Width = 1360
	}
	if cfg.Window.Height < 600 {
		cfg.Window.Height = 860
	}
	cfg.Mode = normalizeMode(cfg.Mode)
	// fill server defaults when missing
	def := DefaultServer()
	if cfg.Server.URL == "" {
		cfg.Server.URL = def.URL
	}
	if cfg.Server.Chave == "" {
		cfg.Server.Chave = def.Chave
	}
	if cfg.Server.Tabela == "" {
		cfg.Server.Tabela = def.Tabela
	}
	return cfg, nil
}

func (c Config) Save() error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}
