package api

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"golang.org/x/crypto/bcrypt"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) register(c *gin.Context) {
	var in credentials
	// bcrypt accepts at most 72 bytes.
	if c.ShouldBindJSON(&in) != nil || !usernamePattern.MatchString(in.Username) ||
		len(in.Password) < 8 || len(in.Password) > 72 {
		fail(c, http.StatusBadRequest, "username: 3-32 letters, digits or _; password: 8-72 characters")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		internalError(c, err)
		return
	}
	res, err := s.DB.ExecContext(c.Request.Context(),
		"INSERT INTO users (username, password_hash) VALUES (?, ?) ON CONFLICT(username) DO NOTHING",
		in.Username, string(hash))
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(c, http.StatusConflict, "username already exists")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"username": in.Username})
}

func (s *Server) login(c *gin.Context) {
	var in credentials
	if c.ShouldBindJSON(&in) != nil || in.Username == "" || in.Password == "" {
		fail(c, http.StatusBadRequest, "username and password are required")
		return
	}
	var id int64
	var hash string
	err := s.DB.QueryRowContext(c.Request.Context(),
		"SELECT id, password_hash FROM users WHERE username = ?", in.Username).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		internalError(c, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		fail(c, http.StatusUnauthorized, "wrong username or password")
		return
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(id, 10),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
	}).SignedString(s.Secret)
	if err != nil {
		internalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

// userID verifies a token. TCP, UDP and WebSocket can reuse it later.
func (s *Server) userID(token string) (int64, error) {
	claims := &jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(token, claims,
		func(*jwt.Token) (any, error) { return s.Secret, nil },
		jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(claims.Subject, 10, 64)
}

func (s *Server) requireAuth(c *gin.Context) {
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	id, err := s.userID(token)
	if !ok || err != nil {
		fail(c, http.StatusUnauthorized, "missing or invalid token")
		return
	}
	c.Set("userID", id)
}
