package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"task3-http-grpc/internal/domain"
	httphandler "task3-http-grpc/internal/handler/http"
)

type stubUseCase struct {
	movies []*domain.Movie
}

func (s *stubUseCase) LoadMovies(ctx context.Context, from, to int) ([]*domain.Movie, map[int]string, error) {
	return s.movies, nil, nil
}

func (s *stubUseCase) GetLastMovie(ctx context.Context) (*domain.Movie, error) {
	if len(s.movies) == 0 {
		return nil, domain.ErrNotFound
	}
	return s.movies[len(s.movies)-1], nil
}

func (s *stubUseCase) SearchMovies(ctx context.Context, query string) ([]*domain.Movie, error) {
	return s.movies, nil
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("MOVIE_BASE_URL", "")
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("GRPC_ADDR", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("REDIS_ADDR", "")

	def := loadConfig()
	if def.StandURL != "https://homeworksite.site" || def.HTTPAddr != ":8080" || def.GRPCAddr != ":50051" || def.RedisAddr != "localhost:6379" {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	t.Setenv("MOVIE_BASE_URL", "http://stand:9000")
	t.Setenv("HTTP_ADDR", ":9090")
	t.Setenv("GRPC_ADDR", ":50052")
	t.Setenv("DATABASE_URL", "postgres://u:p@db:5432/movies")
	t.Setenv("REDIS_ADDR", "redis:6379")

	custom := loadConfig()
	if custom.StandURL != "http://stand:9000" || custom.HTTPAddr != ":9090" || custom.GRPCAddr != ":50052" ||
		custom.DatabaseURL != "postgres://u:p@db:5432/movies" || custom.RedisAddr != "redis:6379" {
		t.Fatalf("unexpected custom config: %+v", custom)
	}
}

func TestWaitForReady(t *testing.T) {
	t.Run("ready immediately", func(t *testing.T) {
		err := waitForReady(context.Background(), 5*time.Millisecond, func(ctx context.Context) error {
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ready after retries", func(t *testing.T) {
		attempts := 0
		err := waitForReady(context.Background(), 5*time.Millisecond, func(ctx context.Context) error {
			attempts++
			if attempts < 3 {
				return errors.New("not ready")
			}
			return nil
		})
		if err != nil || attempts != 3 {
			t.Fatalf("err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("times out when context canceled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		err := waitForReady(ctx, 5*time.Millisecond, func(ctx context.Context) error {
			return errors.New("still down")
		})
		if err == nil {
			t.Fatal("expected error on timeout")
		}
	})
}

func TestNewHTTPMux(t *testing.T) {
	h := httphandler.NewMovieHandler(&stubUseCase{
		movies: []*domain.Movie{{MovieId: 1, Title: "Solaris", Year: 1972, Director: "Andrei Tarkovsky"}},
	})
	mux := newHTTPMux(h)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/results?q=Solaris", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Solaris") {
		t.Fatalf("GET /results: code=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q=Solaris", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /search: code=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/unknown", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /unknown: code=%d, want 404", rec.Code)
	}
}

func TestServeGracefulShutdown(t *testing.T) {
	httpLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http: %v", err)
	}
	grpcLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen grpc: %v", err)
	}

	h := httphandler.NewMovieHandler(&stubUseCase{})
	httpSrv := &http.Server{Handler: newHTTPMux(h)}
	grpcSrv := grpc.NewServer()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, httpSrv, grpcSrv, httpLis, grpcLis)
	}()

	// Убеждаемся, что HTTP-сервер реально принимает запросы
	resp, err := http.Get("http://" + httpLis.Addr().String() + "/")
	if err != nil {
		cancel()
		t.Fatalf("http get failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not shut down in time")
	}
}
