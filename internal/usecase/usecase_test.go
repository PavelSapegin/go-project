package usecase

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"task3-http-grpc/internal/domain"
)

func strPtr(s string) *string     { return &s }
func intPtr(i int) *int           { return &i }
func floatPtr(f float64) *float64 { return &f }

type fakeProvider struct {
	movies map[int]*domain.Movie
	mu     sync.Mutex
	errs   map[int]error
}

func (f *fakeProvider) GetMovie(ctx context.Context, movieId int) (*domain.Movie, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.errs[movieId]; ok {
		return nil, err
	}

	m, ok := f.movies[movieId]
	if !ok {
		return nil, domain.ErrNotFound
	}

	return m, nil
}

type fakeRepo struct {
	mu           sync.Mutex
	lastMovie    *domain.Movie
	lastErr      error
	batchMovies  []*domain.Movie
	batchErr     error
	savedMovies  []*domain.Movie
	saveErr      error
	allMovies    []*domain.Movie
	allErr       error
	byIDsMovies  []*domain.Movie
	byIDsErr     error
	requestedIDs []int
}

func (f *fakeRepo) GetLastMovie(ctx context.Context) (*domain.Movie, error) {
	return f.lastMovie, f.lastErr
}

func (f *fakeRepo) GetMoviesBatch(ctx context.Context, from int, to int) ([]*domain.Movie, error) {
	return f.batchMovies, f.batchErr
}

func (f *fakeRepo) SaveMovies(ctx context.Context, movies []*domain.Movie) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr
	}
	f.savedMovies = append(f.savedMovies, movies...)
	return f.saveErr
}

func (f *fakeRepo) GetAllMovies(ctx context.Context) ([]*domain.Movie, error) {
	return f.allMovies, f.allErr
}

func (f *fakeRepo) GetMovieByIDs(ctx context.Context, moviesIDs []int) ([]*domain.Movie, error) {
	f.requestedIDs = moviesIDs
	return f.byIDsMovies, f.byIDsErr
}

type fakeSearchIndex struct {
	indexed   []*domain.Movie
	indexErr  error
	searchIDs []int
	searchErr error
	lastWords []string
}

func (f *fakeSearchIndex) IndexMovies(ctx context.Context, movies []*domain.Movie) error {
	if f.indexErr != nil {
		return f.indexErr
	}
	f.indexed = movies
	return nil
}

func (f *fakeSearchIndex) SearchIDsByWords(ctx context.Context, keywords []string) ([]int, error) {
	f.lastWords = keywords
	return f.searchIDs, f.searchErr
}

type fakeSearchCache struct {
	data     map[string][]*domain.Movie
	getErr   error
	saveErr  error
	cleanErr error
	cleaned  bool
	savedTTL time.Duration
	savedKey string
}

func (f *fakeSearchCache) GetSearchResult(ctx context.Context, key string) ([]*domain.Movie, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if movies, ok := f.data[key]; ok {
		return movies, nil
	}
	return nil, domain.ErrCacheMiss
}

func (f *fakeSearchCache) SaveSearchResult(ctx context.Context, key string, movies []*domain.Movie, ttl time.Duration) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.data == nil {
		f.data = make(map[string][]*domain.Movie)
	}
	f.data[key] = movies
	f.savedTTL = ttl
	f.savedKey = key
	return nil
}

func (f *fakeSearchCache) CleanCache(ctx context.Context) error {
	if f.cleanErr != nil {
		return f.cleanErr
	}
	f.cleaned = true
	return nil
}

func TestLoadMovies(t *testing.T) {
	t.Run("invalid ranges", func(t *testing.T) {
		uc := &MovieUseCase{MovieRepo: &fakeRepo{}}
		cases := [][2]int{{0, 5}, {-1, 5}, {1, 0}, {5, 2}}
		for _, c := range cases {
			_, _, err := uc.LoadMovies(context.Background(), c[0], c[1])
			if !errors.Is(err, domain.ErrInvalidRange) {
				t.Fatalf("LoadMovies(%d, %d) err = %v, want ErrInvalidRange", c[0], c[1], err)
			}
		}
	})

	t.Run("success", func(t *testing.T) {
		expected := []*domain.Movie{
			{MovieId: 1, Title: "Solaris"},
		}
		uc := &MovieUseCase{
			MovieRepo: &fakeRepo{
				batchMovies: expected,
			},
		}
		got, errs, err := uc.LoadMovies(context.Background(), 1, 2)
		if err != nil || errs != nil || len(got) != 1 {
			t.Fatalf("unexpected result: got=%v errs=%v err=%v", got, errs, err)
		}
	})

	t.Run("repo error", func(t *testing.T) {
		uc := &MovieUseCase{
			MovieRepo: &fakeRepo{
				batchErr: errors.New("db down"),
			},
		}
		if _, _, err := uc.LoadMovies(context.Background(), 1, 2); err == nil {
			t.Fatalf("expected error, got nil")
		}
	})
}

