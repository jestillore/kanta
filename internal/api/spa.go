package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type spaFile struct {
	data []byte
	etag string
	ct   string
}

// spaHandler serves the embedded React app: files that exist, otherwise
// index.html so client-side routes work. Hashed assets are cached forever;
// other files revalidate with a content-hash ETag.
type spaHandler struct {
	fsys  fs.FS
	mu    sync.Mutex
	cache map[string]*spaFile
}

func newSPAHandler(fsys fs.FS) *spaHandler {
	return &spaHandler{fsys: fsys, cache: map[string]*spaFile{}}
}

func (h *spaHandler) file(name string) (*spaFile, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if f, ok := h.cache[name]; ok {
		return f, true
	}
	data, err := fs.ReadFile(h.fsys, name)
	if err != nil {
		// Misses aren't cached: client routes and junk paths are unbounded.
		return nil, false
	}
	sum := sha256.Sum256(data)
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	f := &spaFile{data: data, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, ct: ct}
	h.cache[name] = f
	return f, true
}

func (h *spaHandler) serve(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		c.Status(http.StatusNotFound)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+c.Request.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	f, ok := h.file(name)
	if !ok {
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			c.Status(http.StatusNotFound)
			return
		}
		name = "index.html"
		f, ok = h.file(name)
		if !ok {
			c.String(http.StatusNotFound, "frontend not built: run npm run build")
			return
		}
	}

	if strings.HasPrefix(name, "assets/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Header("Cache-Control", "no-cache")
	}
	c.Header("ETag", f.etag)
	c.Header("Content-Type", f.ct)
	http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(f.data))
}

// devProxy forwards non-API requests to the Vite dev server.
func devProxy(target string) (gin.HandlerFunc, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	return func(c *gin.Context) {
		proxy.ServeHTTP(c.Writer, c.Request)
	}, nil
}
