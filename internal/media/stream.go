package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"
)

var ErrInspectorBusy = errors.New("audio decoder slots occupied")

type OutputStream struct {
	parser   audioParser
	parseErr error
	writer   *io.PipeWriter
	cancel   context.CancelFunc
	done     <-chan streamResult
}

type streamResult struct {
	info Info
	err  error
}

// StreamOutput incrementally validates a negotiated format as bytes arrive.
func (i *Inspector) StreamOutput(ctx context.Context, f Format) (*OutputStream, error) {
	parser, err := nativeParser(f)
	if err != nil || parser != nil {
		if err != nil {
			return nil, err
		}
		return &OutputStream{parser: parser}, nil
	}
	var demuxer string
	switch f.Format {
	case "aac":
		demuxer = "aac"
	case "m4a":
		demuxer = "mov"
	default:
		return nil, errors.New("unsupported stream audio format")
	}
	if demuxer != "" {
		select {
		case i.slots <- struct{}{}:
		default:
			return nil, ErrInspectorBusy
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	done := make(chan streamResult, 1)
	go func() {
		stop := context.AfterFunc(ctx, func() { _ = reader.CloseWithError(ctx.Err()) })
		defer stop()
		defer reader.Close()
		defer func() { <-i.slots }()
		info, err := decodeStream(ctx, reader, demuxer)
		info.Format.Format = f.Format
		if err == nil && info.Format != f {
			err = errors.New("upstream audio format differs from negotiated tuple")
		}
		done <- streamResult{info, err}
		close(done)
	}()
	return &OutputStream{writer: writer, cancel: cancel, done: done}, nil
}

func decodeStream(ctx context.Context, input *io.PipeReader, demuxer string) (Info, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"-v", "error", "-xerror", "-err_detect", "explode", "-protocol_whitelist", "pipe", "-threads", "1", "-f", demuxer}
	cmd := exec.CommandContext(ctx, "ffmpeg", append(args, "-i", "pipe:0", "-map", "0", "-acodec", "pcm_s16le", "-f", "wav", "pipe:1")...)
	cmd.Stdin = input
	output, err := cmd.StdoutPipe()
	if err != nil {
		return Info{}, err
	}
	if err := cmd.Start(); err != nil {
		return Info{}, err
	}
	info, err := readWAV(output, true)
	if err != nil {
		cancel()
		_ = input.CloseWithError(err)
	}
	if runErr := cmd.Wait(); runErr != nil {
		return Info{}, fmt.Errorf("decode streamed audio: %w", runErr)
	}
	return info, err
}

// Append supports consumers that check the validation result only at EOF.
func (s *OutputStream) Append(chunk []byte) { _, _ = s.Write(chunk) }

// Write returns the duration of validated audio available so far.
func (s *OutputStream) Write(chunk []byte) (time.Duration, error) {
	if s.parser == nil {
		// Full decoder errors are returned by Finish with their original cause.
		_, _ = s.writer.Write(chunk)
		return 0, nil
	}
	if s.parseErr == nil {
		s.parseErr = s.parser.write(chunk)
	}
	return s.parser.duration(), s.parseErr
}

func (s *OutputStream) Finish() (Info, error) {
	if s.parser != nil {
		if s.parseErr != nil {
			return Info{}, s.parseErr
		}
		return s.parser.info()
	}
	_ = s.writer.Close()
	result := <-s.done
	return result.info, result.err
}

func (s *OutputStream) Close() {
	if s.parser != nil {
		return
	}
	s.cancel()
	_ = s.writer.Close()
	<-s.done
}
