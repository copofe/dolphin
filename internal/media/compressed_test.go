package media

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestCompressedAudio(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("DOLPHIN_REQUIRE_MEDIA_TESTS") != "" {
			t.Fatal(err)
		}
		t.Skip("install ffmpeg for the compressed-audio suite")
	}
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	for _, c := range []struct{ codec, container, format string }{{"flac", "flac", "flac"}, {"libmp3lame", "mp3", "mp3"}, {"libopus", "ogg", "opus"}, {"aac", "adts", "aac"}} {
		t.Run(c.format, func(t *testing.T) {
			cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=f=440:r=48000", "-t", "0.1", "-ac", "1", "-c:a", c.codec, "-f", c.container, "pipe:1")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			b, err := cmd.Output()
			if err != nil {
				t.Fatalf("encode: %v %s", err, stderr.String())
			}
			info, err := NewInspector(1).Output(ctx, Format{Format: c.format, SampleRate: 48000, Channels: 1}, b)
			if err != nil || info.Duration < 80*time.Millisecond || info.Duration > 250*time.Millisecond {
				t.Fatal(info, err)
			}
			if _, err := NewInspector(1).Output(ctx, Format{Format: c.format, SampleRate: 16000, Channels: 1}, b); err == nil {
				t.Fatal("mismatched sample rate accepted")
			}
		})
	}
}
