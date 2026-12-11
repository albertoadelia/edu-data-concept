package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) nodeExe() string {
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	return "node"
}

func (s *Server) goappDir() string {
	candidates := []string{"."}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd)
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "tools", "helper.js")); err == nil {
			abs, _ := filepath.Abs(c)
			return abs
		}
		if _, err := os.Stat(filepath.Join(c, "app")); err == nil {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	return "."
}

func (s *Server) runNode(op string, payload any) ([]byte, error) {
	root := s.goappDir()
	in := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_in_%d.json", time.Now().UnixNano()))
	out := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_out_%d.bin", time.Now().UnixNano()))
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(in, b, 0o644); err != nil {
		return nil, err
	}
	defer os.Remove(in)
	defer os.Remove(out)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.nodeExe(), filepath.Join(root, "tools", "helper.js"), op, in, out)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stdout = &stderr
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return os.ReadFile(out)
}

func (s *Server) handleRelDocx(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Doc  any    `json:"doc"`
		Nome string `json:"nome"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	out, err := s.runNode("docx", map[string]any{"doc": req.Doc})
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	name := sanitizeName(req.Nome)
	if name == "" {
		name = "relatorio.docx"
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", name))
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleXlsxGraficos(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Buf      string `json:"buf"`
		Graficos any    `json:"graficos"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Buf)
	if err != nil {
		writeJSON(w, 400, map[string]any{"erro": "base64 inválido"})
		return
	}
	in := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_xlsx_%d.xlsx", time.Now().UnixNano()))
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	defer os.Remove(in)
	out, err := s.runNode("xlsxgraficos", map[string]any{"input": in, "graficos": req.Graficos})
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"buf": base64.StdEncoding.EncodeToString(out)})
}

func (s *Server) handleGeoShpUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(320 << 20); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "ficheiro inválido"})
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 400, map[string]any{"erro": "ficheiro em falta"})
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 300<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"erro": "falha ao ler"})
		return
	}
	name := strings.ToLower(hdr.Filename)
	payload := map[string]any{"nome": hdr.Filename}
	if strings.HasSuffix(name, ".zip") {
		payload["zipB64"] = base64.StdEncoding.EncodeToString(b)
	} else {
		payload["shpB64"] = base64.StdEncoding.EncodeToString(b)
	}
	out, err := s.runNode("geo", payload)
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func toB64Any(v any) string {
	switch x := v.(type) {
	case string:
		// may be base64 or plain
		return x
	case []any:
		buf := make([]byte, len(x))
		for i, n := range x {
			if fv, ok := n.(float64); ok {
				buf[i] = byte(int(fv))
			}
		}
		return base64.StdEncoding.EncodeToString(buf)
	case map[string]any:
		if d, ok := x["data"].([]any); ok {
			return toB64Any(d)
		}
		// numeric-keyed object
		if len(x) > 0 {
			// try 0..n-1
			keys := make([]int, 0, len(x))
			okNum := true
			for k := range x {
				var n int
				_, err := fmt.Sscanf(k, "%d", &n)
				if err != nil { okNum = false; break }
				keys = append(keys, n)
			}
			if okNum {
				// simple max
				max := -1
				for _, k := range keys { if k > max { max = k } }
				buf := make([]byte, max+1)
				for k, val := range x {
					var n int; _, _ = fmt.Sscanf(k, "%d", &n)
					if fv, ok := val.(float64); ok { buf[n] = byte(int(fv)) }
				}
				return base64.StdEncoding.EncodeToString(buf)
			}
		}
	}
	return ""
}

func (s *Server) handleGeoShpBytes(w http.ResponseWriter, r *http.Request) {
	var a map[string]any
	if err := readJSON(r, &a); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	payload := map[string]any{"nome": a["nome"]}
	if v, ok := a["zip"]; ok && v != nil {
		payload["zipB64"] = toB64Any(v)
	}
	if v, ok := a["shp"]; ok && v != nil {
		payload["shpB64"] = toB64Any(v)
	}
	if v, ok := a["dbf"]; ok && v != nil {
		payload["dbfB64"] = toB64Any(v)
	}
	if v, ok := a["prj"]; ok && v != nil {
		if sv, ok2 := v.(string); ok2 {
			payload["prj"] = sv
		}
	}
	if v, ok := a["cpg"]; ok && v != nil {
		if sv, ok2 := v.(string); ok2 {
			payload["cpg"] = sv
		}
	}
	out, err := s.runNode("geo", payload)
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleMdbConvertUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(320 << 20); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "ficheiro inválido"})
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 400, map[string]any{"erro": "ficheiro em falta"})
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 300<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"erro": "falha ao ler"})
		return
	}
	opts := map[string]any{}
	if osval := r.FormValue("opts"); osval != "" {
		_ = json.Unmarshal([]byte(osval), &opts)
	}
	in := filepath.Join(os.TempDir(), "edudata_"+sanitizeName(hdr.Filename))
	_ = os.WriteFile(in, b, 0o644)
	defer os.Remove(in)
	out, err := s.runNode("mdb-convert", map[string]any{"input": in, "opts": opts})
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleAccessCsv(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Fichas []any `json:"fichas"`
		Alfa   []any `json:"alfa"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	outDir := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_csv_%d", time.Now().UnixNano()))
	out, err := s.runNode("access-csv", map[string]any{"fichas": req.Fichas, "alfa": req.Alfa, "outDir": outDir})
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	var res map[string]any
	if json.Unmarshal(out, &res) == nil {
		zipPath := outDir + ".zip"
		_ = zipDir(outDir, zipPath)
		if b, err := os.ReadFile(zipPath); err == nil {
			res["zipB64"] = base64.StdEncoding.EncodeToString(b)
			res["zipNome"] = "educstat_csv.zip"
		}
		writeJSON(w, 200, res)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func zipDir(dir, dest string) error {
	zf, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer zf.Close()
	zw := zip.NewWriter(zf)
	defer zw.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		w, err := zw.Create(e.Name())
		if err != nil {
			continue
		}
		_, _ = w.Write(b)
	}
	return nil
}
