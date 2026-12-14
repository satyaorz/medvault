package api

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"medvault/internal/store"
)

func (s *Server) askRecords(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Question string   `json:"question"`
		History  []string `json:"history"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if len(in.History) > 4 {
		writeValidation(w, map[string]string{"history": "include up to four previous questions"})
		return
	}
	for i, text := range in.History {
		text = strings.TrimSpace(text)
		if text == "" || utf8.RuneCountInString(text) > 500 {
			writeValidation(w, map[string]string{"history": "previous questions must have 1 to 500 characters"})
			return
		}
		in.History[i] = text
	}

	// Stay within the frontend proxy's 60-second timeout, including model startup.
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	uid, pid := userID(r), chi.URLParam(r, "profileID")
	lookup := func(question string, history ...string) (*store.CopilotAnswer, error) {
		readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return s.Store.AskRecords(readCtx, uid, pid, question, history...)
	}

	// Verify profile ownership and prepare a record-search fallback before calling AI.
	question := strings.TrimSpace(in.Question)
	out, err := lookup(question, in.History...)
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	response := struct {
		*store.CopilotAnswer
		Model string `json:"model,omitempty"`
	}{CopilotAnswer: out}

	if s.Copilot != nil && !response.RecordAnswer {
		var searchQuestion string
		if !response.PrescriptionIssuers && len(response.Evidence) == 0 && len(in.History) > 0 {
			resolved, err := s.Copilot.RewriteCopilotQuestion(ctx, question, in.History)
			if err == nil && resolved.Text != "" && resolved.Text != question {
				contextual, err := lookup(resolved.Text)
				if err == nil && (contextual.PrescriptionIssuers || len(contextual.Evidence) > 0 || len(response.Evidence) == 0) {
					searchQuestion = resolved.Text
					response.CopilotAnswer = contextual
				}
			}
		}
		if response.RecordAnswer {
			writeJSON(w, http.StatusOK, response)
			return
		}
		if response.PrescriptionIssuers {
			if len(response.Evidence) == 0 {
				writeJSON(w, http.StatusOK, response)
				return
			}
			question = "Which facilities issued the prescriptions in this profile?"
		}
		lines := make([]string, 0, len(response.Evidence))
		for _, item := range response.Evidence {
			parts := []string{item.Label, item.Detail}
			if !response.PrescriptionIssuers {
				for _, source := range item.Sources {
					parts = append(parts, "Document: "+source.Title+" · "+source.Date)
					if source.Quote != "" {
						parts = append(parts, "Quote: "+source.Quote)
					}
				}
			}
			line := []rune(strings.TrimSpace(strings.Join(parts, "\n")))
			lines = append(lines, string(line[:min(700, len(line))]))
		}
		reply, err := s.Copilot.AnswerCopilotQuestion(ctx, question, searchQuestion, lines)
		if err == nil && reply.Text != "" && reply.Model != "" &&
			(!response.PrescriptionIssuers || mentionsIssuers(reply.Text, response.Evidence)) {
			response.Answer = reply.Text
			response.Model = reply.Model
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func mentionsIssuers(answer string, evidence []store.CopilotEvidence) bool {
	answer = strings.ToLower(answer)
	for _, item := range evidence {
		if !strings.Contains(answer, strings.ToLower(item.Label)) {
			return false
		}
	}
	return true
}
