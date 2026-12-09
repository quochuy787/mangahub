package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// The Go client sends no Origin header; browsers are not supported, so the
// default same-origin check stays on.
var upgrader = websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 1024}

// chat upgrades an authenticated request to a WebSocket (JWT in the Authorization header).
func (s *Server) chat(c *gin.Context) {
	if s.Chat == nil {
		fail(c, http.StatusServiceUnavailable, "chat disabled")
		return
	}
	var name string
	if err := s.DB.QueryRowContext(c.Request.Context(),
		"SELECT username FROM users WHERE id = ?", c.GetInt64("userID")).Scan(&name); err != nil {
		fail(c, http.StatusUnauthorized, "unknown user")
		return
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return // Upgrade has already written the error response
	}
	s.Chat.ServeConn(conn, name)
}
