package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	_ "task3-http-grpc/docs"
	moviepb "task3-http-grpc/proto"

	grpchandler "task3-http-grpc/internal/handler/grpc"

	httpSwagger "github.com/swaggo/http-swagger/v2"
	"google.golang.org/grpc"

	"task3-http-grpc/internal/adapter"
	httphandler "task3-http-grpc/internal/handler/http"
	"task3-http-grpc/internal/usecase"

	pgxpool "github.com/jackc/pgx/v5/pgxpool"
	stdlib "github.com/jackc/pgx/v5/stdlib"
	goose "github.com/pressly/goose/v3"
	redis "github.com/redis/go-redis/v9"
)

type config struct {
	HTTPAddr    string
	GRPCAddr    string
	DatabaseURL string
	RedisAddr   string
	StandURL    string
}

func getEnvOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func loadConfig() config {
	return config{
		HTTPAddr:    getEnvOrDefault("HTTP_ADDR", ":8080"),
		GRPCAddr:    getEnvOrDefault("GRPC_ADDR", ":50051"),
		DatabaseURL: getEnvOrDefault("DATABASE_URL", "postgres://postgres:password@localhost:5432/postgres?sslmode=disable"),
		RedisAddr:   getEnvOrDefault("REDIS_ADDR", "localhost:6379"),
		StandURL:    getEnvOrDefault("MOVIE_BASE_URL", "https://homeworksite.site"),
	}
}

func waitForReady(ctx context.Context, interval time.Duration, check func(context.Context) error) error {
	tryCheck := func() error {
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return check(attemptCtx)
	}

	err := tryCheck()
	if err == nil {
		return nil
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("context canceled while waiting for readiness: %w %w", ctx.Err(), err)
		case <-ticker.C:
			err = tryCheck()
			if err == nil {
				return nil
			}
		}
	}
}

func newHTTPMux(movieHandler *httphandler.MovieHandler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", movieHandler.SearchPage)
	mux.HandleFunc("GET /results", movieHandler.SearchResultsPage)
	mux.HandleFunc("GET /load-movies", movieHandler.GetMovieFromTo)
	mux.HandleFunc("GET /last-movie", movieHandler.GetLastMovie)
	mux.HandleFunc("GET /swagger/", httpSwagger.Handler())
	mux.HandleFunc("GET /search", movieHandler.SearchMovies)
	return mux
}

func serve(ctx context.Context, httpServer *http.Server, grpcServer *grpc.Server, httpLis net.Listener, grpcLis net.Listener) error {
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)
	var wg sync.WaitGroup

	wg.Go(func() {
		log.Printf("Starting gRPC server on %s", grpcLis.Addr())
		if err := grpcServer.Serve(grpcLis); err != nil {
			errCh <- fmt.Errorf("failed to serve gRPC: %w", err)
			cancel()
		}
	})

	wg.Go(func() {
		log.Printf("Starting HTTP server on %s", httpLis.Addr())
		if err := httpServer.Serve(httpLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("failed to serve HTTP: %w", err)
			cancel()
		}
	})

	<-serveCtx.Done()
	log.Println("Shutting down servers...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}
	grpcServer.GracefulStop()

	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			return err
		}
	}
	log.Println("Servers stopped gracefully.")
	return nil

}

// @title Movie API
// @version 1.0
// @description This is a sample server for a movie API.
// @termsOfService http://swagger.io/terms/
func main() {

	cfg := loadConfig()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	if err := waitForReady(ctx, 2*time.Second, pool.Ping); err != nil {
		log.Fatalf("Database not ready: %v", err)
	}

	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()

	if err := goose.SetDialect("postgres"); err != nil {
		log.Fatalf("Failed to set goose dialect: %v", err)
	}

	if err := goose.Up(sqlDB, "migrations"); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr,
		DB:   0,
	})
	defer rdb.Close()

	if err := waitForReady(ctx, 2*time.Second, func(ctx context.Context) error {
		return rdb.Ping(ctx).Err()
	}); err != nil {
		log.Fatalf("Redis not ready: %v", err)
	}

	exClient := adapter.NewExternalClient(cfg.StandURL, 15*time.Second)
	redisRepo := adapter.NewRedisMovieRepository(rdb)
	useCase := usecase.MovieUseCase{
		MovieProvider: exClient,
		MovieRepo:     adapter.NewPostgresMovieRepository(pool),
		SearchIndex:   redisRepo,
		SearchCache:   redisRepo,
	}

	syncCtx, syncCancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer syncCancel()

	log.Println("Starting movie synchronization...")
	if err := useCase.SynchronizeMovies(syncCtx); err != nil {
		log.Fatalf("failed to synchronize movies: %v", err)
	}
	log.Println("Movie synchronization completed.")

	log.Println("Starting search index rebuild...")
	if err := useCase.RebuildSearchIndex(syncCtx); err != nil {
		log.Fatalf("failed to rebuild search index: %v", err)
	}
	log.Println("Search index rebuilt successfully.")

	appCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpLis, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		log.Fatalf("failed to listen on HTTP address: %v", err)
	}

	grpcLis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		log.Fatalf("failed to listen on gRPC address: %v", err)
	}

	grpcServer := grpc.NewServer()
	moviepb.RegisterMovieServiceServer(grpcServer, &grpchandler.MovieServiceServer{UseCase: &useCase})

	movieHandler := httphandler.NewMovieHandler(&useCase)
	httpServer := &http.Server{
		Addr:         cfg.HTTPAddr,
		Handler:      newHTTPMux(movieHandler),
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	if err := serve(appCtx, httpServer, grpcServer, httpLis, grpcLis); err != nil {
		log.Fatalf("Server error: %v", err)
	}

}
