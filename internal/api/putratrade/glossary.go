package putratrade

import (
	"net/http"
	"time"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/response"
	"putra-trade/internal/store"
)

// glossaryHandler serves the Phase 1 education glossary endpoints.
type glossaryHandler struct {
	manager glossaryManager
}

// newGlossaryHandler returns a new glossary handler wired to the manager.
func newGlossaryHandler(m glossaryManager) glossaryHandler {
	return glossaryHandler{manager: m}
}

// glossaryTermResponse is the unexported Phase 1 glossary term DTO.
type glossaryTermResponse struct {
	Key                 string    `json:"key"`
	Title               string    `json:"title"`
	Category            string    `json:"category"`
	BeginnerDescription string    `json:"beginner_description"`
	HowToRead           *string   `json:"how_to_read"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// glossaryListResponse is the unexported Phase 1 glossary list DTO.
type glossaryListResponse struct {
	Items      []glossaryTermResponse `json:"items"`
	NextCursor *string                `json:"next_cursor"`
}

// List handles GET /api/v1/glossary.
func (h glossaryHandler) List(w http.ResponseWriter, r *http.Request) {
	terms, err := h.manager.ListTerms(r.Context())
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, glossaryListResponse{Items: toGlossaryTermResponses(terms), NextCursor: nil})
}

// GetTerm handles GET /api/v1/glossary/{key}.
func (h glossaryHandler) GetTerm(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")

	term, err := h.manager.GetTerm(r.Context(), key)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newGlossaryTermResponse(term))
}

// newGlossaryTermResponse converts a store glossary term into the glossary DTO.
func newGlossaryTermResponse(t store.GlossaryTerm) glossaryTermResponse {
	return glossaryTermResponse{
		Key:                 t.Key,
		Title:               t.Title,
		Category:            t.Category,
		BeginnerDescription: t.BeginnerDescription,
		HowToRead:           t.HowToRead,
		CreatedAt:           t.CreatedAt,
		UpdatedAt:           t.UpdatedAt,
	}
}

// toGlossaryTermResponses normalizes nil slices into empty slices.
func toGlossaryTermResponses(terms []store.GlossaryTerm) []glossaryTermResponse {
	out := make([]glossaryTermResponse, 0, len(terms))
	for _, t := range terms {
		out = append(out, newGlossaryTermResponse(t))
	}
	return out
}
