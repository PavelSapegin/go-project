package http

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"

	"task3-http-grpc/internal/domain"
)

//go:embed templates/*.html
var templatesFS embed.FS

func parseTemplates() *template.Template {
	return template.Must(template.ParseFS(templatesFS, "templates/*.html"))
}

type movieView struct {
	MovieId        int
	Title          string
	Year           int
	Director       string
	Genre          string
	Duration       string
	WikidataID     string
	PosterImageURL string
	Rating         string
}

type resultsPageData struct {
	Query  string
	Movies []movieView
}

func toMovieView(movie *domain.Movie) movieView {
	view := movieView{
		MovieId:  movie.MovieId,
		Title:    movie.Title,
		Year:     movie.Year,
		Director: movie.Director,
	}
	if movie.Genre != nil {
		view.Genre = *movie.Genre
	}
	if movie.DurationMinutes != nil {
		view.Duration = fmt.Sprintf("%d minutes", *movie.DurationMinutes)
	}
	if movie.WikidataID != nil {
		view.WikidataID = *movie.WikidataID
	}
	if movie.PosterImageURL != nil {
		view.PosterImageURL = *movie.PosterImageURL
	}
	if movie.Rating != nil {
		view.Rating = fmt.Sprintf("%.1f", *movie.Rating)
	}
	return view
}

func (h *MovieHandler) renderTemplate(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := h.templates.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = buf.WriteTo(w)
}

func (h *MovieHandler) SearchPage(w http.ResponseWriter, r *http.Request) {
	h.renderTemplate(w, "index.html", nil)
}

func (h *MovieHandler) SearchResultsPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	movies, err := h.Provider.SearchMovies(r.Context(), query)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if errors.Is(err, domain.ErrEmptyQuery) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}
		http.Error(w, fmt.Sprintf("Error searhing movies: %v", err), http.StatusInternalServerError)
		return
	}

	views := make([]movieView, len(movies))
	for i, movie := range movies {
		views[i] = toMovieView(movie)
	}
	h.renderTemplate(w, "results.html", resultsPageData{
		Query:  query,
		Movies: views,
	})
}
