// Package media validates complete audio payloads before any response headers are sent.
package media

import (
	"bytes"
	"errors"
	"fmt"
	"time"
)

const MaxFile = 32 << 20
const MaxDuration = 600 * time.Second

type Format struct {
	Format     string `json:"format" yaml:"format"`
	SampleRate int    `json:"sample_rate" yaml:"sample_rate"`
	Channels   int    `json:"channels" yaml:"channels"`
}

type Info struct {
	Format
	Codec    string
	Duration time.Duration
}

func samplesDuration(samples, rate int64) time.Duration {
	return time.Duration(samples/rate)*time.Second + time.Duration(samples%rate)*time.Second/time.Duration(rate)
}

func rawInfo(f Format, codec string, size int64) (Info, error) {
	width := 1
	switch codec {
	case "pcm":
		width = 2
	case "alaw", "mulaw":
	default:
		return Info{}, fmt.Errorf("unknown raw codec %s", codec)
	}
	if f.SampleRate < 1000 || f.SampleRate > 384000 || f.Channels < 1 || f.Channels > 8 {
		return Info{}, errors.New("invalid audio dimensions")
	}
	frame := int64(width * f.Channels)
	if size == 0 || size%frame != 0 {
		return Info{}, errors.New("incomplete audio frame")
	}
	samples := size / frame
	return Info{f, codec, samplesDuration(samples, int64(f.SampleRate))}, nil
}

// Raw validates headerless output only when the negotiated codec is known.
func Raw(f Format, data []byte) (Info, error) { return rawInfo(f, f.Format, int64(len(data))) }

func WAV(data []byte) (Info, error) {
	p := &wavParser{audioClock: audioClock{expected: Format{Format: "wav"}}, need: 12}
	if err := p.write(data); err != nil {
		return Info{}, err
	}
	return p.info()
}

func isWAV(data []byte) bool { return bytes.HasPrefix(data, []byte("RIFF")) }
