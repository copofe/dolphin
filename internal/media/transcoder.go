package media

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"voice-gateway/internal/upstream"
)

var ErrTranscodeUnsupported = errors.New("audio formats cannot be transcoded")

type Conversion struct {
	Native, Output Format
	inline         bool
}

type Transcoder struct{ slots chan struct{} }

func NewTranscoder(slots int) *Transcoder {
	return &Transcoder{slots: make(chan struct{}, slots)}
}

// Plan is pure. A nil conversion represents exact native output.
func Plan(want Format, native []Format, allow bool) (*Conversion, error) {
	for _, f := range native {
		if (want.Format == "" || f.Format == want.Format) && (want.SampleRate == 0 || f.SampleRate == want.SampleRate) && (want.Channels == 0 || f.Channels == want.Channels) {
			return nil, nil
		}
	}
	if !allow {
		return nil, ErrTranscodeUnsupported
	}
	var fallback *Conversion
	for _, f := range native {
		out := want
		if out.Format == "" {
			out.Format = f.Format
		}
		if out.SampleRate == 0 {
			out.SampleRate = f.SampleRate
		}
		if out.Channels == 0 {
			out.Channels = f.Channels
		}
		if inlinePair(f, out) {
			return &Conversion{Native: f, Output: out, inline: true}, nil
		}
		if fallback == nil && pipeFormat(f).mux != "" && pipeFormat(out).mux != "" &&
			out.SampleRate >= 1000 && out.SampleRate <= 384000 && out.Channels >= 1 && out.Channels <= 8 {
			fallback = &Conversion{Native: f, Output: out}
		}
	}
	if fallback == nil {
		return nil, ErrTranscodeUnsupported
	}
	return fallback, nil
}

func (t *Transcoder) Plan(want Format, native []Format, allow bool) (*Conversion, error) {
	return Plan(want, native, allow)
}

func inlinePair(a, b Format) bool {
	pcm, companded := a, b
	if b.Format == "pcm" {
		pcm, companded = b, a
	}
	return pcm.Format == "pcm" && (companded.Format == "mulaw" || companded.Format == "alaw") &&
		pcm.Channels == 1 && companded.Channels == 1 &&
		(pcm.SampleRate == 8000 || pcm.SampleRate == 16000) &&
		(companded.SampleRate == 8000 || companded.SampleRate == 16000)
}

func (t *Transcoder) Convert(ctx context.Context, conversion *Conversion, in []byte) ([]byte, error) {
	if conversion == nil {
		return in, nil
	}
	p, err := t.OpenPipe(ctx, conversion)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	data, err := p.Write(in)
	if err != nil {
		return nil, err
	}
	if !conversion.inline {
		// Finish may reuse the previous pipe buffer after it has been consumed.
		if data, err = upstream.AppendAudio(ctx, nil, data, maxTranscodedAudio); err != nil {
			return nil, err
		}
	}
	tail, err := p.Finish()
	if err != nil {
		return nil, err
	}
	if len(tail) == 0 {
		return data, nil
	}
	if len(data) == 0 {
		return tail, nil
	}
	return upstream.AppendAudio(ctx, data, tail, maxTranscodedAudio)
}

const maxTranscodedAudio = 48 << 20

type TranscodePipe struct {
	ctx          context.Context
	plan         *Conversion
	pcmByte      byte
	carry        bool
	sample       int16
	half         bool
	inlineBuffer []byte
	command      *exec.Cmd
	cancel       func()
	in           io.WriteCloser
	out          *transcodeOutput
	release      func()
	closed       bool
}

type codecPipe struct{ mux, codec string }

func pipeFormat(f Format) codecPipe {
	switch f.Format {
	case "pcm":
		return codecPipe{"s16le", "pcm_s16le"}
	case "mulaw":
		return codecPipe{"mulaw", "pcm_mulaw"}
	case "alaw":
		return codecPipe{"alaw", "pcm_alaw"}
	case "wav":
		return codecPipe{"wav", "pcm_s16le"}
	case "mp3":
		return codecPipe{"mp3", "libmp3lame"}
	case "opus":
		return codecPipe{"ogg", "libopus"}
	case "flac":
		return codecPipe{"flac", "flac"}
	case "aac":
		return codecPipe{"adts", "aac"}
	case "m4a":
		return codecPipe{"mov", "aac"}
	default:
		return codecPipe{}
	}
}

