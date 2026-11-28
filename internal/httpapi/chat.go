package httpapi

import "net/http"

func (s *Server) listChatSessions(w http.ResponseWriter, r *http.Request) {
	items, err := s.chat.ListSessions(r.Context(), 100)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createChatSession(w http.ResponseWriter, r *http.Request) {
	se, err := s.chat.CreateSession(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, se)
}

func (s *Server) deleteChatSession(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.chat.DeleteSession(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listChatMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := s.chat.ListMessages(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) sendChatMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		return
	}
	reply, actions, err := s.chat.Send(r.Context(), id, in.Content)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reply": reply, "actions": actions})
}
