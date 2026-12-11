package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"edudata/internal/version"
)

var Collections = map[string]bool{
	"fichas": true, "resumo": true, "escolas": true, "alfa": true, "centros": true,
	"utilizadores": true, "config": true, "registo": true, "mensagens": true,
	"populacao": true, "conflitos": true, "seguranca": true, "diagnostico": true,
}

var Partidas = map[string]bool{"fichas": true, "alfa": true, "resumo": true}
var PreSessao = map[string]bool{"utilizadores": true, "config": true, "mensagens": true}

var parteRe = regexp.MustCompile(`^[\w-]{1,20}$`)

type Store struct {
	Dir string
	mu  sync.Mutex
}

func New(dir string) *Store {
	_ = os.MkdirAll(dir, 0o755)
	return &Store{Dir: dir}
}

func (s *Store) colFile(c string) string { return filepath.Join(s.Dir, c+".json") }

func (s *Store) Load(c string) (map[string]any, error) {
	if !Collections[c] {
		return nil, fmt.Errorf("colecção inválida")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]any{}
	// depois da migração, o ficheiro antigo (e o seu .anterior) já não podem voltar a
	// ser lidos: senão os dados apagados reaparecem e a migração corre a cada arranque.
	migrado := false
	if _, err := os.Stat(s.colFile(c) + ".migrado"); err == nil {
		migrado = true
	}
	if !migrado && !Partidas[c] {
		if m, err := readJSONMap(s.colFile(c)); err == nil {
			out = m
		}
	}
	// para colecções partidas, o ficheiro antigo só é lido enquanto não estiver migrado
	antigo := false
	if Partidas[c] && !migrado {
		if m, err := readJSONMap(s.colFile(c)); err == nil {
			out = m
		}
		antigo = len(out) > 0 && !hasAnyKeyPrefixed(out, "__")
	}
	if Partidas[c] {
		dir := filepath.Join(s.Dir, c)
		entries, _ := os.ReadDir(dir)
		seen := map[string]bool{}
		for _, e := range entries {
			name := e.Name()
			if !strings.Contains(name, ".json") {
				continue
			}
			base := name
			base = strings.TrimSuffix(base, ".anterior")
			base = strings.TrimSuffix(base, ".tmp")
			base = strings.TrimSuffix(base, ".json")
			if base == "" || seen[base] {
				continue
			}
			seen[base] = true
			m, err := readJSONMap(filepath.Join(dir, base+".json"))
			if err == nil {
				for k, v := range m {
					out[k] = v
				}
			}
		}
	}
	if antigo {
		out["__migrar"] = true
	}
	return out, nil
}

