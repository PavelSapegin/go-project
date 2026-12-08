package grpc

import (
	"context"
	"errors"
	"net"
	"testing"

	gogrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"task3-http-grpc/internal/domain"
	moviepb "task3-http-grpc/proto"
)

type fakeUseCase struct {
	loadMovies []*domain.Movie
	loadErrMap map[int]string
	loadErr    error
	lastMovie  *domain.Movie
	lastErr    error
}

func (f *fakeUseCase) LoadMovies(ctx context.Context, from int, to int) ([]*domain.Movie, map[int]string, error) {
	return f.loadMovies, f.loadErrMap, f.loadErr
}

func (f *fakeUseCase) GetLastMovie(ctx context.Context) (*domain.Movie, error) {
	return f.lastMovie, f.lastErr
}

func (f *fakeUseCase) SearchMovies(ctx context.Context, query string) ([]*domain.Movie, error) {
	return nil, nil
}

func startBufconnServer(t *testing.T, uc domain.MovieUseCase, opts ...gogrpc.ServerOption) moviepb.MovieServiceClient {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := gogrpc.NewServer(opts...)
	moviepb.RegisterMovieServiceServer(srv, &MovieServiceServer{UseCase: uc})

	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.GracefulStop()
		_ = lis.Close()
	})

	conn, err := gogrpc.NewClient(
		"passthrough:///bufnet",
		gogrpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		gogrpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to dial bufnet: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return moviepb.NewMovieServiceClient(conn)
}

func TestMovieServiceServer_GRPCRoundtrip(t *testing.T) {
	uc := &fakeUseCase{
		loadMovies: []*domain.Movie{
			{MovieId: 1, Title: "Solaris", Year: 1972, Director: "Andrei Tarkovsky"},
		},
		loadErrMap: map[int]string{2: "not found"},
		lastMovie:  &domain.Movie{MovieId: 10, Title: "Stalker", Year: 1979, Director: "Andrei Tarkovsky"},
	}

	// Без интерцептора
	client := startBufconnServer(t, uc)
	resp, err := client.LoadMovies(context.Background(), &moviepb.LoadMoviesRequest{From: 1, To: 2})
	if err != nil {
		t.Fatalf("LoadMovies failed: %v", err)
	}
	if len(resp.GetMovies()) != 1 || resp.GetMovies()[0].GetId() != 1 || resp.GetMovies()[0].GetTitle() != "Solaris" ||
		resp.GetMovies()[0].GetYear() != 1972 || resp.GetMovies()[0].GetDirector() != "Andrei Tarkovsky" {
		t.Fatalf("unexpected movies: %+v", resp.GetMovies())
	}
	if resp.GetErrors()[2] != "not found" {
		t.Fatalf("unexpected errors map: %+v", resp.GetErrors())
	}

	last, err := client.GetLastMovie(context.Background(), &moviepb.GetLastMovieRequest{})
	if err != nil {
		t.Fatalf("GetLastMovie failed: %v", err)
	}
	if last.GetId() != 10 || last.GetTitle() != "Stalker" {
		t.Fatalf("unexpected last movie: %+v", last)
	}

	// С UnaryInterceptor (покрывает ветку interceptor != nil в сгенерированном коде)
	passthrough := func(ctx context.Context, req any, _ *gogrpc.UnaryServerInfo, handler gogrpc.UnaryHandler) (any, error) {
		return handler(ctx, req)
	}
	clientWithInt := startBufconnServer(t, uc, gogrpc.UnaryInterceptor(passthrough))
	if _, err := clientWithInt.LoadMovies(context.Background(), &moviepb.LoadMoviesRequest{From: 1, To: 1}); err != nil {
		t.Fatalf("intercepted LoadMovies failed: %v", err)
	}
	if _, err := clientWithInt.GetLastMovie(context.Background(), &moviepb.GetLastMovieRequest{}); err != nil {
		t.Fatalf("intercepted GetLastMovie failed: %v", err)
	}
}

func TestMovieServiceServer_Errors(t *testing.T) {
	t.Run("LoadMovies error codes", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			code codes.Code
		}{
			{"canceled", context.Canceled, codes.Canceled},
			{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
			{"invalid range", domain.ErrInvalidRange, codes.InvalidArgument},
			{"not found", domain.ErrNotFound, codes.NotFound},
			{"internal", errors.New("db err"), codes.Internal},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := startBufconnServer(t, &fakeUseCase{loadErr: tc.err})
				_, err := client.LoadMovies(context.Background(), &moviepb.LoadMoviesRequest{From: 1, To: 2})
				if status.Code(err) != tc.code {
					t.Fatalf("got code %v, want %v", status.Code(err), tc.code)
				}
			})
		}
	})

	t.Run("GetLastMovie error codes", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			code codes.Code
		}{
			{"canceled", context.Canceled, codes.Canceled},
			{"not found", domain.ErrNotFound, codes.NotFound},
			{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
			{"unavailable", errors.New("db err"), codes.Unavailable},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := startBufconnServer(t, &fakeUseCase{lastErr: tc.err})
				_, err := client.GetLastMovie(context.Background(), &moviepb.GetLastMovieRequest{})
				if status.Code(err) != tc.code {
					t.Fatalf("got code %v, want %v", status.Code(err), tc.code)
				}
			})
		}
	})

	t.Run("unimplemented server methods", func(t *testing.T) {
		var unimpl moviepb.UnimplementedMovieServiceServer
		if _, err := unimpl.LoadMovies(context.Background(), nil); status.Code(err) != codes.Unimplemented {
			t.Fatalf("expected Unimplemented, got %v", err)
		}
		if _, err := unimpl.GetLastMovie(context.Background(), nil); status.Code(err) != codes.Unimplemented {
			t.Fatalf("expected Unimplemented, got %v", err)
		}
	})
}