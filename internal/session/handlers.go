package session

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"kanta/internal/httpx"
)

const (
	// PollTimeout is how long a long-poll request waits for a change.
	PollTimeout  = 25 * time.Second
	pingInterval = 25 * time.Second
	writeTimeout = 10 * time.Second
	// resyncInterval re-sends the state over a WebSocket even without a
	// change notification, which repairs a missed Redis message.
	resyncInterval = 60 * time.Second

	headerClientID    = "X-Client-Id"
	headerPlayerToken = "X-Player-Token"
)

// Handlers serves the session API.
type Handlers struct {
	svc *Service
	// originPatterns are the extra WebSocket origins allowed besides the host itself.
	originPatterns []string
	pollTimeout    time.Duration
}

// NewHandlers creates the session HTTP handlers.
func NewHandlers(svc *Service, originPatterns []string) *Handlers {
	return &Handlers{svc: svc, originPatterns: originPatterns, pollTimeout: PollTimeout}
}

// Message is what the server sends on a WebSocket.
type Message struct {
	Type  string `json:"type"` // "state"
	State State  `json:"state"`
}

// Mount registers the session routes.
func (h *Handlers) Mount(r gin.IRouter) {
	r.POST("/sessions", h.create)
	g := r.Group("/sessions/:code", h.normalizeCode)
	g.GET("", h.state)
	g.GET("/poll", h.poll)
	g.GET("/ws", h.websocket)
	g.GET("/player", h.checkPlayer)
	g.POST("/queue", h.add)
	g.DELETE("/queue/:entry", h.remove)
	g.POST("/queue/:entry/move", h.move)
	g.POST("/queue/:entry/finish", h.finish)
	g.POST("/queue/:entry/skip", h.skip)
	g.POST("/queue/:entry/pause", h.pause)
}

type codeKey struct{}

func (h *Handlers) normalizeCode(c *gin.Context) {
	code := NormalizeCode(c.Param("code"))
	if len(code) != codeLength {
		httpx.Error(c, http.StatusNotFound, "session not found")
		return
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), codeKey{}, code))
	c.Next()
}

func codeFrom(c *gin.Context) string {
	code, _ := c.Request.Context().Value(codeKey{}).(string)
	return code
}

func callerFrom(c *gin.Context) Caller {
	return Caller{ClientID: c.GetHeader(headerClientID), PlayerToken: c.GetHeader(headerPlayerToken)}
}

func entryID(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("entry"), 10, 64)
	if err != nil {
		httpx.Error(c, http.StatusNotFound, "queue entry not found")
		return 0, false
	}
	return id, true
}

// requestBaseURL guesses the URL phones should use to reach this server. If
// the player opened it on localhost, phones can't use that, so the LAN
// address of this machine is used instead.
func requestBaseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	host := c.Request.Host
	hostname, port, err := net.SplitHostPort(host)
	if err != nil {
		hostname, port = host, ""
	}
	if ip := net.ParseIP(hostname); hostname == "localhost" || (ip != nil && ip.IsLoopback()) {
		if lan := lanIP(); lan != "" {
			hostname = lan
		}
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(hostname, port)
	}
	return scheme + "://" + hostname
}

func lanIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsPrivate() {
			return ipnet.IP.String()
		}
	}
	return ""
}

