package http

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	staticIndexHTML = `<!doctype html><html><body>index</body></html>`
	staticHashedJS  = `console.log("hashed app");` + "// padding padding padding padding padding\n"
	staticCSS       = `body{color:red}` + "                                                                                                    "
	staticDocsIndex = `<html><body>docs index</body></html>`
	staticSecret    = "TOP SECRET VALUE"
)

func newTestStaticFS() fstest.MapFS {
	largeJS := staticHashedJS + strings.Repeat("// padding padding padding padding padding padding\n", 40)
	largeCSS := staticCSS + strings.Repeat(" ", 1500)
	return fstest.MapFS{
		"index.html":                 &fstest.MapFile{Data: []byte(staticIndexHTML)},
		"assets/app.3f2a9c1d.js":     &fstest.MapFile{Data: []byte(largeJS)},
		"style.css":                  &fstest.MapFile{Data: []byte(largeCSS)},
		"small.txt":                  &fstest.MapFile{Data: []byte("small")},
		"logo.png":                   &fstest.MapFile{Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 60))},
		"docs/index.html":            &fstest.MapFile{Data: []byte(staticDocsIndex)},
		"secret.txt":                 &fstest.MapFile{Data: []byte(staticSecret)},
		"assets/app.3f2a9c1d.js.map": &fstest.MapFile{Data: []byte(`{"version":3}`)},
	}
}

func sha256ETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func staticRequest(h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStatic_BasicFile(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	rec := staticRequest(h, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != staticIndexHTML {
		t.Fatalf("body = %q, want index html", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if got, want := rec.Header().Get("ETag"), sha256ETag([]byte(staticIndexHTML)); got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache for index.html", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("unexpected Content-Encoding %q", got)
	}
}

func TestStatic_HashedFileImmutableCache(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	rec := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want immutable", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", rec.Header().Get("Vary"))
	}
}

func TestStatic_NonHashedFileNoCache(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	rec := staticRequest(h, http.MethodGet, "/style.css", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestStatic_ETagAnd304(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})
	etag := sha256ETag([]byte(staticHashedJS + strings.Repeat("// padding padding padding padding padding padding\n", 40)))

	// Без If-None-Match -> 200 с ETag
	rec := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", nil)
	if got := rec.Header().Get("ETag"); got != etag {
		t.Fatalf("ETag = %q, want %q", got, etag)
	}

	// Точный If-None-Match -> 304 без тела
	rec304 := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", map[string]string{
		"If-None-Match": etag,
	})
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("304 body = %q, want empty", rec304.Body.String())
	}
	if rec304.Header().Get("ETag") != etag {
		t.Fatalf("304 ETag = %q", rec304.Header().Get("ETag"))
	}

	// Слабый ETag и список -> тоже 304
	recWeak := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", map[string]string{
		"If-None-Match": `"other", W/` + etag,
	})
	if recWeak.Code != http.StatusNotModified {
		t.Fatalf("weak/list status = %d, want 304", recWeak.Code)
	}

	// "*" -> 304
	recStar := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", map[string]string{
		"If-None-Match": "*",
	})
	if recStar.Code != http.StatusNotModified {
		t.Fatalf("wildcard status = %d, want 304", recStar.Code)
	}

	// Несовпадающий ETag -> 200
	recMiss := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", map[string]string{
		"If-None-Match": `"deadbeef"`,
	})
	if recMiss.Code != http.StatusOK {
		t.Fatalf("mismatch status = %d, want 200", recMiss.Code)
	}
	if recMiss.Body.Len() != len(staticHashedJS+strings.Repeat("// padding padding padding padding padding padding\n", 40)) {
		t.Fatalf("unexpected body length: %d", recMiss.Body.Len())
	}
}

func TestStatic_Gzip(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})
	full := staticHashedJS + strings.Repeat("// padding padding padding padding padding padding\n", 40)

	rec := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", map[string]string{
		"Accept-Encoding": "gzip, deflate, br",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", got)
	}
	if got := rec.Header().Get("Content-Length"); got != itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, want %d", got, rec.Body.Len())
	}

	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = zr.Close() }()
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if string(plain) != full {
		t.Fatalf("gunzipped body mismatch: len=%d want=%d", len(plain), len(full))
	}
}

