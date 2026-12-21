package http

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// StaticOptions настраивает Static-хендлер.
//
// Поведение по умолчанию:
//   - ETag — SHA-256 содержимого файла в кавычках: "<hex>"; If-None-Match -> 304;
//   - Cache-Control: для файлов с хэшем в имени (сегмент из 8..64 hex-символов,
//     например app.3f2a9c1d.js) — "public, max-age=31536000, immutable";
//     для остальных (включая index.html) — "no-cache" (ревалидация по ETag);
//   - gzip при Accept-Encoding: gzip для сжимаемых типов размером >= 1024 байт;
//     сжатие кэшируется в памяти по хэшу (ETag); Vary: Accept-Encoding;
//   - SPA-fallback на Fallback (обычно "index.html") для путей без расширения,
//     кроме /api и /api/...; Fallback == "" выключает fallback;
//   - только GET и HEAD (остальные -> 405 с Allow: GET, HEAD);
//   - 404 отдаётся обычным http.NotFound (не JSON); path traversal отклоняется.
type StaticOptions struct {
	// Fallback — файл SPA-fallback, например "index.html". Пусто — выключен.
	Fallback string
	// Immutable определяет, считать ли файл неизменяемым (immutable-кэш).
	// nil — встроенная эвристика hasHashInName (хэш в имени файла).
	Immutable func(name string) bool
	// ImmutableCacheControl — по умолчанию "public, max-age=31536000, immutable".
	ImmutableCacheControl string
	// NoCacheControl — по умолчанию "no-cache".
	NoCacheControl string
	// MinGzipSize — минимальный размер файла для gzip, байт.
	// 0 — дефолт 1024; отрицательное значение отключает gzip.
	MinGzipSize int
}

const (
	defaultImmutableCacheControl = "public, max-age=31536000, immutable"
	defaultNoCacheControl        = "no-cache"
	defaultMinGzipSize           = 1024
)

// staticContentTypes — детерминированные Content-Type для типовых веб-файлов,
// чтобы результат не зависел от /etc/mime.types конкретного окружения.
var staticContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".txt":   "text/plain; charset=utf-8",
	".xml":   "application/xml",
	".svg":   "image/svg+xml",
	".wasm":  "application/wasm",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".mp4":   "video/mp4",
	".webm":  "video/webm",
	".mp3":   "audio/mpeg",
	".ogg":   "audio/ogg",
	".pdf":   "application/pdf",
}

// staticEntry — закэшированное содержимое файла.
type staticEntry struct {
	data         []byte
	etag         string
	contentType  string
	compressible bool
}

// staticHandler реализует Static.
type staticHandler struct {
	fsys fs.FS
	opts StaticOptions

	mu      sync.Mutex
	entries map[string]*staticEntry
	gzCache map[string][]byte // сжатое тело по хэшу (ETag)
}

// Static возвращает http.Handler для раздачи статики из fs.FS (embed.FS,
// fs.Sub, fstest.MapFS и т.п.). Подробности — в StaticOptions.
func Static(fsys fs.FS, opts StaticOptions) http.Handler {
	if opts.ImmutableCacheControl == "" {
		opts.ImmutableCacheControl = defaultImmutableCacheControl
	}
	if opts.NoCacheControl == "" {
		opts.NoCacheControl = defaultNoCacheControl
	}
	return &staticHandler{
		fsys:    fsys,
		opts:    opts,
		entries: make(map[string]*staticEntry),
		gzCache: make(map[string][]byte),
	}
}