func hasAnyKeyPrefixed(m map[string]any, p string) bool {
	for k := range m {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

func (s *Store) Save(c string, obj map[string]any) error {
	if !Collections[c] {
		return fmt.Errorf("colecção inválida")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	if !Partidas[c] {
		return writeJSONAtomic(s.colFile(c), obj)
	}
	// colecções partidas por ano: gravar o mapa inteiro escreve uma parte por prefixo,
	// tal como o frontend faz com db:savePart (evita voltar a criar o ficheiro antigo).
	dir := filepath.Join(s.Dir, c)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	grupos := map[string]map[string]any{}
	for id, v := range obj {
		p := parteDe(id)
		if grupos[p] == nil {
			grupos[p] = map[string]any{}
		}
		grupos[p][id] = v
	}
	existentes := map[string]bool{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !strings.Contains(name, ".json") {
				continue
			}
			base := name
			base = strings.TrimSuffix(base, ".anterior")
			base = strings.TrimSuffix(base, ".tmp")
			base = strings.TrimSuffix(base, ".json")
			if base != "" {
				existentes[base] = true
			}
		}
	}
	for p, m := range grupos {
		if err := writeJSONAtomic(filepath.Join(dir, p+".json"), m); err != nil {
			return err
		}
		delete(existentes, p)
	}
	for p := range existentes {
		f := filepath.Join(dir, p+".json")
		for _, x := range []string{f, f + ".anterior", f + ".tmp"} {
			_ = os.Remove(x)
		}
	}
	// o ficheiro único antigo deixa de fazer sentido depois de dividir
	for _, x := range []string{s.colFile(c), s.colFile(c) + ".anterior", s.colFile(c) + ".tmp", s.colFile(c) + ".migrado"} {
		_ = os.Remove(x)
	}
	return nil
}

// parteDe reproduz a divisão por ano usada pelo frontend:
// o id antes do primeiro "_", sem caracteres inválidos (vazio -> "outros").
func parteDe(id string) string {
	p := id
	if i := strings.IndexByte(p, '_'); i >= 0 {
		p = p[:i]
	}
	p = partsanitize(p)
	if p == "" {
		p = "outros"
	}
	if len(p) > 20 {
		p = p[:20]
	}
	return p
}

func partsanitize(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Store) SavePart(c, parte string, obj map[string]any) error {
	if !Collections[c] || !Partidas[c] {
		return fmt.Errorf("colecção inválida")
	}
	if !parteRe.MatchString(parte) {
		return fmt.Errorf("parte inválida")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.Dir, c)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f := filepath.Join(dir, parte+".json")
	if len(obj) == 0 {
		for _, x := range []string{f, f + ".anterior", f + ".tmp"} {
			_ = os.Remove(x)
		}
		return nil
	}
	return writeJSONAtomic(f, obj)
}

func (s *Store) FimMigracao(c string) error {
	if !Collections[c] {
		return fmt.Errorf("colecção inválida")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.colFile(c)
	if _, err := os.Stat(f); err == nil {
		_ = os.Rename(f, f+".migrado")
	}
	return nil
}

func (s *Store) Info() map[string]any {
	return map[string]any{
		"pasta":  s.Dir,
		"versao": version.Number,
		"so":     runtime.GOOS,
	}
}

func (s *Store) ListBackups() []map[string]any {
	dir := filepath.Join(s.Dir, "Copias")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []map[string]any{}
	}
	type item struct {
		name string
		mod  time.Time
		size int64
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasPrefix(n, "EducStat_copia_") || !strings.HasSuffix(n, ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{name: n, mod: info.ModTime(), size: info.Size()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.After(items[j].mod) })
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{"nome": it.name, "data": it.mod.Format(time.RFC3339), "tam": it.size})
	}
	return out
}

func (s *Store) ReadBackup(name string) (map[string]any, error) {
	if !regexp.MustCompile(`^EducStat_copia_[\d-]+\.json$`).MatchString(name) {
		return nil, fmt.Errorf("nome inválido")
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "Copias", name))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) SaveBackup(texto string) (string, error) {
	if len(texto) > 120*1024*1024 {
		return "", fmt.Errorf("cópia demasiado grande")
	}
	dir := filepath.Join(s.Dir, "Copias")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("EducStat_copia_%s.json", time.Now().Format("2006-01-02_150405"))
	f := filepath.Join(dir, name)
	if err := os.WriteFile(f, []byte(texto), 0o644); err != nil {
		return "", err
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "EducStat_copia_") && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 30 {
		for _, n := range names[:len(names)-30] {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
	return f, nil
}

func readJSONMap(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			b, err = os.ReadFile(path + ".anterior")
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	if len(b) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		b2, err2 := os.ReadFile(path + ".anterior")
		if err2 != nil {
			return nil, err
		}
		if err := json.Unmarshal(b2, &m); err != nil {
			return nil, err
		}
		return m, nil
	}
	return m, nil
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		_ = os.Remove(path + ".anterior")
		_ = copyFile(path, path+".anterior")
		_ = os.Remove(path)
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	_ = os.WriteFile(path+".sha256", []byte(hex.EncodeToString(sum[:])), 0o644)
	return nil
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func RandomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
