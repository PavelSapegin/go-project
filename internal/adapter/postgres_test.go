package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"task3-http-grpc/internal/domain"
)

func copyMovieToDest(m *domain.Movie, dest []any) error {
	*(dest[0].(*int)) = m.MovieId
	*(dest[1].(*string)) = m.Title
	*(dest[2].(*int)) = m.Year
	*(dest[3].(*string)) = m.Director
	*(dest[4].(**string)) = m.Genre
	*(dest[5].(**int)) = m.DurationMinutes
	*(dest[6].(**string)) = m.WikidataID
	*(dest[7].(**string)) = m.PosterImageURL
	*(dest[8].(**float64)) = m.Rating
	return nil
}

type fakeRow struct {
	movie *domain.Movie
	err   error
}

func (r *fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	return copyMovieToDest(r.movie, dest)
}

type fakeRows struct {
	pgx.Rows
	movies  []*domain.Movie
	idx     int
	scanErr error
	rowsErr error
	closed  bool
}

func (r *fakeRows) Next() bool {
	if r.idx < len(r.movies) {
		r.idx++
		return true
	}
	return false
}

func (r *fakeRows) Scan(dest ...any) error {
	if r.scanErr != nil {
		return r.scanErr
	}
	return copyMovieToDest(r.movies[r.idx-1], dest)
}

func (r *fakeRows) Err() error { return r.rowsErr }
func (r *fakeRows) Close()     { r.closed = true }

type fakeTx struct {
	pgx.Tx
	execSQLs   []string
	execArgs   [][]any
	execErr    error
	commitErr  error
	committed  bool
	rolledBack bool
}

func (t *fakeTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	t.execSQLs = append(t.execSQLs, sql)
	t.execArgs = append(t.execArgs, args)
	if t.execErr != nil {
		return pgconn.CommandTag{}, t.execErr
	}
	return pgconn.CommandTag{}, nil
}

func (t *fakeTx) Commit(ctx context.Context) error {
	if t.commitErr != nil {
		return t.commitErr
	}
	t.committed = true
	return nil
}

func (t *fakeTx) Rollback(ctx context.Context) error {
	t.rolledBack = true
	return nil
}

type fakePool struct {
	row      pgx.Row
	rows     pgx.Rows
	queryErr error
	tx       pgx.Tx
	beginErr error
	called   bool
}

func (p *fakePool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	p.called = true
	return p.row
}

func (p *fakePool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	p.called = true
	if p.queryErr != nil {
		return nil, p.queryErr
	}
	return p.rows, nil
}

func (p *fakePool) Begin(ctx context.Context) (pgx.Tx, error) {
	p.called = true
	if p.beginErr != nil {
		return nil, p.beginErr
	}
	return p.tx, nil
}

