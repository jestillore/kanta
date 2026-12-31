// Package httpx holds the HTTP helpers shared by every service.
package httpx

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

// Error writes {"error": msg} and aborts the chain. Always return after it.
func Error(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

// NotFoundError is returned by services when the thing asked for doesn't exist.
type NotFoundError struct{ What string }

func (e NotFoundError) Error() string { return e.What + " not found" }

// ForbiddenError is returned when the caller may not change the thing.
type ForbiddenError struct{ Reason string }

func (e ForbiddenError) Error() string { return e.Reason }

// BadRequestError is returned for invalid input.
type BadRequestError struct{ Reason string }

func (e BadRequestError) Error() string { return e.Reason }

// FromError maps service errors to responses. Unknown errors are logged and
// answered with a generic 500, so internals never leak to clients.
func FromError(c *gin.Context, err error) {
	var nf NotFoundError
	var fb ForbiddenError
	var br BadRequestError
	switch {
	case errors.As(err, &nf):
		Error(c, http.StatusNotFound, nf.Error())
	case errors.As(err, &fb):
		Error(c, http.StatusForbidden, fb.Error())
	case errors.As(err, &br):
		Error(c, http.StatusBadRequest, br.Error())
	case errors.Is(err, c.Request.Context().Err()) && c.Request.Context().Err() != nil:
		// Client went away; nothing useful to write.
		c.Abort()
	default:
		log.Error().Err(err).Str("route", c.FullPath()).Msg("request failed")
		Error(c, http.StatusInternalServerError, "internal error")
	}
}

// MaxBody is the largest request body the API accepts. Requests are tiny
// JSON objects; anything bigger is refused before it is read into memory.
const MaxBody = 16 << 10

// LimitBody caps request bodies at n bytes.
func LimitBody(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		c.Next()
	}
}

// BindJSON decodes the body into v. On failure it writes 413 for an
// oversized body or 400 otherwise, and returns false.
func BindJSON(c *gin.Context, v any) bool {
	err := c.ShouldBindJSON(v)
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		Error(c, http.StatusRequestEntityTooLarge, "request too large")
	} else {
		Error(c, http.StatusBadRequest, "invalid request")
	}
	return false
}

// NoStore marks API responses as uncacheable.
func NoStore() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

// AccessLog logs the route template, never the raw path or query.
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "(unmatched)"
		}
		log.Debug().Str("method", c.Request.Method).Str("route", route).Int("status", c.Writer.Status()).Msg("http")
	}
}