func TestStatic_GzipQZeroAndSmallAndBinary(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	// gzip;q=0 -> без сжатия
	rec := staticRequest(h, http.MethodGet, "/style.css", map[string]string{
		"Accept-Encoding": "gzip;q=0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("q=0: Content-Encoding = %q, want empty", got)
	}

	// мелкий файл (< MinGzipSize) не сжимается
	small := staticRequest(h, http.MethodGet, "/small.txt", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if small.Code != http.StatusOK {
		t.Fatalf("small status = %d", small.Code)
	}
	if got := small.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("small: Content-Encoding = %q, want empty", got)
	}
	if small.Body.String() != "small" {
		t.Fatalf("small body = %q", small.Body.String())
	}

	// несжимаемый тип (image/png) не сжимается и без Vary
	png := staticRequest(h, http.MethodGet, "/logo.png", map[string]string{
		"Accept-Encoding": "gzip",
	})
	if png.Code != http.StatusOK {
		t.Fatalf("png status = %d", png.Code)
	}
	if got := png.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("png: Content-Encoding = %q, want empty", got)
	}
	if got := png.Header().Get("Vary"); got != "" {
		t.Fatalf("png: Vary = %q, want empty", got)
	}
	if got := png.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("png Content-Type = %q", got)
	}
}

func TestStatic_GzipDisabledAndCustomThreshold(t *testing.T) {
	fsys := newTestStaticFS()

	// MinGzipSize < 0 -> gzip выключен полностью
	hOff := Static(fsys, StaticOptions{MinGzipSize: -1})
	rec := staticRequest(hOff, http.MethodGet, "/style.css", map[string]string{"Accept-Encoding": "gzip"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("disabled gzip: Content-Encoding = %q", got)
	}
	if got := rec.Header().Get("Vary"); got != "" {
		t.Fatalf("disabled gzip: Vary = %q, want empty", got)
	}

	// Большой порог -> style.css (~1515 байт) не сжимается
	hHigh := Static(fsys, StaticOptions{MinGzipSize: 100000})
	rec2 := staticRequest(hHigh, http.MethodGet, "/style.css", map[string]string{"Accept-Encoding": "gzip"})
	if rec2.Code != http.StatusOK {
		t.Fatalf("status = %d", rec2.Code)
	}
	if got := rec2.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("high threshold: Content-Encoding = %q, want empty", got)
	}
}

func TestStatic_SPAFallback(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{Fallback: "index.html"})

	// Путь без расширения -> index.html
	rec := staticRequest(h, http.MethodGet, "/orders/42", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != staticIndexHTML {
		t.Fatalf("body = %q, want index html", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("fallback Cache-Control = %q, want no-cache", got)
	}

	// Путь с расширением -> 404, не fallback
	recExt := staticRequest(h, http.MethodGet, "/orders/missing.js", nil)
	if recExt.Code != http.StatusNotFound {
		t.Fatalf("extension path status = %d, want 404", recExt.Code)
	}

	// /api и /api/... -> 404, не fallback
	for _, p := range []string{"/api", "/api/v1/orders", "/api/v1/orders/"} {
		r := staticRequest(h, http.MethodGet, p, nil)
		if r.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", p, r.Code)
		}
	}

	// Существующий файл отдаётся как файл, а не fallback
	recFile := staticRequest(h, http.MethodGet, "/style.css", nil)
	if recFile.Code != http.StatusOK || recFile.Body.String() == staticIndexHTML {
		t.Fatalf("existing file: status=%d body=%q", recFile.Code, recFile.Body.String())
	}

	// Абсолютный путь без расширения (файла нет): отдаётся index, а не содержимое ФС.
	recAbs := staticRequest(h, http.MethodGet, "/etc/passwd", nil)
	if recAbs.Code != http.StatusOK || recAbs.Body.String() != staticIndexHTML {
		t.Fatalf("/etc/passwd: status=%d body=%q, want SPA fallback index", recAbs.Code, recAbs.Body.String())
	}

	// Fallback выключен (пусто) -> путь без расширения даёт 404
	hNoFB := Static(fsys, StaticOptions{})
	recNoFB := staticRequest(hNoFB, http.MethodGet, "/orders/42", nil)
	if recNoFB.Code != http.StatusNotFound {
		t.Fatalf("no fallback status = %d, want 404", recNoFB.Code)
	}
}

func TestStatic_SPAFallbackMissingFile(t *testing.T) {
	fsys := fstest.MapFS{
		"style.css": &fstest.MapFile{Data: []byte("body{}")},
	}
	h := Static(fsys, StaticOptions{Fallback: "index.html"})
	rec := staticRequest(h, http.MethodGet, "/orders/42", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 when fallback file missing", rec.Code)
	}
}

func TestStatic_DirectoryIndex(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	for _, p := range []string{"/docs", "/docs/"} {
		rec := staticRequest(h, http.MethodGet, p, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", p, rec.Code)
		}
		if rec.Body.String() != staticDocsIndex {
			t.Fatalf("%s: body = %q, want docs index", p, rec.Body.String())
		}
	}
}

