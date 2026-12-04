package catalog

import (
	"context"
	"path/filepath"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "mangahub/proto"
)

const seed = "../../data/seed.json"

func open(t *testing.T, path string) (*Server, *Store) {
	t.Helper()
	st, err := Open(path, seed)
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(st), st
}

func TestCatalog(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "c.db")
	srv, st := open(t, path)

	all, err := srv.SearchManga(ctx, &pb.SearchRequest{})
	if err != nil || len(all.Items) < 30 {
		t.Fatalf("want at least 30 records, got %d, %v", len(all.GetItems()), err)
	}
	genres := map[string]bool{}
	for _, m := range all.Items {
		for _, g := range m.Genres {
			genres[g] = true
		}
	}
	if len(genres) < 4 {
		t.Fatalf("want at least 4 genres, got %d", len(genres))
	}
	found, _ := srv.SearchManga(ctx, &pb.SearchRequest{Query: "one PIECE"})
	if len(found.Items) != 1 {
		t.Fatalf("search: got %d", len(found.Items))
	}
	none, err := srv.SearchManga(ctx, &pb.SearchRequest{Query: "zzzz"})
	if err != nil || len(none.Items) != 0 {
		t.Fatal("expected an empty result")
	}

	_, err = srv.GetManga(ctx, &pb.GetRequest{Id: "nope"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("want NotFound, got %v", err)
	}
	_, err = srv.UpdateChapters(ctx, &pb.UpdateRequest{Id: "nope", TotalChapters: 5})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("want NotFound, got %v", err)
	}

	m := found.Items[0]
	_, err = srv.UpdateChapters(ctx, &pb.UpdateRequest{Id: m.Id, TotalChapters: m.TotalChapters})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("want InvalidArgument, got %v", err)
	}
	next := m.TotalChapters + 1
	if _, err = srv.UpdateChapters(ctx, &pb.UpdateRequest{Id: m.Id, TotalChapters: next}); err != nil {
		t.Fatal(err)
	}

	// Restart: the update must survive and the seed must not be re-imported.
	st.Close()
	srv, st = open(t, path)
	defer st.Close()
	got, err := srv.GetManga(ctx, &pb.GetRequest{Id: m.Id})
	if err != nil || got.TotalChapters != next {
		t.Fatalf("not persisted: %v %v", got, err)
	}
}
