package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigracaoPartidaNaoRepete(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)

	// ficheiro único antigo (versão antes das colecções por ano)
	writeFile(t, filepath.Join(dir, "fichas.json"), map[string]any{
		"2024_0101": map[string]any{"id": "2024_0101", "n": 1},
		"2024_0102": map[string]any{"id": "2024_0102", "n": 2},
	})

	primeira, err := st.Load("fichas")
	if err != nil {
		t.Fatal(err)
	}
	if primeira["__migrar"] != true {
		t.Fatalf("esperava __migrar na primeira leitura, obtive %v", primeira["__migrar"])
	}

	// o que o frontend faz: grava as partes e marca a migração como concluída
	parte := map[string]any{}
	for k, v := range primeira {
		if k == "__migrar" {
			continue
		}
		parte[k] = v
	}
	if err := st.SavePart("fichas", "2024", parte); err != nil {
		t.Fatal(err)
	}
	if err := st.FimMigracao("fichas"); err != nil {
		t.Fatal(err)
	}

	// o .anterior do ficheiro antigo não pode voltar a ser lido
	segunda, err := st.Load("fichas")
	if err != nil {
		t.Fatal(err)
	}
	if segunda["__migrar"] == true {
		t.Fatal("a migração voltou a ser pedida depois de concluída")
	}
	if len(segunda) != 2 {
		t.Fatalf("esperava 2 fichas, obtive %d", len(segunda))
	}
}

func TestSavePartidaDistribuiPorAnoERemoveApagados(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)

	if err := st.Save("fichas", map[string]any{
		"2024_0101": map[string]any{"id": "2024_0101"},
		"2024_0102": map[string]any{"id": "2024_0102"},
		"2025_0201": map[string]any{"id": "2025_0201"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fichas", "2024.json")); err != nil {
		t.Fatalf("esperava a parte 2024: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fichas", "2025.json")); err != nil {
		t.Fatalf("esperava a parte 2025: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fichas.json")); err == nil {
		t.Fatal("o ficheiro único não devia ser criado para colecções partidas")
	}

	// apagar as fichas de 2025 tem de remover a parte respectiva
	if err := st.Save("fichas", map[string]any{
		"2024_0101": map[string]any{"id": "2024_0101"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fichas", "2025.json")); err == nil {
		t.Fatal("a parte 2025 devia ter sido apagada")
	}
	lido, err := st.Load("fichas")
	if err != nil {
		t.Fatal(err)
	}
	if len(lido) != 1 {
		t.Fatalf("esperava 1 ficha, obtive %d", len(lido))
	}
}

func TestSavePartidaDepoisDaMigracao(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	writeFile(t, filepath.Join(dir, "alfa.json"), map[string]any{"2023_x": map[string]any{"id": "2023_x"}})
	if _, err := st.Load("alfa"); err != nil {
		t.Fatal(err)
	}
	if err := st.FimMigracao("alfa"); err != nil {
		t.Fatal(err)
	}
	// uma gravação completa volta a escrever só as partes e limpa o legado
	if err := st.Save("alfa", map[string]any{
		"2023_y": map[string]any{"id": "2023_y"},
	}); err != nil {
		t.Fatal(err)
	}
	lido, err := st.Load("alfa")
	if err != nil {
		t.Fatal(err)
	}
	if _, existe := lido["2023_x"]; existe {
		t.Fatal("o registo antigo não devia reaparecer")
	}
	if _, existe := lido["2023_y"]; !existe {
		t.Fatal("esperava o registo novo")
	}
	if lido["__migrar"] == true {
		t.Fatal("não devia pedir migração outra vez")
	}
	for _, nome := range []string{"alfa.json", "alfa.json.anterior", "alfa.json.migrado"} {
		if _, err := os.Stat(filepath.Join(dir, nome)); err == nil {
			t.Fatalf("o ficheiro legado %s devia ter sido removido", nome)
		}
	}
}
