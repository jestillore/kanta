package catalog

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"kanta/internal/httpx"
)

// Mount registers the catalog routes.
func (s *Service) Mount(r gin.IRouter) {
	r.GET("/songs", s.handleSearch)
	r.GET("/songs/:id", s.handleGet)
	r.GET("/songs/:id/midi", s.handleFile("midi", "audio/midi"))
	r.GET("/songs/:id/lyrics", s.handleFile("lyrics", "application/json"))
	r.GET("/soundfont", s.handleSoundFont)
}

func (s *Service) handleSearch(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	q := c.Query("q")
	if len(q) > 200 {
		httpx.Error(c, http.StatusBadRequest, "query too long")
		return
	}
	res, err := s.Search(c.Request.Context(), q, limit, offset)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Service) handleGet(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "song not found")
		return
	}
	song, err := s.Get(c.Request.Context(), id)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, song)
}

func (s *Service) handleFile(kind, contentType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil {
			httpx.Error(c, http.StatusNotFound, "song not found")
			return
		}
		p, err := s.FilePath(c.Request.Context(), id, kind)
		if err != nil {
			httpx.FromError(c, err)
			return
		}
		// Song files never change once imported.
		c.Header("Cache-Control", "public, max-age=86400")
		c.Header("Content-Type", contentType)
		c.File(p)
	}
}

func (s *Service) handleSoundFont(c *gin.Context) {
	p, err := s.SoundFontPath()
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=86400")
	c.Header("Content-Type", "application/octet-stream")
	c.File(p)
}
