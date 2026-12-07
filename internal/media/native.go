package media

import (
	"errors"
	"time"
)

var invalidAudio = errors.New("invalid or incomplete audio stream")

type audioParser interface {
	write([]byte) error
	info() (Info, error)
	duration() time.Duration
}

type audioClock struct {
	expected Format
	format   Format
	codec    string
	samples  int64
}

func (c *audioClock) tuple(rate, channels int, codec string) error {
	if rate < 1000 || rate > 384000 || channels < 1 || channels > 8 {
		return invalidAudio
	}
	f := Format{c.expected.Format, rate, channels}
	if (c.expected.SampleRate != 0 && c.expected.SampleRate != rate) ||
		(c.expected.Channels != 0 && c.expected.Channels != channels) {
		return errors.New("upstream audio format differs from negotiated tuple")
	}
	if c.format.SampleRate != 0 && c.format != f {
		return invalidAudio
	}
	c.format, c.codec = f, codec
	return nil
}

func (c *audioClock) duration() time.Duration {
	rate := int64(c.format.SampleRate)
	if rate == 0 || c.samples <= 0 {
		return 0
	}
	return time.Duration(c.samples/rate)*time.Second + time.Duration(c.samples%rate)*time.Second/time.Duration(rate)
}

func (c *audioClock) info() (Info, error) {
	d := c.duration()
	if d <= 0 {
		return Info{}, invalidAudio
	}
	return Info{c.format, c.codec, d}, nil
}

type rawParser struct {
	audioClock
	frame int64
	size  int64
}

func (p *rawParser) write(b []byte) error {
	p.size += int64(len(b))
	p.samples = p.size / p.frame
	return nil
}

func (p *rawParser) info() (Info, error) {
	return rawInfo(p.format, p.codec, p.size)
}

func nativeParser(f Format) (audioParser, error) {
	clock := audioClock{expected: f}
	switch f.Format {
	case "pcm", "alaw", "mulaw":
		if err := clock.tuple(f.SampleRate, f.Channels, f.Format); err != nil {
			return nil, err
		}
		width := 1
		if f.Format == "pcm" {
			width = 2
		}
		return &rawParser{audioClock: clock, frame: int64(width * f.Channels)}, nil
	case "wav":
		return &wavParser{audioClock: clock, need: 12}, nil
	case "mp3":
		return &mp3Parser{audioClock: clock, need: 4}, nil
	case "opus":
		return &oggParser{audioClock: clock}, nil
	case "flac":
		return &flacParser{audioClock: clock, need: 4}, nil
	}
	return nil, nil
}