func (t *Transcoder) OpenPipe(ctx context.Context, plan *Conversion) (*TranscodePipe, error) {
	p := &TranscodePipe{ctx: ctx, plan: plan}
	if plan == nil || plan.inline {
		return p, nil
	}
	select {
	case t.slots <- struct{}{}:
	default:
		return nil, ErrInspectorBusy
	}
	p.release = func() { <-t.slots }
	p.ctx, p.cancel = context.WithTimeout(ctx, MaxDuration+30*time.Second)
	in, out := pipeFormat(plan.Native), pipeFormat(plan.Output)
	if in.mux == "adts" {
		in.mux = "aac"
	}
	// A nonseekable WAV muxer cannot fill in the RIFF/data lengths. Wrap the
	// bounded raw PCM once the output length is known.
	if out.mux == "wav" {
		out.mux = "s16le"
	}
	args := []string{"-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "pipe", "-threads", "1", "-f", in.mux}
	if in.mux == "s16le" || in.mux == "mulaw" || in.mux == "alaw" {
		args = append(args, "-ar", strconv.Itoa(plan.Native.SampleRate), "-ac", strconv.Itoa(plan.Native.Channels))
	}
	args = append(args, "-i", "pipe:0", "-map", "0:a:0", "-vn", "-c:a", out.codec, "-ar", strconv.Itoa(plan.Output.SampleRate), "-ac", strconv.Itoa(plan.Output.Channels), "-threads", "1")
	if out.mux == "mov" {
		args = append(args, "-movflags", "empty_moov+frag_keyframe+default_base_moof")
	}
	args = append(args, "-f", out.mux, "pipe:1")
	p.command = exec.CommandContext(p.ctx, "ffmpeg", args...)
	p.out = &transcodeOutput{ctx: p.ctx}
	p.command.Stdout = p.out
	var err error
	p.in, err = p.command.StdinPipe()
	if err == nil {
		err = p.command.Start()
	}
	if err != nil {
		if p.in != nil {
			_ = p.in.Close()
		}
		p.cancel()
		p.release()
		return nil, err
	}
	return p, nil
}

// A pipe owns two output buffers. The returned slice lasts until the next
// Write or Finish. The caller can emit it synchronously without copying.
type transcodeOutput struct {
	ctx         context.Context
	mu          sync.Mutex
	ready, sent []byte
	err         error
}

func (o *transcodeOutput) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return 0, o.err
	}
	next, err := upstream.AppendAudio(o.ctx, o.ready, data, maxTranscodedAudio)
	if err != nil {
		o.err = err
		return 0, err
	}
	o.ready = next
	return len(data), nil
}

func (o *transcodeOutput) take() ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ready, o.sent = o.sent[:0], o.ready
	return o.sent, o.err
}

func (p *TranscodePipe) Write(data []byte) ([]byte, error) {
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	if p.closed {
		return nil, io.ErrClosedPipe
	}
	if p.plan == nil {
		return data, nil
	}
	if p.command != nil {
		_, err := p.in.Write(data)
		if p.plan.Output.Format == "wav" && err == nil {
			return nil, nil
		}
		out, outputErr := p.out.take()
		return out, errors.Join(outputErr, err)
	}
	samples := len(data)
	if p.plan.Native.Format == "pcm" {
		if p.carry {
			samples++
		}
		samples /= 2
	}
	if p.plan.Native.SampleRate > p.plan.Output.SampleRate {
		if p.half {
			samples++
		}
		samples /= 2
	} else if p.plan.Native.SampleRate < p.plan.Output.SampleRate {
		samples *= 2
	}
	if p.plan.Output.Format == "pcm" {
		samples *= 2
	}
	out, err := upstream.AudioBuffer(p.ctx, p.inlineBuffer, int64(samples), maxTranscodedAudio)
	if err != nil {
		return nil, err
	}
	for _, b := range data {
		var sample int16
		switch p.plan.Native.Format {
		case "pcm":
			p.carry = !p.carry
			if p.carry {
				p.pcmByte = b
				continue
			}
			sample = int16(uint16(p.pcmByte) | uint16(b)<<8)
		case "mulaw":
			sample = decodeMuLaw(b)
		case "alaw":
			sample = decodeALaw(b)
		}
		switch {
		case p.plan.Native.SampleRate > p.plan.Output.SampleRate:
			p.half = !p.half
			if p.half {
				p.sample = sample
				continue
			}
			sample = int16((int32(sample) + int32(p.sample)) / 2)
		case p.plan.Native.SampleRate < p.plan.Output.SampleRate:
			out = appendSample(out, p.plan.Output.Format, sample)
		}
		out = appendSample(out, p.plan.Output.Format, sample)
	}
	p.inlineBuffer = out
	return out, nil
}

