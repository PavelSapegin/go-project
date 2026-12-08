package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"task3-http-grpc/internal/domain"
)

func strPtr(s string) *string     { return &s }
func intPtr(i int) *int           { return &i }
func floatPtr(f float64) *float64 { return &f }

type fakeUseCase struct {
	loadMovies   []*domain.Movie
	loadErrMap   map[int]string
	loadErr      error
	lastMovie    *domain.Movie
	lastErr      error
	searchMovies []*domain.Movie
	searchErr    error
	lastQuery    string
}

func (f *fakeUseCase) LoadMovies(ctx context.Context, from int, to int) ([]*domain.Movie, map[int]string, error) {
	return f.loadMovies, f.loadErrMap, f.loadErr
}

func (f *fakeUseCase) GetLastMovie(ctx context.Context) (*domain.Movie, error) {
	return f.lastMovie, f.lastErr
}

func (f *fakeUseCase) SearchMovies(ctx context.Context, query string) ([]*domain.Movie, error) {
	f.lastQuery = query
	return f.searchMovies, f.searchErr
}

func TestGetMovieFromTo(t *testing.T) {
	t.Run("bad query params", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{})
		urls := []string{
			"/load-movies",
			"/load-movies?from=1",
			"/load-movies?from=abc&to=2",
			"/load-movies?from=1&to=xyz",
		}
		for _, u := range urls {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, u, nil)
			h.GetMovieFromTo(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400", u, rec.Code)
			}
		}
	})

	t.Run("error mappings", func(t *testing.T) {
		cases := []struct {
			name     string
			err      error
			wantCode int
		}{
			{"canceled", context.Canceled, http.StatusOK},
			{"timeout", context.DeadlineExceeded, http.StatusGatewayTimeout},
			{"invalid range", domain.ErrInvalidRange, http.StatusBadRequest},
			{"not found", domain.ErrNotFound, http.StatusNotFound},
			{"internal", errors.New("boom"), http.StatusInternalServerError},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := NewMovieHandler(&fakeUseCase{loadErr: tc.err})
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/load-movies?from=1&to=3", nil)
				h.GetMovieFromTo(rec, req)
				if rec.Code != tc.wantCode {
					t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
				}
			})
		}
	})

	t.Run("nil slice returns empty json array", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{loadMovies: nil})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/load-movies?from=1&to=3", nil)
		h.GetMovieFromTo(rec, req)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("success with full and minimal movies", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{
			loadMovies: []*domain.Movie{
				{
					MovieId:         1,
					Title:           "Solaris",
					Year:            1972,
					Director:        "Andrei Tarkovsky",
					Genre:           strPtr("Sci-Fi"),
					DurationMinutes: intPtr(167),
					WikidataID:      strPtr("Q125772"),
					PosterImageURL:  strPtr("https://example.com/solaris.jpg"),
					Rating:          floatPtr(8.5),
				},
				{MovieId: 2, Title: "Minimal", Year: 1980, Director: "Unknown"},
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/load-movies?from=1&to=2", nil)
		h.GetMovieFromTo(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var resp []MovieResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if len(resp) != 2 || resp[0].Genre == nil || *resp[0].Genre != "Sci-Fi" || resp[1].Genre != nil {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	if toMovieResponse(nil) != nil {
		t.Fatal("expected nil for nil movie")
	}
}

func TestGetLastMovie(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{
			lastMovie: &domain.Movie{MovieId: 7, Title: "Stalker", Year: 1979, Director: "Andrei Tarkovsky"},
		})
		rec := httptest.NewRecorder()
		h.GetLastMovie(rec, httptest.NewRequest(http.MethodGet, "/last-movie", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Stalker") {
			t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"canceled", context.Canceled, http.StatusOK},
		{"not found", domain.ErrNotFound, http.StatusNotFound},
		{"timeout", context.DeadlineExceeded, http.StatusGatewayTimeout},
		{"upstream err", errors.New("upstream"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewMovieHandler(&fakeUseCase{lastErr: tc.err})
			rec := httptest.NewRecorder()
			h.GetLastMovie(rec, httptest.NewRequest(http.MethodGet, "/last-movie", nil))
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
			}
		})
	}
}

func TestSearchMoviesJSON(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		uc := &fakeUseCase{
			searchMovies: []*domain.Movie{{MovieId: 1, Title: "Solaris", Year: 1972, Director: "Andrei Tarkovsky"}},
		}
		h := NewMovieHandler(uc)
		rec := httptest.NewRecorder()
		h.SearchMovies(rec, httptest.NewRequest(http.MethodGet, "/search?q=Solaris", nil))
		if rec.Code != http.StatusOK || uc.lastQuery != "Solaris" {
			t.Fatalf("code=%d query=%q", rec.Code, uc.lastQuery)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("unexpected content-type: %q", rec.Header().Get("Content-Type"))
		}
	})

	t.Run("errors", func(t *testing.T) {
		cases := []struct {
			err      error
			wantCode int
		}{
			{context.Canceled, http.StatusOK},
			{domain.ErrEmptyQuery, http.StatusBadRequest},
			{errors.New("redis down"), http.StatusInternalServerError},
		}
		for _, tc := range cases {
			h := NewMovieHandler(&fakeUseCase{searchErr: tc.err})
			rec := httptest.NewRecorder()
			h.SearchMovies(rec, httptest.NewRequest(http.MethodGet, "/search?q=x", nil))
			if rec.Code != tc.wantCode {
				t.Fatalf("err=%v status=%d want=%d", tc.err, rec.Code, tc.wantCode)
			}
		}
	})
}

