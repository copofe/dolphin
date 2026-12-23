package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

var (
	ErrTooLarge           = errors.New("audio file exceeds size limit")
	ErrTooLong            = errors.New("audio exceeds duration limit")
	ErrUnrecognizedFormat = errors.New("unknown or headerless audio file")
)

// Inspector validates native formats in Go and bounds decoder concurrency for AAC, M4A, and WebM.
type Inspector struct {
	slots       chan struct{}
	maxFile     int64
	maxDuration time.Duration
}

func NewInspector(parallel int) *Inspector {
	return NewInspectorWithLimits(parallel, MaxFile, MaxDuration)
}

func NewInspectorWithLimits(parallel int, maxFile int64, maxDuration time.Duration) *Inspector {
	if maxFile <= 0 {
		maxFile = MaxFile
	}
	if maxDuration <= 0 {
		maxDuration = MaxDuration
	}
	return &Inspector{
		slots:       make(chan struct{}, max(1, parallel)),
		maxFile:     maxFile,
		maxDuration: maxDuration,
	}
}

func (i *Inspector) File(ctx context.Context, data []byte) (Info, error) {
	if len(data) == 0 || int64(len(data)) > i.maxFile {
		return Info{}, ErrTooLarge
	}
	info, err := i.container(ctx, data)
	if err == nil && info.Duration > i.maxDuration {
		return Info{}, ErrTooLong
	}
	return info, err
}

func (i *Inspector) Output(ctx context.Context, f Format, data []byte) (Info, error) {
	parser, err := nativeParser(f)
	if err != nil {
		return Info{}, err
	}
	if parser != nil {
		if err := parser.write(data); err != nil {
			return Info{}, err
		}
		return parser.info()
	}
	info, err := i.container(ctx, data)
	if err != nil {
		return Info{}, err
	}
	if info.Format != f {
		return Info{}, fmt.Errorf("upstream audio format differs from negotiated tuple")
	}
	return info, nil
}

type byteCount struct{ total, max int64 }

func (c *byteCount) Write(b []byte) (int, error) {
	if int64(len(b)) > c.max-c.total {
		return 0, errors.New("decoded audio exceeds duration limit")
	}
	c.total += int64(len(b))
	return len(b), nil
}

func (i *Inspector) container(ctx context.Context, data []byte) (Info, error) {
	if isWAV(data) {
		return WAV(data)
	}
	// Force an audio demuxer, never allow playlists or automatic URL resolution.
	format := ""
	switch {
	case bytes.HasPrefix(data, []byte("OggS")):
		return i.Output(ctx, Format{Format: "opus"}, data)
	case bytes.HasPrefix(data, []byte("fLaC")):
		return i.Output(ctx, Format{Format: "flac"}, data)
	case bytes.HasPrefix(data, []byte("ID3")):
		return i.Output(ctx, Format{Format: "mp3"}, data)
	case len(data) >= 2 && data[0] == 0xff && data[1]&0xf6 == 0xf0:
		format = "aac"
	case len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0:
		return i.Output(ctx, Format{Format: "mp3"}, data)
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		format = "mov"
	case len(data) >= 4 && data[0] == 0x1a && data[1] == 0x45 && data[2] == 0xdf && data[3] == 0xa3:
		format = "matroska"
	default:
		return Info{}, ErrUnrecognizedFormat
	}
	select {
	case i.slots <- struct{}{}:
	case <-ctx.Done():
		return Info{}, ctx.Err()
	}
	defer func() { <-i.slots }()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-protocol_whitelist", "pipe", "-f", format}
	command := exec.CommandContext(ctx, "ffprobe", append(args, "-show_entries", "stream=codec_type,codec_name,sample_rate,channels", "-of", "json", "pipe:0")...)
	command.Stdin = bytes.NewReader(data)
	var meta bytes.Buffer
	command.Stdout = &boundedWriter{Writer: &meta, remaining: 64 << 10}
	if err := command.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Info{}, fmt.Errorf("%w: ffprobe not installed", ErrUnrecognizedFormat)
		}
		return Info{}, fmt.Errorf("audio probe: %w", err)
	}
	var result struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			Codec     string `json:"codec_name"`
			Rate      string `json:"sample_rate"`
			Channels  int    `json:"channels"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(meta.Bytes(), &result); err != nil || len(result.Streams) != 1 || result.Streams[0].CodecType != "audio" {
		return Info{}, errors.New("expected one audio stream")
	}
	stream := result.Streams[0]
	rate, err := strconv.Atoi(stream.Rate)
	if err != nil || rate < 1000 || rate > 384000 || stream.Channels < 1 || stream.Channels > 8 {
		return Info{}, errors.New("invalid audio dimensions")
	}
	name := format
	if format == "mov" {
		name = "m4a"
	} else if format == "matroska" && isWebMHeader(data) {
		name = "webm"
	}
	decoder := exec.CommandContext(ctx, "ffmpeg", append(args, "-xerror", "-err_detect", "explode", "-threads", "1", "-i", "pipe:0", "-map", "0:a:0", "-vn", "-acodec", "pcm_s16le", "-f", "s16le", "pipe:1")...)
	decoder.Stdin = bytes.NewReader(data)
	maxSec := max(int64(1), int64(i.maxDuration/time.Second))
	counter := byteCount{max: int64(rate) * int64(stream.Channels) * 2 * maxSec}
	decoder.Stdout = &counter
	if err := decoder.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Info{}, fmt.Errorf("%w: ffmpeg not installed", ErrUnrecognizedFormat)
		}
		return Info{}, fmt.Errorf("decode complete audio: %w", err)
	}
	if counter.total == 0 {
		return Info{}, errors.New("empty audio")
	}
	samples := counter.total / (2 * int64(stream.Channels))
	duration := samplesDuration(samples, int64(rate))
	return Info{Format{name, rate, stream.Channels}, strings.ToLower(stream.Codec), duration}, nil
}

type boundedWriter struct {
	io.Writer
	remaining int
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if len(p) > b.remaining {
		return 0, errors.New("probe output too large")
	}
	b.remaining -= len(p)
	return b.Writer.Write(p)
}

func readEBMLVINT(b []byte, maskLead bool) (uint64, int, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	width := 1
	mask := byte(0x80)
	for width <= 8 && b[0]&mask == 0 {
		mask >>= 1
		width++
	}
	if width > 8 || width > len(b) {
		return 0, 0, false
	}
	v := uint64(b[0])
	if maskLead {
		v &= uint64(mask - 1)
	}
	for i := 1; i < width; i++ {
		v = (v << 8) | uint64(b[i])
	}
	return v, width, true
}

// isWebMHeader inspects the EBML header element (0x1A45DFA3) for DocType (0x4282) == "webm".
func isWebMHeader(data []byte) bool {
	if len(data) < 6 || data[0] != 0x1a || data[1] != 0x45 || data[2] != 0xdf || data[3] != 0xa3 {
		return false
	}
	hdrSize, n, ok := readEBMLVINT(data[4:], true)
	if !ok {
		return false
	}
	pos := 4 + n
	end := min(len(data), pos+int(min(hdrSize, 4096)))
	for pos < end {
		id, idLen, ok := readEBMLVINT(data[pos:end], false)
		if !ok {
			return false
		}
		pos += idLen
		sz, szLen, ok := readEBMLVINT(data[pos:end], true)
		if !ok {
			return false
		}
		pos += szLen
		if sz > uint64(end-pos) {
			return false
		}
		if id == 0x4282 { // DocType
			return strings.TrimRight(string(data[pos:pos+int(sz)]), "\x00") == "webm"
		}
		pos += int(sz)
	}
	return false
}
