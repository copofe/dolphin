package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestTranscoderG711Inline(t *testing.T) {
	t.Setenv("PATH", "")
	pcm := Format{"pcm", 16000, 1}
	input := make([]byte, 0, 8)
	for _, sample := range []int16{0, 0, 1000, 1000} {
		input = binary.LittleEndian.AppendUint16(input, uint16(sample))
	}
	tc := NewTranscoder(0)
	for codec, want := range map[string][]byte{"mulaw": {0xff, 0xce}, "alaw": {0xd5, 0xfa}} {
		t.Run(codec, func(t *testing.T) {
			out := Format{codec, 8000, 1}
			plan, err := tc.Plan(out, []Format{pcm}, true)
			if err != nil || plan == nil {
				t.Fatalf("conversion not planned: %v", err)
			}
			p, err := tc.OpenPipe(t.Context(), plan)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var coded []byte
			for _, b := range input {
				chunk, err := p.Write([]byte{b})
				if err != nil {
					t.Fatal(err)
				}
				coded = append(coded, chunk...)
			}
			tail, err := p.Finish()
			if err != nil || !bytes.Equal(append(coded, tail...), want) {
				t.Fatalf("G.711 data=%x tail=%x error=%v", coded, tail, err)
			}
			inverse, err := tc.Plan(pcm, []Format{out}, true)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := tc.Convert(t.Context(), inverse, coded)
			if err != nil || len(decoded) != len(input) ||
				!bytes.Equal(decoded[:2], decoded[2:4]) || !bytes.Equal(decoded[4:6], decoded[6:8]) {
				t.Fatalf("PCM resampling: %x, %v", decoded, err)
			}
		})
	}
	if plan, err := tc.Plan(pcm, []Format{pcm}, false); plan != nil || err != nil {
		t.Fatalf("native tuple plan=%v err=%v", plan, err)
	}
}

func TestTranscoderBoundsFFmpegPipe(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("VG_REQUIRE_MEDIA_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("ffmpeg unavailable")
	}
	in, out := Format{"pcm", 16000, 1}, Format{"wav", 8000, 1}
	tc := NewTranscoder(1)
	plan, err := tc.Plan(out, []Format{in}, true)
	if err != nil {
		t.Fatal(err)
	}
	holding, err := tc.OpenPipe(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	defer holding.Close()
	if _, err := tc.OpenPipe(t.Context(), plan); !errors.Is(err, ErrInspectorBusy) {
		t.Fatalf("occupied slot yielded %v", err)
	}
	holding.Close()
	raw := make([]byte, 3200)
	audio, err := tc.Convert(t.Context(), plan, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewInspector(1).Output(t.Context(), out, audio); err != nil {
		t.Fatalf("ffmpeg pipe output: %v", err)
	}
}
