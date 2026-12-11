package api

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"

	"edudata/internal/edupkg"
)

func (s *Server) handleDadosImportarUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nome  string `json:"nome"`
		Dados string `json:"dados"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}
	b, err := base64.StdEncoding.DecodeString(req.Dados)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "dados inválidos"})
		return
	}

	// pacote de dados de base (.edudata/.educdados): gzip com cabeçalho EDUCDADOS1
	if s.tryInstalarPacote(w, b) {
		return
	}

	// try plain JSON backup {"educstat": {...}}
	var maybe map[string]any
	if err := json.Unmarshal(b, &maybe); err == nil {
		if cols, ok := maybe["educstat"].(map[string]any); ok {
			for k, v := range cols {
				if vm, ok := v.(map[string]any); ok {
					_ = s.Store.Save(k, vm)
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true, "mensagem": "Cópia importada."})
			return
		}
	}

	// try EDUCPKG1 (gzip JSON) used by desktop package export
	if len(b) > 8 && string(b[:8]) == "EDUCPKG1" {
		zr, err := gzip.NewReader(bytes.NewReader(b[8:]))
		if err == nil {
			defer zr.Close()
			gb, err2 := io.ReadAll(io.LimitReader(zr, 200<<20))
			if err2 == nil {
				var pkg map[string]any
				if json.Unmarshal(gb, &pkg) == nil {
					if dados, ok := pkg["dados"].(map[string]any); ok {
						for k, v := range dados {
							if vm, ok := v.(map[string]any); ok {
								_ = s.Store.Save(k, vm)
							}
						}
						writeJSON(w, 200, map[string]any{"ok": true, "mensagem": "Pacote importado."})
						return
					}
					imported := 0
					for _, k := range []string{"fichas", "resumo", "escolas", "alfa", "centros", "utilizadores", "config", "registo", "mensagens", "populacao", "conflitos"} {
						if vm, ok := pkg[k].(map[string]any); ok {
							_ = s.Store.Save(k, vm)
							imported++
						}
					}
					if imported > 0 {
						writeJSON(w, 200, map[string]any{"ok": true, "mensagem": "Pacote importado."})
						return
					}
				}
			}
		}
	}

	// try EDUCSYNC sealed package
	if v, err := edupkg.Open(b, s.chaveOrgBytes()); err == nil {
		if vm, ok := v.(map[string]any); ok {
			if dados, ok := vm["dados"].(map[string]any); ok {
				for k, val := range dados {
					if m, ok := val.(map[string]any); ok {
						_ = s.Store.Save(k, m)
					}
				}
				writeJSON(w, 200, map[string]any{"ok": true, "mensagem": "Pacote importado."})
				return
			}
			imported := 0
			for _, k := range []string{"fichas", "resumo", "escolas", "alfa", "centros", "utilizadores", "config", "registo", "mensagens", "populacao", "conflitos"} {
				if m, ok := vm[k].(map[string]any); ok {
					_ = s.Store.Save(k, m)
					imported++
				}
			}
			if imported > 0 {
				writeJSON(w, 200, map[string]any{"ok": true, "mensagem": "Pacote importado."})
				return
			}
		}
	}
	writeJSON(w, 200, map[string]any{"ok": false, "erro": "Formato não suportado no modo Go para este ficheiro. Para pacotes binários específicos do desktop, copie a pasta de dados ou use a versão desktop."})
}