func TestGetLastMovie(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		want := &domain.Movie{MovieId: 10, Title: "Stalker"}
		uc := &MovieUseCase{MovieRepo: &fakeRepo{lastMovie: want}}
		got, err := uc.GetLastMovie(context.Background())
		if err != nil || got.MovieId != 10 {
			t.Fatalf("got=%v, err=%v", got, err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		uc := &MovieUseCase{MovieRepo: &fakeRepo{lastErr: domain.ErrNotFound}}
		_, err := uc.GetLastMovie(context.Background())
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

func TestSynchronizeMovies(t *testing.T) {
	t.Run("syncs 6 movies including full and minimal", func(t *testing.T) {
		provider := &fakeProvider{
			movies: map[int]*domain.Movie{
				1: {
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
				2: {MovieId: 2, Title: "Stalker", Year: 1979, Director: "Andrei Tarkovsky"},
				3: {MovieId: 3, Title: "Mirror", Year: 1975, Director: "Andrei Tarkovsky"},
				4: {MovieId: 4, Title: "Nostalghia", Year: 1983, Director: "Andrei Tarkovsky"},
				5: {MovieId: 5, Title: "The Sacrifice", Year: 1986, Director: "Andrei Tarkovsky"},
				6: {MovieId: 6, Title: "Ivan's Childhood", Year: 1962, Director: "Andrei Tarkovsky"},
			},
		}
		repo := &fakeRepo{}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: repo}

		if err := uc.SynchronizeMovies(context.Background()); err != nil {
			t.Fatalf("SynchronizeMovies failed: %v", err)
		}
		if len(repo.savedMovies) != 6 {
			t.Fatalf("saved %d movies, want 6", len(repo.savedMovies))
		}
	})

	t.Run("syncs 5 movies hitting mid==right and skips failed worker item", func(t *testing.T) {
		provider := &fakeProvider{
			movies: map[int]*domain.Movie{
				1: {MovieId: 1, Title: "M1"},
				2: {MovieId: 2, Title: "M2"},
				4: {MovieId: 4, Title: "M4"},
				5: {MovieId: 5, Title: "M5"},
			},
			errs: map[int]error{
				3: errors.New("temporary glitch"),
			},
		}
		repo := &fakeRepo{}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: repo}

		if err := uc.SynchronizeMovies(context.Background()); err != nil {
			t.Fatalf("SynchronizeMovies failed: %v", err)
		}
		if len(repo.savedMovies) != 4 {
			t.Fatalf("saved %d movies, want 4", len(repo.savedMovies))
		}
	})

	t.Run("empty external catalog returns nil", func(t *testing.T) {
		uc := &MovieUseCase{MovieProvider: &fakeProvider{}, MovieRepo: &fakeRepo{}}
		if err := uc.SynchronizeMovies(context.Background()); err != nil {
			t.Fatalf("expected nil on empty catalog, got %v", err)
		}
	})

	t.Run("provider error on exponential search", func(t *testing.T) {
		provider := &fakeProvider{
			movies: map[int]*domain.Movie{1: {MovieId: 1}},
			errs:   map[int]error{2: errors.New("upstream 500")},
		}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: &fakeRepo{}}
		if err := uc.SynchronizeMovies(context.Background()); err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("provider error on binary search", func(t *testing.T) {
		provider := &fakeProvider{
			movies: map[int]*domain.Movie{
				1: {MovieId: 1},
				2: {MovieId: 2},
			},
			errs: map[int]error{3: errors.New("upstream 500")},
		}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: &fakeRepo{}}
		if err := uc.SynchronizeMovies(context.Background()); err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("save error", func(t *testing.T) {
		provider := &fakeProvider{movies: map[int]*domain.Movie{1: {MovieId: 1}}}
		repo := &fakeRepo{saveErr: errors.New("disk full")}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: repo}
		if err := uc.SynchronizeMovies(context.Background()); err == nil {
			t.Fatal("expected save error, got nil")
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		provider := &fakeProvider{movies: map[int]*domain.Movie{1: {MovieId: 1}}}
		uc := &MovieUseCase{MovieProvider: provider, MovieRepo: &fakeRepo{}}
		if err := uc.SynchronizeMovies(ctx); err == nil {
			t.Fatal("expected context canceled error, got nil")
		}
	})
}
func TestRebuildSearchIndex(t *testing.T) {
	movies := []*domain.Movie{{MovieId: 1, Title: "Solaris"}}

	t.Run("success", func(t *testing.T) {
		idx := &fakeSearchIndex{}
		cache := &fakeSearchCache{}
		uc := &MovieUseCase{
			MovieRepo:   &fakeRepo{allMovies: movies},
			SearchIndex: idx,
			SearchCache: cache,
		}
		if err := uc.RebuildSearchIndex(context.Background()); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(idx.indexed) != 1 || !cache.cleaned {
			t.Fatalf("expected index and cache clean to be called")
		}
	})

	t.Run("repo error", func(t *testing.T) {
		uc := &MovieUseCase{MovieRepo: &fakeRepo{allErr: errors.New("db err")}}
		if err := uc.RebuildSearchIndex(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("index error", func(t *testing.T) {
		uc := &MovieUseCase{
			MovieRepo:   &fakeRepo{allMovies: movies},
			SearchIndex: &fakeSearchIndex{indexErr: errors.New("redis err")},
		}
		if err := uc.RebuildSearchIndex(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("clean cache error", func(t *testing.T) {
		uc := &MovieUseCase{
			MovieRepo:   &fakeRepo{allMovies: movies},
			SearchIndex: &fakeSearchIndex{},
			SearchCache: &fakeSearchCache{cleanErr: errors.New("redis err")},
		}
		if err := uc.RebuildSearchIndex(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestSearchMovies(t *testing.T) {
	solaris := &domain.Movie{MovieId: 1, Title: "Solaris", Director: "Andrei Tarkovsky"}

	t.Run("empty query", func(t *testing.T) {
		uc := &MovieUseCase{}
		if _, err := uc.SearchMovies(context.Background(), "   "); !errors.Is(err, domain.ErrEmptyQuery) {
			t.Fatalf("expected ErrEmptyQuery, got %v", err)
		}
	})

	t.Run("punctuation only query", func(t *testing.T) {
		uc := &MovieUseCase{SearchCache: &fakeSearchCache{}}
		if _, err := uc.SearchMovies(context.Background(), "!!!"); !errors.Is(err, domain.ErrEmptyQuery) {
			t.Fatalf("expected ErrEmptyQuery, got %v", err)
		}
	})

	t.Run("cache hit skips index and repo", func(t *testing.T) {
		cache := &fakeSearchCache{data: map[string][]*domain.Movie{"solaris": {solaris}}}
		uc := &MovieUseCase{SearchCache: cache}
		got, err := uc.SearchMovies(context.Background(), "  Solaris ")
		if err != nil || len(got) != 1 || got[0].Title != "Solaris" {
			t.Fatalf("got=%v err=%v", got, err)
		}
	})

	t.Run("cache get error", func(t *testing.T) {
		uc := &MovieUseCase{SearchCache: &fakeSearchCache{getErr: errors.New("redis down")}}
		if _, err := uc.SearchMovies(context.Background(), "Solaris"); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("cache miss searches index, loads from repo and caches", func(t *testing.T) {
		idx := &fakeSearchIndex{searchIDs: []int{1}}
		repo := &fakeRepo{byIDsMovies: []*domain.Movie{solaris}}
		cache := &fakeSearchCache{}
		uc := &MovieUseCase{MovieRepo: repo, SearchIndex: idx, SearchCache: cache}

		got, err := uc.SearchMovies(context.Background(), "  Solaris Tarkovsky ")
		if err != nil || len(got) != 1 {
			t.Fatalf("got=%v err=%v", got, err)
		}
		if cache.savedKey != "solaris tarkovsky" || cache.savedTTL != time.Hour {
			t.Fatalf("unexpected cache save: key=%q ttl=%v", cache.savedKey, cache.savedTTL)
		}
	})

	t.Run("index error", func(t *testing.T) {
		uc := &MovieUseCase{
			SearchCache: &fakeSearchCache{},
			SearchIndex: &fakeSearchIndex{searchErr: errors.New("index err")},
		}
		if _, err := uc.SearchMovies(context.Background(), "Solaris"); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("repo error", func(t *testing.T) {
		uc := &MovieUseCase{
			SearchCache: &fakeSearchCache{},
			SearchIndex: &fakeSearchIndex{searchIDs: []int{1}},
			MovieRepo:   &fakeRepo{byIDsErr: errors.New("db err")},
		}
		if _, err := uc.SearchMovies(context.Background(), "Solaris"); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("cache save error", func(t *testing.T) {
		uc := &MovieUseCase{
			SearchCache: &fakeSearchCache{saveErr: errors.New("redis write err")},
			SearchIndex: &fakeSearchIndex{searchIDs: []int{1}},
			MovieRepo:   &fakeRepo{byIDsMovies: []*domain.Movie{solaris}},
		}
		if _, err := uc.SearchMovies(context.Background(), "Solaris"); err == nil {
			t.Fatal("expected error")
		}
	})
}
