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

// Inspector validates native formats in Go and bounds decoder concurrency for AAC and M4A.
type Inspector struct{ slots chan struct{} }

func NewInspector(parallel int) *Inspector {
	return &Inspector{slots: make(chan struct{}, max(1, parallel))}
}

func (i *Inspector) File(ctx context.Context, data []byte) (Info, error) {
	if len(data) == 0 || len(data) > MaxFile {
		return Info{}, errors.New("file must be 1 through 32 MiB")
	}
	info, err := i.container(ctx, data)
	if err == nil && info.Duration > MaxDuration {
		return Info{}, errors.New("audio exceeds 600 seconds")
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
	if IsWAV(data) {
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
	default:
		return Info{}, errors.New("unknown or headerless audio file")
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
	}
	decoder := exec.CommandContext(ctx, "ffmpeg", append(args, "-xerror", "-err_detect", "explode", "-threads", "1", "-i", "pipe:0", "-map", "0:a:0", "-vn", "-acodec", "pcm_s16le", "-f", "s16le", "pipe:1")...)
	decoder.Stdin = bytes.NewReader(data)
	counter := byteCount{max: int64(rate) * int64(stream.Channels) * 2 * int64(MaxDuration/time.Second)}
	decoder.Stdout = &counter
	if err := decoder.Run(); err != nil {
		return Info{}, fmt.Errorf("decode complete audio: %w", err)
	}
	if counter.total == 0 {
		return Info{}, errors.New("empty audio")
	}
	duration := time.Duration(counter.total/(2*int64(stream.Channels))) * time.Second / time.Duration(rate)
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
