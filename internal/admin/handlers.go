package admin

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"kanta/internal/httpx"
	"kanta/internal/ingest"
)

const (
	cookieName = "kanta_admin"
	cookiePath = "/api/admin"
	// csrfHeader must be on every change. Browsers only send custom headers
	// from this site's own pages, so another site can't make a signed-in
	// admin's browser change anything.
	csrfHeader = "X-Kanta-Admin"
)

// Handlers serves the admin API.
type Handlers struct {
	svc *Service
	// secure marks the cookie https-only; set when the site is served over https.
	secure bool
}

// NewHandlers creates the admin handlers.
func NewHandlers(svc *Service, secure bool) *Handlers {
	return &Handlers{svc: svc, secure: secure}
}

// Mount registers the admin routes on r, which must be /api/admin. Bodies
// are limited per route: uploads need more room than the rest of the API.
func (h *Handlers) Mount(r gin.IRouter) {
	small := httpx.LimitBody(httpx.MaxBody)
	r.Use(h.requireHeader)
	r.POST("/login", small, h.login)
	r.POST("/logout", small, h.logout)

	signedIn := r.Group("", h.requireSession)
	signedIn.GET("/me", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	// Room for the file plus the multipart framing around it.
	signedIn.POST("/songs", httpx.LimitBody(ingest.MaxFileSize+64<<10), h.upload)
	signedIn.PATCH("/songs/:id", small, h.update)
	signedIn.DELETE("/songs/:id", small, h.delete)
}

func (h *Handlers) requireHeader(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.GetHeader(csrfHeader) != "1" {
		httpx.Error(c, http.StatusForbidden, "missing "+csrfHeader+" header")
		return
	}
	c.Next()
}

func (h *Handlers) requireSession(c *gin.Context) {
	token, err := c.Cookie(cookieName)
	if err != nil || !h.svc.Valid(token) {
		httpx.Error(c, http.StatusUnauthorized, "sign in first")
		return
	}
	c.Next()
}

func (h *Handlers) setCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     cookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (h *Handlers) login(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if !httpx.BindJSON(c, &req) {
		return
	}
	token, ok := h.svc.Login(req.Password)
	if !ok {
		httpx.Error(c, http.StatusUnauthorized, "wrong password")
		return
	}
	h.setCookie(c, token, int(SessionTTL.Seconds()))
	c.Status(http.StatusNoContent)
}

func (h *Handlers) logout(c *gin.Context) {
	h.setCookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

func (h *Handlers) upload(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpx.Error(c, http.StatusRequestEntityTooLarge, "file too large")
		} else {
			httpx.Error(c, http.StatusBadRequest, "send the MIDI file in the form field \"file\"")
		}
		return
	}
	f, err := fh.Open()
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, ingest.MaxFileSize+1))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	res, err := h.svc.Add(c.Request.Context(), fh.Filename, data)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	status := http.StatusCreated
	if res.Existed {
		status = http.StatusOK
	}
	c.JSON(status, res)
}

func (h *Handlers) update(c *gin.Context) {
	id, ok := songID(c)
	if !ok {
		return
	}
	var req Metadata
	if !httpx.BindJSON(c, &req) {
		return
	}
	song, err := h.svc.Update(c.Request.Context(), id, req)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, song)
}

func (h *Handlers) delete(c *gin.Context) {
	id, ok := songID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), id); err != nil {
		httpx.FromError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func songID(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "song not found")
		return 0, false
	}
	return id, true
}