func TestWebPages(t *testing.T) {
	t.Run("index page has search form", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{})
		rec := httptest.NewRecorder()
		h.SearchPage(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("Content-Type = %q, want text/html", ct)
		}
		body := rec.Body.String()
		for _, token := range []string{`action="/results"`, `method="GET"`, `name="q"`} {
			if !strings.Contains(body, token) {
				t.Fatalf("index page missing %s", token)
			}
		}
	})

	t.Run("results page renders full and minimal movies via usecase", func(t *testing.T) {
		uc := &fakeUseCase{
			searchMovies: []*domain.Movie{
				{
					MovieId:         1,
					Title:           "Solaris",
					Year:            1972,
					Director:        "Andrei Tarkovsky",
					Genre:           strPtr("Sci-Fi"),
					DurationMinutes: intPtr(167),
					WikidataID:      strPtr("Q125772"),
					PosterImageURL:  strPtr("https://example.com/solaris.jpg"),
					Rating:          floatPtr(8.5),
				},
				{MovieId: 2, Title: "No Extras", Year: 1979, Director: "Andrei Tarkovsky"},
			},
		}
		h := NewMovieHandler(uc)
		rec := httptest.NewRecorder()
		h.SearchResultsPage(rec, httptest.NewRequest(http.MethodGet, "/results?q=Tarkovsky", nil))

		if rec.Code != http.StatusOK || uc.lastQuery != "Tarkovsky" {
			t.Fatalf("code=%d query=%q", rec.Code, uc.lastQuery)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("Content-Type = %q, want text/html", ct)
		}
		body := rec.Body.String()
		for _, want := range []string{"Solaris", "Andrei Tarkovsky", "Sci-Fi", "167", "Q125772", "https://example.com/solaris.jpg", "8.5", "No Extras"} {
			if !strings.Contains(body, want) {
				t.Fatalf("results page missing %q", want)
			}
		}
	})

	t.Run("results page shows empty message", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{searchMovies: []*domain.Movie{}})
		rec := httptest.NewRecorder()
		h.SearchResultsPage(rec, httptest.NewRequest(http.MethodGet, "/results?q=unknown", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Ничего не найдено") {
			t.Fatal("expected empty result message")
		}
	})

	t.Run("empty query redirects to root", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{searchErr: domain.ErrEmptyQuery})
		rec := httptest.NewRecorder()
		h.SearchResultsPage(rec, httptest.NewRequest(http.MethodGet, "/results?q=", nil))

		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
			t.Fatalf("code=%d location=%q", rec.Code, rec.Header().Get("Location"))
		}
	})

	t.Run("canceled and internal errors", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{searchErr: context.Canceled})
		rec := httptest.NewRecorder()
		h.SearchResultsPage(rec, httptest.NewRequest(http.MethodGet, "/results?q=a", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("canceled status = %d", rec.Code)
		}

		h = NewMovieHandler(&fakeUseCase{searchErr: errors.New("db failed")})
		rec = httptest.NewRecorder()
		h.SearchResultsPage(rec, httptest.NewRequest(http.MethodGet, "/results?q=a", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("internal err status = %d, want 500", rec.Code)
		}
	})

	t.Run("render missing template returns 500", func(t *testing.T) {
		h := NewMovieHandler(&fakeUseCase{})
		rec := httptest.NewRecorder()
		h.renderTemplate(rec, "missing.html", nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})
}
