package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"task3-http-grpc/internal/domain"
)

type MovieResponse struct {
	MovieId         int      `json:"id"`
	Title           string   `json:"title"`
	Year            int      `json:"year"`
	Director        string   `json:"director"`
	Genre           *string  `json:"genre,omitempty"`
	DurationMinutes *int     `json:"duration_minutes,omitempty"`
	WikiDataID      *string  `json:"wikidata_id,omitempty"`
	PosterImageURL  *string  `json:"poster_image_url,omitempty"`
	Rating          *float64 `json:"rating,omitempty"`
}

type LoadMoviesResponse struct {
	Movie  []*MovieResponse `json:"movies"`
	Errors map[int]string   `json:"errors"`
}

type ErrorResponse struct {
	Error string `json:"message"`
}

type MovieHandler struct {
	Provider  domain.MovieUseCase
	templates *template.Template
}

func NewMovieHandler(provider domain.MovieUseCase) *MovieHandler {
	return &MovieHandler{
		Provider:  provider,
		templates: parseTemplates(),
	}
}

func (h *MovieHandler) respondJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func toMovieResponse(movie *domain.Movie) *MovieResponse {
	if movie == nil {
		return nil
	}
	return &MovieResponse{
		MovieId:         movie.MovieId,
		Title:           movie.Title,
		Year:            movie.Year,
		Director:        movie.Director,
		Genre:           movie.Genre,
		DurationMinutes: movie.DurationMinutes,
		WikiDataID:      movie.WikidataID,
		PosterImageURL:  movie.PosterImageURL,
		Rating:          movie.Rating,
	}
}

// GetMovieFromTo handles the GET /load-movies endpoint to fetch movies from a specified range.
// @Summary Get movies from a specified range
// @Description Fetches movies from the external service based on the provided 'from' and 'to' query parameters.
// @Produce json
// @Param from query int true "Starting movie ID"
// @Param to query int true "Ending movie ID"
// @Success 200 {object} LoadMoviesResponse "List of fetched movies along with any partial errors"
// @Failure 400 {string} string "Missing or invalid 'from' or 'to' parameter"
// @Failure 500 {string} string "Internal server error"
// @Failure 504 {string} string "Request to external service timed out"
// @Router /load-movies [get]
func (h *MovieHandler) GetMovieFromTo(w http.ResponseWriter, r *http.Request) {

	fromStr := strings.TrimSpace(r.URL.Query().Get("from"))
	toStr := strings.TrimSpace(r.URL.Query().Get("to"))

	if fromStr == "" || toStr == "" {
		http.Error(w, "Missing 'from' or 'to' parameter", http.StatusBadRequest)
		return
	}

	from, err := strconv.Atoi(fromStr)
	if err != nil {
		http.Error(w, "Invalid 'from' parameter", http.StatusBadRequest)
		return
	}

	to, err := strconv.Atoi(toStr)
	if err != nil {
		http.Error(w, "Invalid 'to' parameter", http.StatusBadRequest)
		return
	}

	movies, _, err := h.Provider.LoadMovies(r.Context(), from, to)
	if err != nil {

		if errors.Is(err, context.Canceled) {
			return
		}

		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "Request to external service timed out", http.StatusGatewayTimeout)
			return
		}

		if errors.Is(err, domain.ErrInvalidRange) {
			http.Error(w, "Invalid range: 'from' and 'to' must be positive integers, and 'from' must be less than or equal to 'to'", http.StatusBadRequest)
			return
		}

		if errors.Is(err, domain.ErrNotFound) {
			http.Error(w, "No movies found", http.StatusNotFound)
			return
		}

		http.Error(w, fmt.Sprintf("Error fetching movies: %v", err), http.StatusInternalServerError)
		return
	}
	if movies == nil {
		movies = []*domain.Movie{}
	}

	movieResponses := make([]*MovieResponse, len(movies))
	for i, movie := range movies {
		movieResponses[i] = toMovieResponse(movie)
	}

	h.respondJSON(w, http.StatusOK, movieResponses)
}

// @Summary Get the last movie
// @Description Fetches the last movie from the external service.
// @Produce json
// @Success 200 {object} MovieResponse "Last movie details"
// @Failure 404 {string} string "No movies found"
// @Failure 502 {object} ErrorResponse "External service error"
// @Failure 504 {string} string "Request to external service timed out"
// @Router /last-movie [get]
func (h *MovieHandler) GetLastMovie(w http.ResponseWriter, r *http.Request) {
	lastMovie, err := h.Provider.GetLastMovie(r.Context())
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if errors.Is(err, domain.ErrNotFound) {
			http.Error(w, "No movies found", http.StatusNotFound)
			return
		}

		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "Request to external service timed out", http.StatusGatewayTimeout)
			return
		}
		h.respondJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("Error fetching last movie: %v", err)})
		return
	}
	h.respondJSON(w, http.StatusOK, toMovieResponse(lastMovie))
}

// @Summary Search movies
// @Description Searches for movies based on the provided query parameter 'q'.
// @Produce json
// @Param q query string true "Search query"
// @Success 200 {array} MovieResponse "List of matching movies"
// @Failure 400 {string} string "Search query cannot be empty"
// @Failure 500 {string} string "Internal server error"
// @Router /search [get]
func (h *MovieHandler) SearchMovies(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	movies, err := h.Provider.SearchMovies(r.Context(), query)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if errors.Is(err, domain.ErrEmptyQuery) {
			http.Error(w, "Search query cannot be empty", http.StatusBadRequest)
			return
		}
		http.Error(w, fmt.Sprintf("Error searching movies: %v", err), http.StatusInternalServerError)
		return
	}

	movieResponses := make([]*MovieResponse, len(movies))
	for i, movie := range movies {
		movieResponses[i] = toMovieResponse(movie)
	}

	h.respondJSON(w, http.StatusOK, movieResponses)
}
