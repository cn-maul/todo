package httpapi

import (
	"net/http"

	"github.com/cn-maul/todo/internal/settings"
)

func (s *Server) getLLMSettings(w http.ResponseWriter, r *http.Request) {
	pub, err := s.llm.Get(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pub)
}

func (s *Server) updateLLMSettings(w http.ResponseWriter, r *http.Request) {
	var in settings.SaveInput
	if err := decodeBody(w, r, &in); err != nil {
		return
	}
	pub, err := s.llm.Save(r.Context(), in)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pub)
}

func (s *Server) testLLMSettings(w http.ResponseWriter, r *http.Request) {
	result, err := s.llm.Test(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) clearLLMSettings(w http.ResponseWriter, r *http.Request) {
	if err := s.llm.Clear(r.Context()); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