func (p *TranscodePipe) Finish() ([]byte, error) {
	if p.closed {
		return nil, io.ErrClosedPipe
	}
	p.closed = true
	if p.command != nil {
		_ = p.in.Close()
		err := p.command.Wait()
		p.cancel()
		p.release()
		data, outputErr := p.out.take()
		if err = errors.Join(outputErr, err); err != nil {
			return nil, err
		}
		if p.plan.Output.Format == "wav" {
			return wrapPCMInWAV(p.ctx, p.plan.Output, data)
		}
		return data, nil
	}
	if p.carry {
		return nil, errors.New("incomplete PCM sample")
	}
	if p.half {
		return upstream.AppendAudio(p.ctx, nil, appendSample(nil, p.plan.Output.Format, p.sample), maxTranscodedAudio)
	}
	return nil, nil
}

func wrapPCMInWAV(ctx context.Context, f Format, pcm []byte) ([]byte, error) {
	if len(pcm) == 0 || len(pcm)%(2*f.Channels) != 0 {
		return nil, invalidAudio
	}
	raw, err := upstream.AudioBuffer(ctx, nil, int64(44+len(pcm)), maxTranscodedAudio)
	if err != nil {
		return nil, err
	}
	raw = raw[:44+len(pcm)]
	le := binary.LittleEndian
	copy(raw, "RIFF")
	le.PutUint32(raw[4:], uint32(len(raw)-8))
	copy(raw[8:], "WAVEfmt ")
	le.PutUint32(raw[16:], 16)
	le.PutUint16(raw[20:], 1)
	le.PutUint16(raw[22:], uint16(f.Channels))
	le.PutUint32(raw[24:], uint32(f.SampleRate))
	le.PutUint32(raw[28:], uint32(f.SampleRate*f.Channels*2))
	le.PutUint16(raw[32:], uint16(f.Channels*2))
	le.PutUint16(raw[34:], 16)
	copy(raw[36:], "data")
	le.PutUint32(raw[40:], uint32(len(pcm)))
	copy(raw[44:], pcm)
	return raw, nil
}

func (p *TranscodePipe) Close() {
	if !p.closed && p.command != nil {
		p.cancel()
		_ = p.in.Close()
		_ = p.command.Wait()
		p.release()
	}
	p.closed = true
}

func appendSample(out []byte, format string, sample int16) []byte {
	switch format {
	case "pcm":
		return binary.LittleEndian.AppendUint16(out, uint16(sample))
	case "mulaw":
		mask := byte(0xff)
		n := int(sample)
		if n < 0 {
			mask, n = 0x7f, -n
		}
		n = min(n, 32635) + 132
		seg := bits.Len(uint(n)) - 8
		return append(out, byte(seg<<4|(n>>(seg+3))&15)^mask)
	default:
		mask := byte(0xd5)
		n := int(sample)
		if n < 0 {
			mask, n = 0x55, -n-1
		}
		seg := max(0, bits.Len(uint(n))-8)
		return append(out, byte(seg<<4|(n>>max(4, seg+3))&15)^mask)
	}
}

func decodeMuLaw(code byte) int16 {
	u := ^code
	n := ((int(u&15)<<3 + 132) << ((u >> 4) & 7)) - 132
	if u&0x80 != 0 {
		n = -n
	}
	return int16(n)
}

func decodeALaw(code byte) int16 {
	a := code ^ 0x55
	seg := (a >> 4) & 7
	n := int(a&15)<<4 + 8
	if seg != 0 {
		n = (n + 256) << (seg - 1)
	}
	if a&0x80 == 0 {
		n = -n
	}
	return int16(n)
}
