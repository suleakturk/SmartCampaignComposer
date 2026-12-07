// Package httpapi is the REST and SSE layer of the API service
// (ARCHITECTURE §10). It decodes requests, calls internal/campaign and maps
// its errors to the error body {"error":{"code","message","details"}}.
//
// This API has no authentication and is meant for the case-study demo only.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"smartcampaigncomposer/internal/campaign"
)

type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func statusFor(code campaign.Code) int {
	switch code {
	case campaign.CodeNotFound:
		return http.StatusNotFound
	case campaign.CodeBadRequest:
		return http.StatusBadRequest
	case campaign.CodeInvalidState, campaign.CodeVersionMismatch, campaign.CodeAlreadyApproved:
		return http.StatusConflict
	case campaign.CodeValidationFailed, campaign.CodeRecipientLimit, campaign.CodeEmptyAudience:
		return http.StatusUnprocessableEntity
	case campaign.CodeLLMTimeout:
		return http.StatusGatewayTimeout
	case campaign.CodeLLMFailed:
		return http.StatusBadGateway
	}
	return http.StatusInternalServerError
}

// classify turns an error into the status and payload to send. Errors that
// are not campaign.Error are internal: their text is logged, not returned.
func classify(logger *slog.Logger, r *http.Request, err error) (int, errorPayload) {
	var ce *campaign.Error
	if errors.As(err, &ce) {
		return statusFor(ce.Code), errorPayload{Code: string(ce.Code), Message: ce.Message, Details: ce.Details}
	}
	logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	return http.StatusInternalServerError, errorPayload{Code: "INTERNAL", Message: "iç sunucu hatası"}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		return // the client went away; nobody reads the answer
	}
	status, p := classify(s.logger, r, err)
	writeJSON(w, status, errorBody{Error: p})
}

func badRequest(msg string) error {
	return &campaign.Error{Code: campaign.CodeBadRequest, Message: msg}
}

// maxBody bounds request bodies.
const maxBody = 1 << 20

// decode reads one JSON object, rejecting unknown fields and trailing data.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("istek gövdesi bu uç nokta için geçerli JSON değil: " + err.Error())
	}
	if dec.More() {
		return badRequest("istek gövdesinde JSON nesnesinden sonra veri var")
	}
	return nil
}
