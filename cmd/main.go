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

func waitForReady(ctx context.Context, interval time.Duration ,check func(context.Context) error) error {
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


// @title Movie API
// @version 1.0
// @description This is a sample server for a movie API.
// @termsOfService http://swagger.io/terms/
func main() {

	// Load environment variables
	standURL := os.Getenv("MOVIE_BASE_URL")
	if standURL == "" {
		standURL = "https://homeworksite.site"
	}

	serverAddr := os.Getenv("HTTP_ADDR")
	if serverAddr == "" {
		serverAddr = ":8080"
	}

	grpcAddr := os.Getenv("GRPC_ADDR")
	if grpcAddr == "" {
		grpcAddr = ":50051"
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:password@localhost:5432/postgres?sslmode=disable"
	}

	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	defer cancel()

	// Create a new database connection pool
	pool, err_pgx := pgxpool.New(ctx, dbURL)
	if err_pgx != nil {
		log.Fatalf("failed to create database pool: %v", err_pgx)
	}
	defer pool.Close()

	if err := waitForReady(ctx, 1*time.Second, pool.Ping); err != nil {
		log.Fatalf("failed to wait for database to be ready: %v", err)
	}

	sqlDB := stdlib.OpenDBFromPool(pool)
	if err := goose.SetDialect("postgres"); err != nil {
		log.Fatalf("failed to open DB from pool %v", err)
	}

	if err := goose.Up(sqlDB, "migrations"); err != nil {
		log.Fatalf("failed to apply migrations %v", err)
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     redisAddr,
		Password: "", // no password set
		DB:       0,  // use default DB
	})
	defer rdb.Close()

	if err := waitForReady(ctx, 1*time.Second, func(ctx context.Context) error {
		return rdb.Ping(ctx).Err()
	}); err != nil {
		log.Fatalf("failed to wait for Redis to be ready: %v", err)
	}
	// Initialize the external client, use case, and repository
	exClient := adapter.NewExternalClient(standURL, 15*time.Second)
	redisRepo := adapter.NewRedisMovieRepository(rdb)
	useCase := usecase.MovieUseCase{MovieProvider: exClient, MovieRepo: adapter.NewPostgresMovieRepository(pool), SearchIndex: redisRepo, SearchCache: redisRepo}

	syncCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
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

	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		log.Fatalf("failed to listen: %v", err)
	}

	grpcServer := grpc.NewServer()
	moviepb.RegisterMovieServiceServer(grpcServer, &grpchandler.MovieServiceServer{UseCase: &useCase})

	movieHandler := httphandler.NewMovieHandler(&useCase)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", movieHandler.SearchPage)
	mux.HandleFunc("GET /results", movieHandler.SearchResultsPage)
	mux.HandleFunc("GET /load-movies", movieHandler.GetMovieFromTo)
	mux.HandleFunc("GET /last-movie", movieHandler.GetLastMovie)
	mux.HandleFunc("GET /swagger/", httpSwagger.Handler())
	mux.HandleFunc("GET /search", movieHandler.SearchMovies)

	httpServer := &http.Server{
		Addr:         serverAddr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	var wg sync.WaitGroup
	wg.Add(1)

	wg.Go(func() {
		defer wg.Done()
		log.Printf("Starting gRPC server on %s", grpcAddr)
		if err := grpcServer.Serve(lis); err != nil {
			log.Fatalf("failed to serve gRPC: %v", err)
			stop()
		}
	})

	wg.Add(1)
	wg.Go(func() {
		defer wg.Done()
		log.Printf("Starting HTTP server on %s", serverAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("failed to serve HTTP: %v", err)
			stop()
		}
	})

	<-appCtx.Done()

	log.Println("Shutting down servers...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}

	grpcServer.GracefulStop()

	wg.Wait()
	log.Println("Servers stopped gracefully.")
}
