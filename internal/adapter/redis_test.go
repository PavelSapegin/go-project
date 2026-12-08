package adapter

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"

	"task3-http-grpc/internal/domain"
)

func setupMiniRedis(t *testing.T) (*miniredis.Miniredis, *RedisMovieRepository) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return mr, NewRedisMovieRepository(client)
}

func TestRedisMovieRepository_IndexAndSearch(t *testing.T) {
	mr, repo := setupMiniRedis(t)
	ctx := context.Background()

	if err := repo.IndexMovies(ctx, nil); err != nil {
		t.Fatalf("empty IndexMovies failed: %v", err)
	}

	movies := []*domain.Movie{
		{MovieId: 1, Title: "Solaris", Director: "Andrei Tarkovsky"},
		{MovieId: 2, Title: "Stalker", Director: "Andrei Tarkovsky"},
		{MovieId: 3, Title: "Solaris", Director: "Steven Soderbergh"},
	}

	if err := repo.IndexMovies(ctx, movies); err != nil {
		t.Fatalf("IndexMovies failed: %v", err)
	}
	// Повторная индексация идемпотентна
	if err := repo.IndexMovies(ctx, movies); err != nil {
		t.Fatalf("second IndexMovies failed: %v", err)
	}

	ids, err := repo.SearchIDsByWords(ctx, nil)
	if err != nil || len(ids) != 0 {
		t.Fatalf("empty keywords got ids=%v err=%v", ids, err)
	}

	ids, err = repo.SearchIDsByWords(ctx, []string{"solaris"})
	if err != nil {
		t.Fatalf("SearchIDsByWords failed: %v", err)
	}
	sort.Ints(ids)
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 3 {
		t.Fatalf("got ids=%v, want [1 3]", ids)
	}

	// Пересечение AND: Solaris + Tarkovsky -> только ID 1
	ids, err = repo.SearchIDsByWords(ctx, []string{"solaris", "tarkovsky"})
	if err != nil {
		t.Fatalf("AND search failed: %v", err)
	}
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("got ids=%v, want [1]", ids)
	}

	// Некорректный ID в множестве Redis
	_, _ = mr.SetAdd(indexPrefix+"broken", "not-an-int")
	if _, err := repo.SearchIDsByWords(ctx, []string{"broken"}); err == nil {
		t.Fatal("expected strconv error for invalid member")
	}

	// Ошибка при недоступном Redis
	mr.Close()
	if _, err := repo.SearchIDsByWords(ctx, []string{"solaris"}); err == nil {
		t.Fatal("expected error after redis close")
	}
}

func TestRedisMovieRepository_CacheAndClean(t *testing.T) {
	mr, repo := setupMiniRedis(t)
	ctx := context.Background()

	_, err := repo.GetSearchResult(ctx, "solaris")
	if !errors.Is(err, domain.ErrCacheMiss) {
		t.Fatalf("expected ErrCacheMiss, got %v", err)
	}

	genre := "Sci-Fi"
	rating := 8.7
	movies := []*domain.Movie{
		{
			MovieId:  1,
			Title:    "Solaris",
			Year:     1972,
			Director: "Andrei Tarkovsky",
			Genre:    &genre,
			Rating:   &rating,
		},
	}

	if err := repo.SaveSearchResult(ctx, "solaris", movies, time.Hour); err != nil {
		t.Fatalf("SaveSearchResult failed: %v", err)
	}
	if err := repo.SaveSearchResult(ctx, "empty", nil, time.Hour); err != nil {
		t.Fatalf("SaveSearchResult nil failed: %v", err)
	}

	got, err := repo.GetSearchResult(ctx, "solaris")
	if err != nil || len(got) != 1 || got[0].Title != "Solaris" || got[0].Genre == nil || *got[0].Genre != "Sci-Fi" {
		t.Fatalf("unexpected cached result: %+v, err=%v", got, err)
	}
	if ttl := mr.TTL(cachePrefix + "solaris"); ttl <= 0 {
		t.Fatalf("expected positive TTL, got %v", ttl)
	}

	// Некорректный JSON в кэше
	_ = mr.Set(cachePrefix+"corrupt", "{bad-json")
	if _, err := repo.GetSearchResult(ctx, "corrupt"); err == nil {
		t.Fatal("expected unmarshal error")
	}

	// CleanCache удаляет только cache:search:*, индекс остаётся нетронутым
	if err := repo.IndexMovies(ctx, movies); err != nil {
		t.Fatalf("IndexMovies failed: %v", err)
	}
	if err := repo.CleanCache(ctx); err != nil {
		t.Fatalf("CleanCache failed: %v", err)
	}
	if mr.Exists(cachePrefix + "solaris") {
		t.Fatal("expected cache key to be deleted")
	}
	if !mr.Exists(indexPrefix + "solaris") {
		t.Fatal("expected index key to remain after CleanCache")
	}

	// Ошибки при закрытом Redis
	mr.Close()
	if _, err := repo.GetSearchResult(ctx, "solaris"); err == nil {
		t.Fatal("expected GetSearchResult error")
	}
	if err := repo.SaveSearchResult(ctx, "solaris", movies, time.Hour); err == nil {
		t.Fatal("expected SaveSearchResult error")
	}
	if err := repo.CleanCache(ctx); err == nil {
		t.Fatal("expected CleanCache error")
	}
}
