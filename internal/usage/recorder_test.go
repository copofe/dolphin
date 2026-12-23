package usage

import (
	"context"
	"path/filepath"
	"testing"

	"dolphin/internal/store"
)

func TestRecorderFlushesOnCloseAndIgnoresPostClose(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rec := NewRecorder(db)
	rec.Record(store.UsageEvent{
		RequestID:     "req_1",
		ProviderID:    "openai",
		ModelPublicID: "openai/tts-1",
		Operation:     "tts",
		Mode:          "sync",
		StatusCode:    200,
		Chars:         42,
	})
	rec.Close()
	rec.Close() // idempotent
	rec.Record(store.UsageEvent{RequestID: "req_after_close", Operation: "tts", Mode: "sync", StatusCode: 200})

	ov, err := db.QueryUsageOverview(ctx, 24)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Requests != 1 || ov.TotalChars != 42 {
		t.Fatalf("unexpected overview: %+v", ov)
	}
}
