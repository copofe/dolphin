package httpx

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type failWriter struct {
	header      http.Header
	status      int
	writeHeader int
}

func (f *failWriter) Header() http.Header {
	if f.header == nil {
		f.header = http.Header{}
	}
	return f.header
}
func (f *failWriter) WriteHeader(code int) {
	f.writeHeader++
	f.status = code
}
func (f *failWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

func TestHandlerErrorMapping(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(func(http.ResponseWriter, *http.Request) error {
		return Invalid("bad field")
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"INVALID_ARGUMENT"`) {
		t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	Handler(func(http.ResponseWriter, *http.Request) error {
		return errors.New("secret database detail")
	}).ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec2.Code != 500 || strings.Contains(rec2.Body.String(), "secret") {
		t.Fatalf("expected opaque 500, got %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestJSONDoesNotDoubleWriteOnDisconnect(t *testing.T) {
	fw := &failWriter{}
	Handler(func(w http.ResponseWriter, _ *http.Request) error {
		return JSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	}).ServeHTTP(fw, httptest.NewRequest(http.MethodGet, "/", nil))

	if fw.writeHeader != 1 || fw.status != http.StatusOK {
		t.Fatalf("expected single 200 header write, got count=%d status=%d", fw.writeHeader, fw.status)
	}
}
