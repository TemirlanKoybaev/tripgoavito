package create

import (
	"net/http"

	"github.com/TemirlanKoybaev/tripgoavito.git/api"
	"github.com/TemirlanKoybaev/tripgoavito.git/internal/http/response"
)

type Handler struct {
	usecase usecase
}

func New(u usecase) *Handler {
	return &Handler{usecase: u}
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request, _ api.CreateTripParams) error {
	body, err := decode(w, r)
	if err != nil {
		return err
	}

	t, err := h.usecase.Create(r.Context(), createInput(body))
	if err != nil {
		return err
	}

	w.Header().Set("Location", "/api/v1/trips/"+t.ID.String())
	return response.JSON(w, http.StatusCreated, response.Trip(t))
}
