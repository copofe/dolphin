package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"voice-gateway/internal/wire"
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

func JSON(w http.ResponseWriter, status int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err = w.Write(data)
	return err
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

type bodyValidationKey struct{}

// WithBodyValidation applies a route's schema after authorization and wire decoding.
func WithBodyValidation(validate func(*http.Request, map[string]any) error) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), bodyValidationKey{}, validate)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func Body[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var value T
	obj, err := wire.Decode(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return value, Fail(413, "PAYLOAD_TOO_LARGE", "request exceeds 1 MiB")
		}
		return value, Fail(400, "INVALID_JSON", err.Error())
	}
	if validate, ok := r.Context().Value(bodyValidationKey{}).(func(*http.Request, map[string]any) error); ok {
		if err := validate(r, obj.Values); err != nil {
			return value, err
		}
	}
	b, err := json.Marshal(obj.Values)
	if err != nil {
		return value, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil {
		return value, Invalid(err.Error())
	}
	return value, nil
}