func (h *Handlers) create(c *gin.Context) {
	created, err := h.svc.Create(c.Request.Context(), requestBaseURL(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusCreated, created)
}

func (h *Handlers) state(c *gin.Context) {
	st, err := h.svc.State(c.Request.Context(), codeFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handlers) checkPlayer(c *gin.Context) {
	ok, err := h.svc.CheckPlayer(c.Request.Context(), codeFrom(c), c.GetHeader(headerPlayerToken))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	if !ok {
		httpx.Error(c, http.StatusForbidden, "not the player of this session")
		return
	}
	c.JSON(http.StatusOK, gin.H{"joinUrl": h.svc.JoinURL(requestBaseURL(c), codeFrom(c))})
}

// poll is the long-polling fallback: it answers at once when the session is
// newer than ?since=, otherwise when it changes or after PollTimeout. It
// always answers with the full state.
func (h *Handlers) poll(c *gin.Context) {
	ctx := c.Request.Context()
	code := codeFrom(c)
	since, _ := strconv.ParseInt(c.Query("since"), 10, 64)

	// Subscribe before reading, so a change in between isn't missed.
	changes, stop := h.svc.Subscribe(code)
	defer stop()

	version, err := h.svc.Version(ctx, code)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	if version <= since {
		timer := time.NewTimer(h.pollTimeout)
		defer timer.Stop()
	wait:
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				break wait
			case v := <-changes:
				if v > since {
					break wait
				}
			}
		}
	}

	st, err := h.svc.State(ctx, code)
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handlers) websocket(c *gin.Context) {
	code := codeFrom(c)
	// Check the session exists before upgrading, so a bad code gets a 404.
	if _, err := h.svc.Version(c.Request.Context(), code); err != nil {
		httpx.FromError(c, err)
		return
	}

	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{
		OriginPatterns: h.originPatterns,
	})
	if err != nil {
		// Accept already wrote the error response.
		return
	}
	defer conn.CloseNow()
	c.Abort()

	changes, stop := h.svc.Subscribe(code)
	defer stop()

	// The client never sends messages; CloseRead handles pongs and close frames.
	ctx := conn.CloseRead(c.Request.Context())

	var sent int64 = -1
	send := func(force bool) error {
		st, err := h.svc.State(ctx, code)
		if err != nil {
			return err
		}
		if st.Version <= sent && !force {
			return nil
		}
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		if err := wsjson.Write(wctx, conn, Message{Type: "state", State: st}); err != nil {
			return err
		}
		sent = st.Version
		return nil
	}

	if err := send(true); err != nil {
		h.closeWith(conn, err)
		return
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	resync := time.NewTicker(resyncInterval)
	defer resync.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case v := <-changes:
			if v > sent {
				err = send(false)
			}
		case <-resync.C:
			err = send(false)
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err = conn.Ping(pctx)
			cancel()
		}
		if err != nil {
			h.closeWith(conn, err)
			return
		}
	}
}

func (h *Handlers) closeWith(conn *websocket.Conn, err error) {
	var nf httpx.NotFoundError
	switch {
	case errors.As(err, &nf):
		// The session was deleted while connected.
		_ = conn.Close(websocket.StatusPolicyViolation, "session ended")
	case errors.Is(err, context.Canceled), websocket.CloseStatus(err) != -1:
		// The client went away.
	default:
		log.Debug().Err(err).Msg("websocket closed")
		_ = conn.Close(websocket.StatusInternalError, "")
	}
}

type addRequest struct {
	SongID uint64 `json:"songId"`
	Singer string `json:"singer"`
}

type addResponse struct {
	State   State  `json:"state"`
	EntryID uint64 `json:"entryId"`
}

func (h *Handlers) add(c *gin.Context) {
	var req addRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	st, id, err := h.svc.Add(c.Request.Context(), codeFrom(c), req.SongID, req.Singer, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusCreated, addResponse{State: st, EntryID: id})
}

func (h *Handlers) remove(c *gin.Context) {
	id, ok := entryID(c)
	if !ok {
		return
	}
	st, err := h.svc.Remove(c.Request.Context(), codeFrom(c), id, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *Handlers) skip(c *gin.Context) {
	id, ok := entryID(c)
	if !ok {
		return
	}
	st, err := h.svc.Skip(c.Request.Context(), codeFrom(c), id, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

type pauseRequest struct {
	Paused bool `json:"paused"`
}

func (h *Handlers) pause(c *gin.Context) {
	id, ok := entryID(c)
	if !ok {
		return
	}
	var req pauseRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	st, err := h.svc.SetPaused(c.Request.Context(), codeFrom(c), id, req.Paused, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

type moveRequest struct {
	Index int `json:"index"`
}

func (h *Handlers) move(c *gin.Context) {
	id, ok := entryID(c)
	if !ok {
		return
	}
	var req moveRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	st, err := h.svc.Move(c.Request.Context(), codeFrom(c), id, req.Index, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

type finishRequest struct {
	Skipped bool `json:"skipped"`
}

func (h *Handlers) finish(c *gin.Context) {
	id, ok := entryID(c)
	if !ok {
		return
	}
	var req finishRequest
	// An empty body means the song ended normally.
	if c.Request.ContentLength != 0 && !httpx.BindJSON(c, &req) {
		return
	}
	st, err := h.svc.Finish(c.Request.Context(), codeFrom(c), id, req.Skipped, callerFrom(c))
	if err != nil {
		httpx.FromError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}
