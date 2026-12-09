package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"mangahub/internal/tcpsync"
)

type entry struct {
	MangaID        string `json:"manga_id"`
	Status         string `json:"status"`
	CurrentChapter int32  `json:"current_chapter"`
	UpdatedAt      string `json:"updated_at"`
	Version        int64  `json:"version"`
}

func validStatus(s string) bool {
	return s == "plan-to-read" || s == "reading" || s == "completed"
}

func (s *Server) listLibrary(c *gin.Context) {
	rows, err := s.DB.QueryContext(c.Request.Context(),
		`SELECT manga_id, status, current_chapter, updated_at, version
		 FROM user_library WHERE user_id = ? ORDER BY manga_id`, c.GetInt64("userID"))
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()
	items := []entry{}
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.MangaID, &e.Status, &e.CurrentChapter, &e.UpdatedAt, &e.Version); err != nil {
			internalError(c, err)
			return
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) addToLibrary(c *gin.Context) {
	var in struct {
		MangaID string `json:"manga_id"`
		Status  string `json:"status"`
	}
	if c.ShouldBindJSON(&in) != nil || in.MangaID == "" || !validStatus(in.Status) {
		fail(c, http.StatusBadRequest, "manga_id and status (plan-to-read, reading, completed) are required")
		return
	}
	if _, err := s.fetchManga(c.Request.Context(), in.MangaID); err != nil {
		catalogError(c, err)
		return
	}
	res, err := s.DB.ExecContext(c.Request.Context(),
		`INSERT INTO user_library (user_id, manga_id, status) VALUES (?, ?, ?)
		 ON CONFLICT(user_id, manga_id) DO NOTHING`, c.GetInt64("userID"), in.MangaID, in.Status)
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(c, http.StatusConflict, "manga is already in the library")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"manga_id": in.MangaID, "status": in.Status})
}

func (s *Server) updateProgress(c *gin.Context) {
	var in struct {
		CurrentChapter *int32 `json:"current_chapter"` // pointer: 0 is valid, missing is not
		Status         string `json:"status"`          // optional
	}
	if c.ShouldBindJSON(&in) != nil || in.CurrentChapter == nil ||
		(in.Status != "" && !validStatus(in.Status)) {
		fail(c, http.StatusBadRequest, "current_chapter is required; status must be valid if given")
		return
	}
	id := c.Param("mangaId")
	m, err := s.fetchManga(c.Request.Context(), id)
	if err != nil {
		catalogError(c, err)
		return
	}
	if *in.CurrentChapter < 0 || *in.CurrentChapter > m.GetTotalChapters() {
		fail(c, http.StatusBadRequest, "current_chapter must be between 0 and total_chapters")
		return
	}
	e := entry{MangaID: id}
	err = s.DB.QueryRowContext(c.Request.Context(),
		`UPDATE user_library SET current_chapter = ?, status = COALESCE(NULLIF(?, ''), status),
		   updated_at = CURRENT_TIMESTAMP, version = version + 1
		 WHERE user_id = ? AND manga_id = ?
		 RETURNING status, current_chapter, updated_at, version`,
		*in.CurrentChapter, in.Status, c.GetInt64("userID"), id,
	).Scan(&e.Status, &e.CurrentChapter, &e.UpdatedAt, &e.Version)
	if errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusNotFound, "manga is not in your library")
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	// Publish only after the write succeeded.
	if s.Sync != nil {
		s.Sync.Publish(c.GetInt64("userID"), c.GetHeader("X-Session-ID"), tcpsync.Message{
			Type: "progress_updated", MangaID: id, Chapter: e.CurrentChapter,
			Status: e.Status, Version: e.Version,
		})
	}
	c.JSON(http.StatusOK, e)
}
