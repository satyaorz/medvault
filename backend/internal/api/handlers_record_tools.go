package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

func (s *Server) insights(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.Insights(r.Context(), userID(r), chi.URLParam(r, "profileID"))
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) askRecords(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Question string `json:"question"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	out, err := s.Store.AskRecords(ctx, userID(r), chi.URLParam(r, "profileID"), in.Question)
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) doctorSummary(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.DoctorSummary(r.Context(), userID(r), chi.URLParam(r, "profileID"))
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sharedSummary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	var in struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	out, err := s.Store.SharedSummary(ctx, in.Token)
	if err != nil {
		s.writeStoreError(w, r, err, "summary link")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createSummaryShare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hours int `json:"hours"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	out, err := s.Store.CreateSummaryShare(r.Context(), userID(r), chi.URLParam(r, "profileID"), in.Hours)
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) summaryShares(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.SummaryShares(r.Context(), userID(r), chi.URLParam(r, "profileID"))
	if err != nil {
		s.writeStoreError(w, r, err, "profile")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": out})
}

func (s *Server) revokeSummaryShare(w http.ResponseWriter, r *http.Request) {
	err := s.Store.RevokeSummaryShare(r.Context(), userID(r), chi.URLParam(r, "profileID"), chi.URLParam(r, "shareID"))
	if err != nil {
		s.writeStoreError(w, r, err, "summary link")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
