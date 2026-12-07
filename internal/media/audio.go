// Package media validates complete audio payloads before any response headers are sent.
package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	rate := int64(f.SampleRate)
	duration := time.Duration(samples/rate)*time.Second + time.Duration(samples%rate)*time.Second/time.Duration(rate)
	return Info{f, codec, duration}, nil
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

func readWAV(r io.Reader, decoderPipe bool) (Info, error) {
	var header [12]byte
	le := binary.LittleEndian
	if _, err := io.ReadFull(r, header[:]); err != nil || !IsWAV(header[:]) || string(header[8:]) != "WAVE" {
		return Info{}, errors.New("invalid RIFF/WAVE envelope")
	}
	remaining := int64(le.Uint32(header[4:8])) - 4
	unbounded := decoderPipe && le.Uint32(header[4:8]) == 0xffffffff
	if remaining < 0 {
		return Info{}, errors.New("invalid RIFF length")
	}
	var codec string
	var f Format
	var size int64
	foundData := false
	for unbounded || remaining > 0 {
		if _, err := io.ReadFull(r, header[:8]); err != nil || (!unbounded && remaining < 8) {
			return Info{}, errors.New("truncated WAV chunk header")
		}
		name := string(header[:4])
		length := int64(le.Uint32(header[4:8]))
		padded := length + length%2
		remaining -= 8 + padded
		if !unbounded && remaining < 0 {
			return Info{}, errors.New("truncated WAV chunk")
		}
		switch name {
		case "fmt ":
			var fields [16]byte
			if codec != "" || length < 16 {
				return Info{}, errors.New("invalid fmt chunk")
			}
			if _, err := io.ReadFull(r, fields[:]); err != nil {
				return Info{}, err
			}
			padded -= 16
			format := le.Uint16(fields[:])
			if decoderPipe && format == 0xfffe && length >= 40 {
				var extension [24]byte
				if _, err := io.ReadFull(r, extension[:]); err != nil {
					return Info{}, err
				}
				padded -= int64(len(extension))
				// ffmpeg writes WAVE_FORMAT_EXTENSIBLE for multichannel PCM.
				pcm := []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}
				if bytes.Equal(extension[8:], pcm) {
					format = 1
				}
			}
			var err error
			codec, f, _, err = wavFormatInfo(fields[:], format)
			if err != nil {
				return Info{}, err
			}
		case "data":
			if codec == "" || foundData {
				return Info{}, errors.New("invalid WAV data order")
			}
			if unbounded && length == 0xffffffff {
				n, err := io.Copy(io.Discard, r)
				if err != nil {
					return Info{}, err
				}
				return rawInfo(f, codec, n)
			}
			foundData = true
			size = length
		}
		if _, err := io.CopyN(io.Discard, r, padded); err != nil {
			return Info{}, errors.New("truncated WAV chunk")
		}
	}
	if _, err := io.ReadFull(r, header[:1]); err != io.EOF {
		return Info{}, errors.New("invalid RIFF/WAVE envelope length")
	}
	if !foundData {
		return Info{}, errors.New("missing WAV audio")
	}
	return rawInfo(f, codec, size)
}

func IsWAV(data []byte) bool { return bytes.HasPrefix(data, []byte("RIFF")) }