func (h *staticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.fsys == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	urlPath := ""
	if r.URL != nil {
		urlPath = r.URL.Path
	}
	name, ok := cleanStaticPath(urlPath)
	if !ok {
		http.NotFound(w, r)
		return
	}

	servedName, found := h.lookup(name)
	if !found && h.shouldFallback(urlPath, name) {
		if fb, fbOK := cleanStaticPath("/" + h.opts.Fallback); fbOK {
			if fbName, exists := h.lookup(fb); exists {
				servedName, found = fbName, true
			}
		}
	}
	if !found {
		http.NotFound(w, r)
		return
	}

	entry, err := h.load(servedName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		logError(r.Context(), "http static file read failed", map[string]any{
			"error": err.Error(),
			"path":  servedName,
		})
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	immutable := h.isImmutable(servedName)
	hdr := w.Header()
	hdr.Set("ETag", entry.etag)
	if immutable {
		hdr.Set("Cache-Control", h.opts.ImmutableCacheControl)
	} else {
		hdr.Set("Cache-Control", h.opts.NoCacheControl)
	}
	hdr.Set("X-Content-Type-Options", "nosniff")

	gzipEnabled := h.gzipEnabled()
	if entry.compressible && gzipEnabled {
		hdr.Add("Vary", "Accept-Encoding")
	}

	if etagMatches(r.Header.Get("If-None-Match"), entry.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	hdr.Set("Content-Type", entry.contentType)

	useGzip := gzipEnabled &&
		entry.compressible &&
		len(entry.data) >= h.minGzipSize() &&
		acceptsGzip(r.Header.Get("Accept-Encoding"))

	if useGzip {
		gz, gzErr := h.gzipped(entry)
		if gzErr == nil {
			hdr.Set("Content-Encoding", "gzip")
			hdr.Set("Content-Length", strconv.Itoa(len(gz)))
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(gz)
			}
			return
		}
		logError(r.Context(), "http static gzip failed", map[string]any{
			"error": gzErr.Error(),
			"path":  servedName,
		})
	}

	hdr.Set("Content-Length", strconv.Itoa(len(entry.data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(entry.data)
	}
}

// cleanStaticPath нормализует URL-путь в валидный путь внутри fs.FS.
// Отклоняет "..", обратные слэши и NUL; "/" и "" отображает в "index.html".
func cleanStaticPath(urlPath string) (string, bool) {
	if strings.ContainsRune(urlPath, '\\') || strings.ContainsRune(urlPath, 0) {
		return "", false
	}
	for _, seg := range strings.Split(urlPath, "/") {
		if seg == ".." {
			return "", false
		}
	}
	clean := path.Clean("/" + urlPath)
	name := strings.TrimPrefix(clean, "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if !fs.ValidPath(name) {
		return "", false
	}
	return name, true
}

// lookup проверяет наличие файла; для директории пытается взять index.html.
func (h *staticHandler) lookup(name string) (string, bool) {
	info, err := fs.Stat(h.fsys, name)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		idx := path.Join(name, "index.html")
		if fi, err := fs.Stat(h.fsys, idx); err == nil && !fi.IsDir() {
			return idx, true
		}
		return "", false
	}
	return name, true
}

// shouldFallback решает, можно ли отдать SPA-fallback для исходного пути:
// только для путей без расширения и не под /api.
func (h *staticHandler) shouldFallback(urlPath, name string) bool {
	if h.opts.Fallback == "" {
		return false
	}
	if path.Ext(name) != "" {
		return false
	}
	if urlPath == "/api" || strings.HasPrefix(urlPath, "/api/") {
		return false
	}
	return true
}

func (h *staticHandler) isImmutable(name string) bool {
	if h.opts.Immutable != nil {
		return h.opts.Immutable(name)
	}
	return hasHashInName(path.Base(name))
}

func (h *staticHandler) gzipEnabled() bool {
	return h.opts.MinGzipSize >= 0
}

func (h *staticHandler) minGzipSize() int {
	if h.opts.MinGzipSize == 0 {
		return defaultMinGzipSize
	}
	return h.opts.MinGzipSize
}

func (h *staticHandler) load(name string) (*staticEntry, error) {
	h.mu.Lock()
	if e, ok := h.entries[name]; ok {
		h.mu.Unlock()
		return e, nil
	}
	h.mu.Unlock()

	data, err := fs.ReadFile(h.fsys, name)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(data)
	ct := detectContentType(name, data)
	e := &staticEntry{
		data:         data,
		etag:         `"` + hex.EncodeToString(sum[:]) + `"`,
		contentType:  ct,
		compressible: compressibleContentType(ct),
	}

	h.mu.Lock()
	if existing, ok := h.entries[name]; ok {
		h.mu.Unlock()
		return existing, nil
	}
	h.entries[name] = e
	h.mu.Unlock()
	return e, nil
}

// gzipped возвращает сжатое тело файла, кэшируя его по хэшу (ETag).
func (h *staticHandler) gzipped(e *staticEntry) ([]byte, error) {
	h.mu.Lock()
	if gz, ok := h.gzCache[e.etag]; ok {
		h.mu.Unlock()
		return gz, nil
	}
	h.mu.Unlock()

	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(e.data); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	gz := buf.Bytes()

	h.mu.Lock()
	if existing, ok := h.gzCache[e.etag]; ok {
		h.mu.Unlock()
		return existing, nil
	}
	h.gzCache[e.etag] = gz
	h.mu.Unlock()
	return gz, nil
}

func detectContentType(name string, data []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := staticContentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	if len(data) > 0 {
		return http.DetectContentType(data)
	}
	return "application/octet-stream"
}

func compressibleContentType(ct string) bool {
	ct = strings.ToLower(ct)
	if strings.HasPrefix(ct, "text/") {
		return true
	}
	for _, sub := range []string{"javascript", "json", "xml", "svg", "wasm"} {
		if strings.Contains(ct, sub) {
			return true
		}
	}
	return false
}

// hasHashInName — эвристика «в имени файла есть хэш»: сегмент из 8..64
// hex-символов, отделённый точкой, дефисом или подчёркиванием.
// Например: app.3f2a9c1d.js, chunk-a1b2c3d4e5f6.js, logo_deadbeef.png.
func hasHashInName(base string) bool {
	segments := strings.FieldsFunc(base, func(r rune) bool {
		return r == '.' || r == '-' || r == '_'
	})
	for _, seg := range segments {
		if len(seg) < 8 || len(seg) > 64 {
			continue
		}
		hexOnly := true
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				hexOnly = false
				break
			}
		}
		if hexOnly {
			return true
		}
	}
	return false
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		part = strings.TrimSpace(part)
		if part == "*" {
			return true
		}
		part = strings.TrimPrefix(part, "W/")
		if part == etag {
			return true
		}
	}
	return false
}

// acceptsGzip разбирает Accept-Encoding с учётом q=0.
func acceptsGzip(header string) bool {
	if header == "" {
		return false
	}
	wildcard := false
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name := part
		q := 1.0
		if i := strings.IndexByte(part, ';'); i >= 0 {
			name = strings.TrimSpace(part[:i])
			for _, param := range strings.Split(part[i+1:], ";") {
				param = strings.TrimSpace(param)
				if strings.HasPrefix(strings.ToLower(param), "q=") {
					if v, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64); err == nil {
						q = v
					}
				}
			}
		}
		if strings.EqualFold(name, "gzip") {
			if q > 0 {
				return true
			}
			continue
		}
		if name == "*" && q > 0 {
			wildcard = true
		}
	}
	return wildcard
}
