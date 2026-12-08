package adapter

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	domain "task3-http-grpc/internal/domain"
)

const movieColumns = "id, title, year, director, genre, duration_minutes, wikidata_id, poster_image_url, rating"

type pgxPool interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Begin(ctx context.Context) (pgx.Tx, error)
}

type PostgresMovieRepository struct {
	pool pgxPool
}

func NewPostgresMovieRepository(pool pgxPool) *PostgresMovieRepository {
	return &PostgresMovieRepository{pool: pool}
}

func scanMovie(row pgx.Row) (*domain.Movie, error) {
	var movie domain.Movie
	err := row.Scan(&movie.MovieId,
		&movie.Title,
		&movie.Year,
		&movie.Director,
		&movie.Genre,
		&movie.DurationMinutes,
		&movie.WikidataID,
		&movie.PosterImageURL,
		&movie.Rating)
	if err != nil {
		return nil, err
	}
	return &movie, nil
}

func scanMovies(rows pgx.Rows) ([]*domain.Movie, error) {
	var movies []*domain.Movie
	for rows.Next() {
		movie, err := scanMovie(rows)
		if err != nil {
			return nil, err
		}
		movies = append(movies, movie)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return movies, nil
}

func (r *PostgresMovieRepository) GetLastMovie(ctx context.Context) (*domain.Movie, error) {
	row := r.pool.QueryRow(ctx, "SELECT "+movieColumns+" FROM movies ORDER BY id DESC LIMIT 1")
	movie, err := scanMovie(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return movie, nil
}

func (r *PostgresMovieRepository) GetMoviesBatch(ctx context.Context, from int, to int) ([]*domain.Movie, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+movieColumns+" FROM movies WHERE id BETWEEN $1 AND $2 ORDER BY id", from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var movies []*domain.Movie

	for rows.Next() {
		movie, err := scanMovie(rows)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, domain.ErrNotFound
			}
			return nil, err
		}
		movies = append(movies, movie)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return movies, nil
}

func (r *PostgresMovieRepository) SaveMovies(ctx context.Context, movies []*domain.Movie) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	const upsertQuery = `
	INSERT INTO movies (id, title, year, director, genre, duration_minutes, wikidata_id, poster_image_url, rating)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	ON CONFLICT (id) DO UPDATE SET
	title = EXCLUDED.title,
	year = EXCLUDED.year,
	director = EXCLUDED.director,
	genre = EXCLUDED.genre,
	duration_minutes = EXCLUDED.duration_minutes,
	wikidata_id = EXCLUDED.wikidata_id,
	poster_image_url = EXCLUDED.poster_image_url,
	rating = EXCLUDED.rating;
	`
	for _, movie := range movies {
		_, err := tx.Exec(ctx, upsertQuery,
			movie.MovieId,
			movie.Title,
			movie.Year,
			movie.Director,
			movie.Genre,
			movie.DurationMinutes,
			movie.WikidataID,
			movie.PosterImageURL,
			movie.Rating)

		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (r *PostgresMovieRepository) GetAllMovies(ctx context.Context) ([]*domain.Movie, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+movieColumns+" FROM movies ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	movies, err := scanMovies(rows)
	if err != nil {
		return nil, err
	}
	return movies, nil
}

func (r *PostgresMovieRepository) GetMovieByIDs(ctx context.Context, movieIDs []int) ([]*domain.Movie, error) {
	movies := make([]*domain.Movie, 0, len(movieIDs))
	if len(movieIDs) == 0 {
		return movies, nil
	}

	rows, err := r.pool.Query(ctx, "SELECT "+movieColumns+" FROM movies WHERE id = ANY($1) ORDER BY id", movieIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	movies, err = scanMovies(rows)
	if err != nil {
		return nil, err
	}

	return movies, nil
}
