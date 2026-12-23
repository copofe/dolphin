package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
)

type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string                { return e.Code + ": " + e.Message }
func Fail(status int, code, msg string) error { return &Error{status, code, msg} }
func Invalid(msg string) error                { return Fail(422, "INVALID_ARGUMENT", msg) }
func Forbidden() error                        { return Fail(403, "FORBIDDEN", "permission denied") }
func Unauthorized() error                     { return Fail(401, "UNAUTHORIZED", "valid credentials required") }
func Missing() error                          { return Fail(404, "NOT_FOUND", "resource not found") }

// JSON marshals value and writes an application/json response.
// Write errors after headers are committed are swallowed so Handler never double-writes headers.
func JSON(w http.ResponseWriter, status int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
	return nil
}

func RespondError(w http.ResponseWriter, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.Error("request failed", "kind", fmt.Sprintf("%T", err))
		e = &Error{500, "INTERNAL_ERROR", "internal error"}
	}
	_ = JSON(w, e.Status, map[string]any{"error": map[string]string{"code": e.Code, "message": e.Message}})
}

type Handler func(http.ResponseWriter, *http.Request) error

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		RespondError(w, err)
	}
}
