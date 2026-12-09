// Package api implements the MangaHub REST API.
package api

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"mangahub/internal/tcpsync"
	"mangahub/internal/udpnotify"
	"mangahub/internal/ws"
	pb "mangahub/proto"
)

// Server holds the dependencies of the HTTP handlers.
type Server struct {
	Chat       *ws.Hub        // optional: nil disables chat
	UDP        *udpnotify.Hub // optional: nil disables UDP alerts
	AdminToken string         // empty disables the admin endpoint
	DB         *sql.DB
	Catalog    pb.CatalogClient
	Secret     []byte
	Timeout    time.Duration // deadline for each gRPC call
	Sync       *tcpsync.Hub  // optional: nil disables live sync
}

// VerifyToken lets other listeners authenticate with the same JWT.
func (s *Server) VerifyToken(token string) (int64, error) { return s.userID(token) }

// Router builds the HTTP routes.
func (s *Server) Router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	r.GET("/api/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.POST("/api/auth/register", s.register)
	r.POST("/api/auth/login", s.login)
	r.GET("/api/manga", s.searchManga)
	r.GET("/api/manga/:id", s.getManga)

	r.POST("/api/admin/manga/:id/release", s.requireAdmin, s.release)

	r.GET("/ws", s.requireAuth, s.chat)

	lib := r.Group("/api/library", s.requireAuth)
	lib.GET("", s.listLibrary)
	lib.POST("", s.addToLibrary)
	lib.PUT("/:mangaId/progress", s.updateProgress)
	return r
}

func fail(c *gin.Context, code int, message string) {
	c.AbortWithStatusJSON(code, gin.H{"error": message})
}

func internalError(c *gin.Context, err error) {
	log.Printf("backend: %v", err)
	fail(c, http.StatusInternalServerError, "internal error")
}

// catalogError maps gRPC statuses to HTTP statuses.
func catalogError(c *gin.Context, err error) {
	switch status.Code(err) {
	case codes.NotFound:
		fail(c, http.StatusNotFound, "manga not found")
	case codes.InvalidArgument:
		fail(c, http.StatusBadRequest, status.Convert(err).Message())
	case codes.Unavailable, codes.DeadlineExceeded:
		fail(c, http.StatusServiceUnavailable, "catalog service unavailable")
	default:
		internalError(c, err)
	}
}

func (s *Server) fetchManga(ctx context.Context, id string) (*pb.Manga, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	return s.Catalog.GetManga(ctx, &pb.GetRequest{Id: id})
}

type mangaJSON struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Genres        []string `json:"genres"`
	Status        string   `json:"status"`
	TotalChapters int32    `json:"total_chapters"`
	Description   string   `json:"description"`
}

func toJSON(m *pb.Manga) mangaJSON {
	return mangaJSON{m.GetId(), m.GetTitle(), m.GetAuthor(), m.GetGenres(),
		m.GetStatus(), m.GetTotalChapters(), m.GetDescription()}
}

func (s *Server) searchManga(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), s.Timeout)
	defer cancel()
	res, err := s.Catalog.SearchManga(ctx, &pb.SearchRequest{Query: c.Query("q")})
	if err != nil {
		catalogError(c, err)
		return
	}
	items := []mangaJSON{} // encode as [] rather than null
	for _, m := range res.GetItems() {
		items = append(items, toJSON(m))
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getManga(c *gin.Context) {
	m, err := s.fetchManga(c.Request.Context(), c.Param("id"))
	if err != nil {
		catalogError(c, err)
		return
	}
	c.JSON(http.StatusOK, toJSON(m))
}
