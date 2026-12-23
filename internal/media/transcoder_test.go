package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func convertForTest(ctx context.Context, tc *Transcoder, plan *Conversion, in []byte) ([]byte, error) {
	if plan == nil {
		return in, nil
	}
	p, err := tc.OpenPipe(ctx, plan)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	data, err := p.Write(in)
	if err != nil {
		return nil, err
	}
	tail, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return append(data, tail...), nil
}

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
			decoded, err := convertForTest(t.Context(), tc, inverse, coded)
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

func TestG711WaveformWithoutFFmpeg(t *testing.T) {
	t.Setenv("PATH", "")
	tc := NewTranscoder(0)
	for _, codec := range []string{"alaw", "mulaw"} {
		for _, sourceRate := range []int{8000, 16000} {
			for _, codedRate := range []int{8000, 16000} {
				t.Run(codec+"/"+strconv.Itoa(sourceRate)+"-"+strconv.Itoa(codedRate), func(t *testing.T) {
					in := Format{"pcm", sourceRate, 1}
					wire := Format{codec, codedRate, 1}
					var pcm []byte
					for i := range sourceRate / 10 {
						sample := int16(26000 * math.Sin(2*math.Pi*420*float64(i)/float64(sourceRate)))
						pcm = binary.LittleEndian.AppendUint16(pcm, uint16(sample))
					}
					if allocs := testing.AllocsPerRun(200, func() {
						plan, err := tc.Plan(wire, []Format{in}, false)
						if plan != nil || !errors.Is(err, ErrTranscodeUnsupported) {
							t.Fatalf("disabled conversion plan=%v, err=%v", plan, err)
						}
					}); allocs != 0 {
						t.Errorf("disabled planning allocations=%v", allocs)
					}
					encode, err := tc.Plan(wire, []Format{in}, true)
					if err != nil || encode == nil || encode.Native != in || encode.Output != wire {
						t.Fatalf("encode plan=%v, err=%v", encode, err)
					}
					coded, err := convertForTest(t.Context(), tc, encode, pcm)
					if err != nil || len(coded) != codedRate/10 {
						t.Fatalf("encoded bytes=%d want=%d err=%v", len(coded), codedRate/10, err)
					}
					decode, err := tc.Plan(in, []Format{wire}, true)
					if err != nil || decode == nil || decode.Native != wire || decode.Output != in {
						t.Fatalf("decode plan=%v, err=%v", decode, err)
					}
					decoded, err := convertForTest(t.Context(), tc, decode, coded)
					if err != nil || len(decoded) != len(pcm) {
						t.Fatalf("decoded bytes=%d want=%d err=%v", len(decoded), len(pcm), err)
					}
					info, err := NewInspector(0).Output(t.Context(), in, decoded)
					if err != nil || info.Duration != 100*time.Millisecond || info.Format != in {
						t.Fatalf("decoded format/duration = %+v: %v", info, err)
					}
					sample := func(buf []byte, i int) int {
						return int(int16(binary.LittleEndian.Uint16(buf[2*i:])))
					}
					for i := range len(pcm) / 2 {
						want := sample(pcm, i)
						if sourceRate > codedRate {
							pair := i &^ 1
							want = (sample(pcm, pair) + sample(pcm, pair+1)) / 2
						}
						if got := sample(decoded, i); got-want > 520 || want-got > 520 {
							t.Fatalf("sample %d got=%d want=%d, outside G.711 quantization tolerance", i, got, want)
						}
					}
				})
			}
		}
	}
}

func TestG711KnownCodeWords(t *testing.T) {
	t.Setenv("PATH", "")
	pcm := Format{"pcm", 8000, 1}
	input := []byte{0, 0, 0xe8, 3, 0x18, 0xfc}
	for _, tc := range []struct {
		codec     string
		codewords []byte
		decoded   []int16
	}{
		{"mulaw", []byte{0xff, 0xce, 0x4e}, []int16{0, 988, -988}},
		{"alaw", []byte{0xd5, 0xfa, 0x7a}, []int16{8, 1008, -1008}},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			wire := Format{tc.codec, 8000, 1}
			transcoder := NewTranscoder(0)
			plan, _ := transcoder.Plan(wire, []Format{pcm}, true)
			coded, err := convertForTest(t.Context(), transcoder, plan, input)
			if err != nil || string(coded) != string(tc.codewords) {
				t.Fatalf("codewords=%x want %x: %v", coded, tc.codewords, err)
			}
			plan, _ = transcoder.Plan(pcm, []Format{wire}, true)
			out, err := convertForTest(t.Context(), transcoder, plan, tc.codewords)
			if err != nil || len(out) != 2*len(tc.decoded) {
				t.Fatalf("decoded=%x: %v", out, err)
			}
			for i, want := range tc.decoded {
				if n := int16(binary.LittleEndian.Uint16(out[2*i:])); n != want {
					t.Errorf("decoded codeword %02x = %d want %d", tc.codewords[i], n, want)
				}
			}
		})
	}
}

func TestTranscoderBoundsFFmpegPipe(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("DOLPHIN_REQUIRE_MEDIA_TESTS") == "1" {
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
	if _, err := tc.OpenPipe(t.Context(), plan); !errors.Is(err, ErrTranscoderBusy) {
		t.Fatalf("occupied slot yielded %v", err)
	}
	holding.Close()
	raw := make([]byte, 3200)
	audio, err := convertForTest(t.Context(), tc, plan, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewInspector(1).Output(t.Context(), out, audio); err != nil {
		t.Fatalf("ffmpeg pipe output: %v", err)
	}
}
