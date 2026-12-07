package media

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"testing"
	"time"
)

func TestArch2G711WaveformWithoutFFmpeg(t *testing.T) {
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
					coded, err := tc.Convert(t.Context(), encode, pcm)
					if err != nil || len(coded) != codedRate/10 {
						t.Fatalf("encoded bytes=%d want=%d err=%v", len(coded), codedRate/10, err)
					}
					decode, err := tc.Plan(in, []Format{wire}, true)
					if err != nil || decode == nil || decode.Native != wire || decode.Output != in {
						t.Fatalf("decode plan=%v, err=%v", decode, err)
					}
					decoded, err := tc.Convert(t.Context(), decode, coded)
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

func TestArch2G711KnownCodeWords(t *testing.T) {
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
			coded, err := transcoder.Convert(t.Context(), plan, input)
			if err != nil || string(coded) != string(tc.codewords) {
				t.Fatalf("codewords=%x want %x: %v", coded, tc.codewords, err)
			}
			plan, _ = transcoder.Plan(pcm, []Format{wire}, true)
			out, err := transcoder.Convert(t.Context(), plan, tc.codewords)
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