func TestStatic_NotFound(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	rec := staticRequest(h, http.MethodGet, "/missing.txt", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		t.Fatalf("static 404 should be plain http.NotFound, got JSON-like body: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "404 page not found") {
		t.Fatalf("body = %q, want 404 page not found", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), staticSecret) {
		t.Fatal("secret leaked in 404 body")
	}
}

func TestStatic_NilFS(t *testing.T) {
	h := Static(nil, StaticOptions{})
	rec := staticRequest(h, http.MethodGet, "/", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestStatic_MethodNotAllowed(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := staticRequest(h, m, "/style.css", nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", m, rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
			t.Fatalf("%s: Allow = %q", m, got)
		}
	}
}

func TestStatic_HEAD(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})
	full := staticHashedJS + strings.Repeat("// padding padding padding padding padding padding\n", 40)

	rec := staticRequest(h, http.MethodHead, "/assets/app.3f2a9c1d.js", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD body = %q, want empty", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != itoa(len(full)) {
		t.Fatalf("Content-Length = %q, want %d", got, len(full))
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("HEAD response has no ETag")
	}
}

func TestStatic_HEADGzip(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{})

	rec := staticRequest(h, http.MethodHead, "/style.css", map[string]string{"Accept-Encoding": "gzip"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD body = %q, want empty", rec.Body.String())
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
	}
}

func TestStatic_PathTraversalRejected(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{Fallback: "index.html"})

	paths := []string{
		"/../secret.txt",
		"/assets/../../secret.txt",
		"/sub/../secret.txt",
		"/..\\secret.txt",
		"/a\x00b",
		"/%2e%2e/secret.txt",
		"/..",
	}
	for _, p := range paths {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = p
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%q: status = %d, want 404", p, rec.Code)
		}
		if strings.Contains(rec.Body.String(), staticSecret) {
			t.Errorf("%q: served secret content", p)
		}
	}
}

func TestStatic_CustomImmutableAndCacheControl(t *testing.T) {
	fsys := newTestStaticFS()
	h := Static(fsys, StaticOptions{
		Immutable: func(name string) bool {
			return strings.HasSuffix(name, ".css")
		},
		ImmutableCacheControl: "public, max-age=60",
		NoCacheControl:        "private, no-store",
	})

	// style.css теперь immutable
	rec := staticRequest(h, http.MethodGet, "/style.css", nil)
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60" {
		t.Fatalf("style.css Cache-Control = %q", got)
	}
	// hashed js больше не immutable (пользовательский Immutable вернул false)
	rec2 := staticRequest(h, http.MethodGet, "/assets/app.3f2a9c1d.js", nil)
	if got := rec2.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("app.js Cache-Control = %q", got)
	}
}

func TestHasHashInName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"app.3f2a9c1d.js", true},
		{"app.3f2a9c1d1.js", true},
		{"index-a1b2c3d4.css", true},
		{"logo_deadbeef.png", true},
		{"deadbeef", true},
		{"index.html", false},
		{"app.js", false},
		{"style.css", false},
		{"app.xyz12345.js", false}, // не hex
		{"app.1234567.js", false},  // 7 hex < 8
		{"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789.svg", true},   // 64 hex
		{"abcdef0123456789abcdef0123456789abcdef0123456789abcdef01234567890.svg", false}, // 65 hex
	}
	for _, tt := range tests {
		if got := hasHashInName(tt.name); got != tt.want {
			t.Errorf("hasHashInName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestCleanStaticPath(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"/", "index.html", true},
		{"", "index.html", true},
		{"/index.html", "index.html", true},
		{"/assets/app.js", "assets/app.js", true},
		{"/assets/app.js/", "assets/app.js", true},
		{"/../secret", "", false},
		{"/a/../b", "", false},
		{"/..\\secret", "", false},
		{"/a\x00b", "", false},
		{"/a//b", "a/b", true},
	}
	for _, tt := range tests {
		got, ok := cleanStaticPath(tt.in)
		if ok != tt.wantOK || (ok && got != tt.want) {
			t.Errorf("cleanStaticPath(%q) = (%q, %v), want (%q, %v)", tt.in, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	tests := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"gzip, deflate, br", true},
		{"br, gzip;q=0.8", true},
		{"gzip;q=0", false},
		{"gzip; q=0.0", false},
		{"deflate", false},
		{"*", true},
		{"*;q=0", false},
		{"br, *;q=0.5", true},
		{"GZIP", true},
	}
	for _, tt := range tests {
		if got := acceptsGzip(tt.header); got != tt.want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", tt.header, got, tt.want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
