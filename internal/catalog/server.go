package catalog

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "mangahub/proto"
)

// Server implements the Catalog gRPC service.
type Server struct {
	pb.UnimplementedCatalogServer
	store *Store
}

// NewServer wraps a Store.
func NewServer(s *Store) *Server { return &Server{store: s} }

// SearchManga returns titles matching the query. No match is not an error.
func (s *Server) SearchManga(ctx context.Context, r *pb.SearchRequest) (*pb.SearchResponse, error) {
	items, err := s.store.Search(ctx, strings.TrimSpace(r.GetQuery()))
	if err != nil {
		return nil, internal(err)
	}
	res := &pb.SearchResponse{}
	for _, m := range items {
		res.Items = append(res.Items, toProto(m))
	}
	return res, nil
}

// GetManga returns one record, or NotFound.
func (s *Server) GetManga(ctx context.Context, r *pb.GetRequest) (*pb.Manga, error) {
	if r.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}
	m, err := s.store.Get(ctx, r.GetId())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, "manga not found")
	}
	if err != nil {
		return nil, internal(err)
	}
	return toProto(m), nil
}

// UpdateChapters records a new release. The count may only increase.
func (s *Server) UpdateChapters(ctx context.Context, r *pb.UpdateRequest) (*pb.Manga, error) {
	if r.GetId() == "" || r.GetTotalChapters() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "id and a positive total_chapters are required")
	}
	ok, err := s.store.Raise(ctx, r.GetId(), r.GetTotalChapters())
	if err != nil {
		return nil, internal(err)
	}
	m, err := s.GetManga(ctx, &pb.GetRequest{Id: r.GetId()})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument,
			"total_chapters must be greater than %d", m.GetTotalChapters())
	}
	return m, nil
}

// internal logs the cause and hides database details from the caller.
func internal(err error) error {
	log.Printf("catalog: %v", err)
	return status.Error(codes.Internal, "catalog database error")
}

func toProto(m Manga) *pb.Manga {
	return &pb.Manga{
		Id: m.ID, Title: m.Title, Author: m.Author, Genres: m.Genres,
		Status: m.Status, TotalChapters: m.TotalChapters, Description: m.Description,
	}
}
