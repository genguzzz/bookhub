package api

// /api/ai/*: the assistant (docs/AI.md). Chats and memory belong to the calling user.

import (
	"net/http"

	"bookhub/internal/ai"
	"bookhub/internal/model"
)

func (s *Server) aiChat(w http.ResponseWriter, r *http.Request) {
	var a ai.Ask
	if err := decode(r, &a); err != nil {
		writeError(w, r, err)
		return
	}
	run, err := s.AI.Start(r.Context(), principal(r), a)
	if err != nil {
		writeError(w, r, err)
		return
	}
	ai.Serve(w, r, run)
}

func (s *Server) aiChats(r *http.Request) (any, error) { return s.AI.Chats(r.Context(), uid(r)) }

func (s *Server) aiChatGet(r *http.Request, id int64) (any, error) { return s.AI.Chat(r.Context(), uid(r), id) }

// aiChatStream re-attaches to a running turn (replayed from its start); `idle` when nothing runs.
func (s *Server) aiChatStream(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	ai.Serve(w, r, s.AI.Running(uid(r), id))
}

func (s *Server) aiChatStop(r *http.Request, id int64) (any, error) {
	return map[string]bool{"stopped": s.AI.Stop(uid(r), id)}, nil
}

func (s *Server) aiChatDelete(r *http.Request, id int64) (any, error) {
	return nil, s.AI.DeleteChat(r.Context(), uid(r), id)
}

func (s *Server) aiNotes(r *http.Request) (any, error) { return s.AI.Memories(r.Context(), uid(r)) }

func (s *Server) aiNoteAdd(r *http.Request) (any, error) {
	var b struct {
		Text string `json:"text"`
		Kind string `json:"kind"`
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if len([]rune(b.Text)) > 300 {
		return nil, model.Errorf(model.CodeBadRequest, "最多 300 字")
	}
	return s.AI.AddNote(r.Context(), uid(r), b.Text, b.Kind)
}

func (s *Server) aiNoteDelete(r *http.Request, id int64) (any, error) {
	return nil, s.AI.Forget(r.Context(), uid(r), id)
}

func (s *Server) aiOptions(r *http.Request) (any, error) { return s.AI.Options(r.Context()), nil }

func (s *Server) aiStatus(r *http.Request) (any, error) { return s.AI.Status(r.Context()), nil }
