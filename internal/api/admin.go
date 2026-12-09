package api

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"

	"mangahub/internal/udpnotify"
	pb "mangahub/proto"
)

// requireAdmin guards the demo release endpoint with a shared secret
// (ADMIN_TOKEN, sent as the X-Admin-Token header). Empty config disables it.
func (s *Server) requireAdmin(c *gin.Context) {
	got := c.GetHeader("X-Admin-Token")
	if s.AdminToken == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.AdminToken)) != 1 {
		fail(c, http.StatusForbidden, "admin token required")
	}
}

// release raises a manga's chapter count through gRPC, then alerts UDP subscribers.
func (s *Server) release(c *gin.Context) {
	var in struct {
		Chapter *int32 `json:"chapter"` // optional: default is current total + 1
	}
	if c.Request.ContentLength != 0 && c.ShouldBindJSON(&in) != nil {
		fail(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	id := c.Param("id")
	m, err := s.fetchManga(c.Request.Context(), id)
	if err != nil {
		catalogError(c, err)
		return
	}
	chapter := m.GetTotalChapters() + 1
	if in.Chapter != nil {
		chapter = *in.Chapter
	}
	if chapter <= m.GetTotalChapters() {
		fail(c, http.StatusBadRequest, "chapter must be greater than the current total")
		return
	}
	ctx, cancel := withTimeout(c.Request.Context(), s.Timeout)
	defer cancel()
	if _, err := s.Catalog.UpdateChapters(ctx, &pb.UpdateRequest{Id: id, TotalChapters: chapter}); err != nil {
		catalogError(c, err)
		return
	}
	notified := 0
	if s.UDP != nil { // after the catalog update succeeded
		notified = s.UDP.Broadcast(udpnotify.Message{Type: "new_chapter", MangaID: id, Chapter: chapter})
	}
	c.JSON(http.StatusOK, gin.H{"manga_id": id, "chapter": chapter, "notified": notified})
}

var withTimeout = context.WithTimeout
