package media

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestCompleteAudio(t *testing.T) {
	data := make([]byte, 44+1600)
	copy(data, "RIFF")
	le := binary.LittleEndian
	le.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 16)
	le.PutUint16(data[20:], 1)
	le.PutUint16(data[22:], 1)
	le.PutUint32(data[24:], 8000)
	le.PutUint32(data[28:], 16000)
	le.PutUint16(data[32:], 2)
	le.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	le.PutUint32(data[40:], 1600)
	i := NewInspector(1)
	ctx := context.Background()
	info, err := i.File(ctx, data)
	if err != nil || info.Duration != 100*time.Millisecond {
		t.Fatal(info, err)
	}
	if _, err = i.Output(ctx, Format{"wav", 16000, 1}, data); err == nil {
		t.Fatal("silently changed rate")
	}
	for _, bad := range [][]byte{data[:43], data[:len(data)-1], append(append([]byte{}, data...), 0), data[44:]} {
		if _, err = i.File(ctx, bad); err == nil {
			t.Fatal("invalid file accepted")
		}
	}
	if _, err = i.Output(ctx, Format{"pcm", 8000, 1}, data[44:45]); err == nil {
		t.Fatal("half a sample accepted")
	}
	for _, codec := range []string{"alaw", "mulaw"} {
		info, err := i.Output(ctx, Format{codec, 8000, 1}, data[44:])
		if err != nil || info.Duration != 200*time.Millisecond {
			t.Fatal(codec, info, err)
		}
	}
	le.PutUint32(data[40:], 5000)
	if _, err = i.File(ctx, data); err == nil {
		t.Fatal("corrupt data chunk")
	}
}

func TestIsWebMHeader(t *testing.T) {
	// EBML header (1A 45 DF A3), size=11 (0x8B): DocType (42 82) len=4 (0x84) "webm" + padding
	webm := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x87, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
	if !isWebMHeader(webm) {
		t.Fatal("expected isWebMHeader=true for webm DocType")
	}
	mkv := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x8b, 0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a'}
	if isWebMHeader(mkv) {
		t.Fatal("expected isWebMHeader=false for matroska DocType")
	}
	if isWebMHeader([]byte("RIFF0000WAVE")) {
		t.Fatal("expected isWebMHeader=false for WAV")
	}
}
