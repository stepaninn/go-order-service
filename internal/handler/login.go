package handler

import (
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req loginRequest

	if err := decodeJSON(w, r, &req); err != nil {
		h.writeJSON(w, r, err.status, errorResponse{
			Error: err.message,
			Code:  "INVALID_JSON",
		})
		return
	}

	passwordOK := len(req.Password) <= 72 &&
		bcrypt.CompareHashAndPassword(
			h.passwordHash,
			[]byte(req.Password),
		) == nil
	loginOK := strings.TrimSpace(req.Login) == h.loginName

	if !loginOK || !passwordOK {
		h.writeJSON(w, r, http.StatusUnauthorized, errorResponse{
			Error: "invalid credentials",
			Code:  "INVALID_CREDENTIALS",
		})
		return
	}

	token, err := h.tokens.Issue(h.loginName)
	if err != nil {
		h.logger.Error("issue JWT failed", "error", err, "request_id", RequestID(r.Context()))
		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	h.writeJSON(w, r, http.StatusOK, loginResponse{
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   int64(h.tokens.TTL().Seconds()),
	})
}
