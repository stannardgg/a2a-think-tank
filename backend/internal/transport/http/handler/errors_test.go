package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/gin-gonic/gin"
)

func runWriteServiceErr(err error) (int, string) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
	writeServiceErr(c, err)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	msg, _ := body["error"].(string)
	return w.Code, msg
}

func TestWriteServiceErrMapsAppErrorKindsToStableStatusCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		msg  string
	}{
		{"validation", domain.NewValidationError("bad input"), http.StatusBadRequest, "bad input"},
		{"not_found", domain.NewNotFoundError("missing thing"), http.StatusNotFound, "missing thing"},
		{"conflict", domain.NewConflictError("already exists"), http.StatusConflict, "already exists"},
		{"forbidden", domain.NewForbiddenError("denied"), http.StatusForbidden, "denied"},
		{"repo_not_found", repository.ErrNotFound, http.StatusNotFound, "resource not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, msg := runWriteServiceErr(tc.err)
			if code != tc.want {
				t.Fatalf("expected status %d, got %d (%s)", tc.want, code, msg)
			}
			if msg != tc.msg {
				t.Fatalf("expected message %q, got %q", tc.msg, msg)
			}
		})
	}
}

func TestWriteServiceErrHidesInternalErrorDetails(t *testing.T) {
	secret := "database password leaked in cause"
	code, msg := runWriteServiceErr(domain.NewInternalError(errors.New(secret)))
	if code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", code)
	}
	if msg != "internal server error" {
		t.Fatalf("internal error detail leaked: %q", msg)
	}

	code, msg = runWriteServiceErr(errors.New("raw sql failure: " + secret))
	if code != http.StatusInternalServerError || msg != "internal server error" {
		t.Fatalf("plain error must map to generic 500, got %d %q", code, msg)
	}
}
