package edupkg

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
)

var (
	Magic2 = []byte("EDUCSYNC2")
	Magic3 = []byte("EDUCSYNC3")
	// Legacy key embedded in the original Electron app (CHAVE_ORG). Used only for old EDUCSYNC2 packages.
	legacyOrgSecret = "EducStat-Tete:f9c632397baa3b286a4e056f2e8bc11ed10cba028e6b53f93f159c41c64cb882"
)

func LegacyKey() []byte { s := sha256.Sum256([]byte(legacyOrgSecret)); return s[:] }

func KeyFromPassphrase(pass string) []byte {
	s := sha256.Sum256([]byte("EducStat-Tete-org:" + pass))
	return s[:]
}

func Seal(obj any, key []byte) ([]byte, error) {
	plain, err := json.Marshal(obj)
	if err != nil { return nil, err }
	gz, err := gzipBytes(plain)
	if err != nil { return nil, err }
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil { return nil, err }
	block, err := aes.NewCipher(key)
	if err != nil { return nil, err }
	gcm, err := cipher.NewGCM(block)
	if err != nil { return nil, err }
	enc := gcm.Seal(nil, iv, gz, nil)
	// enc = ciphertext || tag (Go appends tag at end, same as Node's cipher.getAuthTag() separate; we must match layout [magic][iv][tag][ciphertext])
	tag := enc[len(enc)-16:]
	ct := enc[:len(enc)-16]
	out := make([]byte, 0, len(Magic3)+12+16+len(ct))
	out = append(out, Magic3...)
	out = append(out, iv...)
	out = append(out, tag...)
	out = append(out, ct...)
	return out, nil
}

func SealLegacy(obj any) ([]byte, error) {
	key := LegacyKey()
	plain, err := json.Marshal(obj)
	if err != nil { return nil, err }
	gz, err := gzipBytes(plain)
	if err != nil { return nil, err }
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil { return nil, err }
	block, err := aes.NewCipher(key)
	if err != nil { return nil, err }
	gcm, err := cipher.NewGCM(block)
	if err != nil { return nil, err }
	enc := gcm.Seal(nil, iv, gz, nil)
	tag := enc[len(enc)-16:]
	ct := enc[:len(enc)-16]
	out := make([]byte, 0, len(Magic2)+12+16+len(ct))
	out = append(out, Magic2...)
	out = append(out, iv...)
	out = append(out, tag...)
	out = append(out, ct...)
	return out, nil
}

func Open(buf []byte, key []byte) (any, error) {
	if len(buf) < 9+12+16 { return nil, errors.New("pacote inválido") }
	magic := string(buf[:9])
	switch magic {
	case string(Magic3):
		if len(key) == 0 { return nil, errors.New("falta a chave de cifra da organização neste computador") }
		return openWith(buf, key, Magic3)
	case string(Magic2):
		// legacy; if org key provided but package is legacy, original errors. Keep compatible: prefer legacy key.
		return openWith(buf, LegacyKey(), Magic2)
	default:
		return nil, errors.New("não é um pacote do EduData Concept")
	}
}

func openWith(buf []byte, key []byte, magic []byte) (any, error) {
	if !bytes.Equal(buf[:len(magic)], magic) { return nil, errors.New("formato desconhecido") }
	iv := buf[9:21]
	tag := buf[21:37]
	ct := buf[37:]
	block, err := aes.NewCipher(key)
	if err != nil { return nil, err }
	gcm, err := cipher.NewGCM(block)
	if err != nil { return nil, err }
	// Go expects ciphertext||tag
	enc := append(append([]byte{}, ct...), tag...)
	gz, err := gcm.Open(nil, iv, enc, nil)
	if err != nil { return nil, err }
	plain, err := gunzipBytes(gz)
	if err != nil { return nil, err }
	var v any
	if err := json.Unmarshal(plain, &v); err != nil { return nil, err }
	return v, nil
}

func EncodeLine(obj any, key []byte, raw bool) (string, error) {
	if raw || len(key) == 0 {
		b, err := json.Marshal(obj)
		if err != nil { return "", err }
		gz, err := gzipBytes(b)
		if err != nil { return "", err }
		return "raw1:" + base64.StdEncoding.EncodeToString(gz), nil
	}
	b, err := Seal(obj, key)
	if err != nil { return "", err }
	return base64.StdEncoding.EncodeToString(b), nil
}

func DecodeLine(s string, key []byte) (any, error) {
	if stringsHasPrefix(s, "raw1:") {
		raw, err := base64.StdEncoding.DecodeString(s[5:])
		if err != nil { return nil, err }
		plain, err := gunzipBytes(raw)
		if err != nil { return nil, err }
		var v any
		if err := json.Unmarshal(plain, &v); err != nil { return nil, err }
		return v, nil
	}
	if stringsHasPrefix(s, "{") {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil { return nil, err }
		return v, nil
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil { return nil, err }
	return Open(raw, key)
}

func stringsHasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil { _ = zw.Close(); return nil, err }
	if err := zw.Close(); err != nil { return nil, err }
	return buf.Bytes(), nil
}

func gunzipBytes(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil { return nil, err }
	defer zr.Close()
	return io.ReadAll(zr)
}