func TestPostgresMovieRepository_GetLastMovie(t *testing.T) {
	genre := "Drama"
	m := &domain.Movie{MovieId: 5, Title: "Mirror", Year: 1975, Director: "Andrei Tarkovsky", Genre: &genre}

	t.Run("success", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{row: &fakeRow{movie: m}})
		got, err := repo.GetLastMovie(context.Background())
		if err != nil || got.MovieId != 5 || got.Genre == nil || *got.Genre != "Drama" {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	})

	t.Run("no rows maps to ErrNotFound", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{row: &fakeRow{err: pgx.ErrNoRows}})
		_, err := repo.GetLastMovie(context.Background())
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("other db error", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{row: &fakeRow{err: errors.New("conn lost")}})
		if _, err := repo.GetLastMovie(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestPostgresMovieRepository_SelectQueries(t *testing.T) {
	genre := "Sci-Fi"
	dur := 167
	wiki := "Q125772"
	poster := "https://example.com/p.jpg"
	rating := 8.8
	sample := []*domain.Movie{
		{
			MovieId:         1,
			Title:           "Solaris",
			Year:            1972,
			Director:        "Andrei Tarkovsky",
			Genre:           &genre,
			DurationMinutes: &dur,
			WikidataID:      &wiki,
			PosterImageURL:  &poster,
			Rating:          &rating,
		},
		{MovieId: 2, Title: "Minimal", Year: 1990, Director: "Someone"},
	}

	t.Run("GetMoviesBatch success", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{rows: &fakeRows{movies: sample}})
		got, err := repo.GetMoviesBatch(context.Background(), 1, 2)
		if err != nil || len(got) != 2 || got[0].Rating == nil || *got[0].Rating != 8.8 || got[1].Genre != nil {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	})

	t.Run("GetMoviesBatch query/scan/rows errors", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{queryErr: errors.New("query err")})
		if _, err := repo.GetMoviesBatch(context.Background(), 1, 2); err == nil {
			t.Fatal("expected query error")
		}

		repo = NewPostgresMovieRepository(&fakePool{rows: &fakeRows{movies: sample, scanErr: errors.New("scan err")}})
		if _, err := repo.GetMoviesBatch(context.Background(), 1, 2); err == nil {
			t.Fatal("expected scan error")
		}

		repo = NewPostgresMovieRepository(&fakePool{rows: &fakeRows{movies: sample, rowsErr: errors.New("rows err")}})
		if _, err := repo.GetMoviesBatch(context.Background(), 1, 2); err == nil {
			t.Fatal("expected rows error")
		}
	})

	t.Run("GetAllMovies success and error", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{rows: &fakeRows{movies: sample}})
		got, err := repo.GetAllMovies(context.Background())
		if err != nil || len(got) != 2 {
			t.Fatalf("got=%v err=%v", got, err)
		}

		repo = NewPostgresMovieRepository(&fakePool{queryErr: errors.New("db err")})
		if _, err := repo.GetAllMovies(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("GetMovieByIDs empty, success and error", func(t *testing.T) {
		pool := &fakePool{}
		repo := NewPostgresMovieRepository(pool)
		got, err := repo.GetMovieByIDs(context.Background(), nil)
		if err != nil || len(got) != 0 || pool.called {
			t.Fatalf("empty IDs should not hit DB: got=%v err=%v called=%v", got, err, pool.called)
		}

		repo = NewPostgresMovieRepository(&fakePool{rows: &fakeRows{movies: sample[:1]}})
		got, err = repo.GetMovieByIDs(context.Background(), []int{1})
		if err != nil || len(got) != 1 {
			t.Fatalf("got=%v err=%v", got, err)
		}

		repo = NewPostgresMovieRepository(&fakePool{queryErr: errors.New("db err")})
		if _, err := repo.GetMovieByIDs(context.Background(), []int{1}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestPostgresMovieRepository_SaveMovies(t *testing.T) {
	genre := "Sci-Fi"
	movies := []*domain.Movie{
		{MovieId: 1, Title: "Solaris", Year: 1972, Director: "Andrei Tarkovsky", Genre: &genre},
		{MovieId: 2, Title: "No Extras", Year: 1979, Director: "Andrei Tarkovsky"},
	}

	t.Run("upserts all movies and commits", func(t *testing.T) {
		tx := &fakeTx{}
		repo := NewPostgresMovieRepository(&fakePool{tx: tx})
		if err := repo.SaveMovies(context.Background(), movies); err != nil {
			t.Fatalf("SaveMovies failed: %v", err)
		}
		if !tx.committed || len(tx.execSQLs) != 2 {
			t.Fatalf("expected commit and 2 execs, got committed=%v execs=%d", tx.committed, len(tx.execSQLs))
		}
		if !strings.Contains(tx.execSQLs[0], "ON CONFLICT (id) DO UPDATE") {
			t.Fatalf("expected UPSERT query, got: %s", tx.execSQLs[0])
		}
		if len(tx.execArgs[1]) != 9 || tx.execArgs[1][4] != (*string)(nil) {
			t.Fatalf("expected nil optional arg for minimal movie, got %#v", tx.execArgs[1])
		}
	})

	t.Run("begin error", func(t *testing.T) {
		repo := NewPostgresMovieRepository(&fakePool{beginErr: errors.New("begin err")})
		if err := repo.SaveMovies(context.Background(), movies); err == nil {
			t.Fatal("expected begin error")
		}
	})

	t.Run("exec error triggers rollback", func(t *testing.T) {
		tx := &fakeTx{execErr: errors.New("constraint")}
		repo := NewPostgresMovieRepository(&fakePool{tx: tx})
		if err := repo.SaveMovies(context.Background(), movies); err == nil {
			t.Fatal("expected exec error")
		}
		if !tx.rolledBack || tx.committed {
			t.Fatal("expected rollback without commit")
		}
	})

	t.Run("commit error", func(t *testing.T) {
		tx := &fakeTx{commitErr: errors.New("commit failed")}
		repo := NewPostgresMovieRepository(&fakePool{tx: tx})
		if err := repo.SaveMovies(context.Background(), movies); err == nil {
			t.Fatal("expected commit error")
		}
	})
}
