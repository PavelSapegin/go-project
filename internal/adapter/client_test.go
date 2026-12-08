package adapter

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"task3-http-grpc/internal/domain"
)

func TestExternalClient_GetMovie(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/info.0.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 1,
				"title": "Solaris",
				"year": 1972,
				"director": "Andrei Tarkovsky",
				"genre": "Sci-Fi",
				"duration_minutes": 167,
				"wikidata_id": "Q125772",
				"poster_image_url": "https://example.com/solaris.jpg",
				"rating": 8.4
			}`))
		case "/2/info.0.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 2,
				"title": "Minimal Movie",
				"year": 1980,
				"director": "Unknown",
				"genre": null,
				"rating": null
			}`))
		case "/404/info.0.json":
			w.WriteHeader(http.StatusNotFound)
		case "/500/info.0.json":
			w.WriteHeader(http.StatusInternalServerError)
		case "/badjson/info.0.json":
			_, _ = w.Write([]byte(`{invalid`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewExternalClient(srv.URL, 5*time.Second)

	t.Run("full movie with optional fields", func(t *testing.T) {
		m, err := client.GetMovie(context.Background(), 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.MovieId != 1 || m.Title != "Solaris" || m.Year != 1972 || m.Director != "Andrei Tarkovsky" {
			t.Fatalf("unexpected base fields: %+v", m)
		}
		if m.Genre == nil || *m.Genre != "Sci-Fi" {
			t.Fatalf("unexpected genre: %v", m.Genre)
		}
		if m.DurationMinutes == nil || *m.DurationMinutes != 167 {
			t.Fatalf("unexpected duration: %v", m.DurationMinutes)
		}
		if m.WikidataID == nil || *m.WikidataID != "Q125772" {
			t.Fatalf("unexpected wikidata_id: %v", m.WikidataID)
		}
		if m.PosterImageURL == nil || *m.PosterImageURL != "https://example.com/solaris.jpg" {
			t.Fatalf("unexpected poster_image_url: %v", m.PosterImageURL)
		}
		if m.Rating == nil || *m.Rating != 8.4 {
			t.Fatalf("unexpected ratings: %v", m.Rating)
		}
	})

	t.Run("movie without optional fields or nulls", func(t *testing.T) {
		m, err := client.GetMovie(context.Background(), 2)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.Genre != nil || m.DurationMinutes != nil || m.WikidataID != nil || m.PosterImageURL != nil || m.Rating != nil {
			t.Fatalf("expected all optional fields to be nil, got %+v", m)
		}
	})

	t.Run("not found", func(t *testing.T) {
		_, err := client.GetMovie(context.Background(), 404)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("unexpected status code", func(t *testing.T) {
		if _, err := client.GetMovie(context.Background(), 500); err == nil {
			t.Fatal("expected error for 500 status")
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{broken`))
		}))
		defer badSrv.Close()
		badClient := NewExternalClient(badSrv.URL, 5*time.Second)
		if _, err := badClient.GetMovie(context.Background(), 1); err == nil {
			t.Fatal("expected decode error")
		}
	})

	t.Run("invalid base url", func(t *testing.T) {
		badClient := NewExternalClient("://bad-url", 5*time.Second)
		if _, err := badClient.GetMovie(context.Background(), 1); err == nil {
			t.Fatal("expected url error")
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := client.GetMovie(ctx, 1); err == nil {
			t.Fatal("expected request error on canceled ctx")
		}
	})
}
