package media

import "encoding/binary"

type wavPhase uint8

const (
	wavRIFF wavPhase = iota
	wavChunk
	wavFormat
	wavSkip
	wavAudio
	wavDone
)

type wavParser struct {
	audioClock
	header     [16]byte
	phase      wavPhase
	have, need int
	remaining  int64
	chunk      int64
	audio      int64
	audioBytes int64
	frame      int64
	foundData  bool
}

func (p *wavParser) write(b []byte) error {
	le := binary.LittleEndian
	for len(b) > 0 {
		switch p.phase {
		case wavDone:
			return invalidAudio
		case wavSkip, wavAudio:
			n := min(int64(len(b)), p.chunk)
			p.chunk -= n
			if p.phase == wavAudio {
				used := min(n, p.audio)
				p.audio -= used
				p.audioBytes += used
				p.samples = p.audioBytes / p.frame
			}
			b = b[n:]
			if p.chunk == 0 {
				p.nextChunk()
			}
		default:
			n := copy(p.header[p.have:p.need], b)
			p.have += n
			b = b[n:]
			if p.have < p.need {
				continue
			}
			p.have = 0
			switch p.phase {
			case wavRIFF:
				if string(p.header[:4]) != "RIFF" || string(p.header[8:12]) != "WAVE" {
					return invalidAudio
				}
				p.remaining = int64(le.Uint32(p.header[4:8])) - 4
				if p.remaining < 0 {
					return invalidAudio
				}
				p.nextChunk()
			case wavChunk:
				length := int64(le.Uint32(p.header[4:8]))
				p.chunk = length + length%2
				p.remaining -= 8 + p.chunk
				if p.remaining < 0 {
					return invalidAudio
				}
				switch string(p.header[:4]) {
				case "fmt ":
					if length < 16 || p.frame != 0 {
						return invalidAudio
					}
					p.phase, p.need = wavFormat, 16
				case "data":
					if p.frame == 0 || p.foundData || length == 0 || length%p.frame != 0 {
						return invalidAudio
					}
					p.foundData = true
					p.phase, p.audio = wavAudio, length
				default:
					p.phase = wavSkip
				}
			case wavFormat:
				codec, f, frame, err := wavFormatInfo(p.header[:], le.Uint16(p.header[:]))
				if err != nil {
					return err
				}
				if err := p.tuple(f.SampleRate, f.Channels, codec); err != nil {
					return err
				}
				p.frame = int64(frame)
				p.chunk -= 16
				p.phase = wavSkip
			}
			if p.phase == wavSkip && p.chunk == 0 {
				p.nextChunk()
			}
		}
	}
	return nil
}

func (p *wavParser) nextChunk() {
	p.phase, p.need = wavChunk, 8
	if p.remaining == 0 {
		p.phase = wavDone
	}
}

func (p *wavParser) info() (Info, error) {
	if p.phase != wavDone || !p.foundData {
		return Info{}, invalidAudio
	}
	return p.audioClock.info()
}

func wavFormatInfo(fields []byte, format uint16) (string, Format, int, error) {
	le := binary.LittleEndian
	bits := le.Uint16(fields[14:])
	var codec string
	switch {
	case format == 1 && bits == 16:
		codec = "pcm"
	case format == 6 && bits == 8:
		codec = "alaw"
	case format == 7 && bits == 8:
		codec = "mulaw"
	default:
		return "", Format{}, 0, invalidAudio
	}
	f := Format{"wav", int(le.Uint32(fields[4:])), int(le.Uint16(fields[2:]))}
	frame := f.Channels * int(bits) / 8
	if uint64(le.Uint32(fields[8:])) != uint64(frame)*uint64(f.SampleRate) || int(le.Uint16(fields[12:])) != frame {
		return "", Format{}, 0, invalidAudio
	}
	return codec, f, frame, nil
}
