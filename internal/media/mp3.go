package media

import (
	"encoding/binary"
	"time"
)

type mp3Parser struct {
	audioClock
	header                  [10]byte
	probe                   [192]byte
	have, need              int
	skip, captured          int
	frames, samplesPerFrame int
	delay, padding          int64
	declared                uint32
	isXing, trailing        bool
	footer                  bool
	tagVersion              byte
	capture                 bool
	xingOffset              int
}

func (p *mp3Parser) write(b []byte) error {
	for len(b) != 0 {
		if p.skip > 0 {
			n := min(p.skip, len(b))
			if p.capture {
				p.captured += copy(p.probe[p.captured:], b[:n])
			}
			p.skip -= n
			b = b[n:]
			if p.skip == 0 && p.samplesPerFrame != 0 {
				p.finishFrame()
			}
			continue
		}
		if p.trailing {
			return invalidAudio
		}
		n := copy(p.header[p.have:p.need], b)
		p.have += n
		b = b[n:]
		if p.have != p.need {
			continue
		}
		h := p.header[:p.need]
		switch {
		case p.footer:
			if string(h[:3]) != "3DI" || h[3] != p.tagVersion {
				return invalidAudio
			}
			p.footer = false
		case p.frames == 0 && string(h[:3]) == "ID3":
			if p.need == 4 {
				p.need = 10
				continue
			}
			if h[3] < 2 || h[3] > 4 || h[4] == 0xff {
				return invalidAudio
			}
			for _, value := range h[6:10] {
				if value&128 != 0 {
					return invalidAudio
				}
				p.skip = p.skip<<7 | int(value)
			}
			if h[3] == 4 && h[5]&16 != 0 {
				p.footer, p.tagVersion = true, h[3]
				p.have = 0
				continue
			}
		case p.frames > 0 && string(h[:3]) == "TAG":
			p.skip, p.trailing = 124, true
		default:
			if err := p.frameHeader(h[:4]); err != nil {
				return err
			}
		}
		p.have, p.need = 0, 4
	}
	return nil
}

var mpeg1Rates = [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
var mpeg2Rates = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
var mp3Rate = [...]int{44100, 48000, 32000}

func (p *mp3Parser) frameHeader(h []byte) error {
	version, layer := (h[1]>>3)&3, (h[1]>>1)&3
	bitrate, frequency := h[2]>>4, (h[2]>>2)&3
	if h[0] != 0xff || h[1]&0xe0 != 0xe0 || version == 1 || layer != 1 ||
		bitrate == 0 || bitrate == 15 || frequency == 3 || h[3]&3 == 2 {
		return invalidAudio
	}
	rate := mp3Rate[frequency]
	channels := 2
	if h[3]>>6 == 3 {
		channels = 1
	}
	samples, kbps, side := 1152, mpeg1Rates[bitrate], 32
	if channels == 1 {
		side = 17
	}
	if version != 3 {
		rate /= 2
		if version == 0 {
			rate /= 2
		}
		samples, kbps, side = 576, mpeg2Rates[bitrate], 17
		if channels == 1 {
			side = 9
		}
	}
	if err := p.tuple(rate, channels, "mp3"); err != nil {
		return err
	}
	length := (samples/8)*1000*kbps/rate + int((h[2]>>1)&1)
	if h[1]&1 == 0 {
		side += 2
	}
	if length < 4+side {
		return invalidAudio
	}
	p.capture, p.captured, p.xingOffset = p.frames == 0, 0, side
	p.skip, p.samplesPerFrame = length-4, samples
	return nil
}

func (p *mp3Parser) finishFrame() {
	p.frames++
	if p.capture {
		p.capture = false
		if p.xing() {
			p.isXing = true
			p.samplesPerFrame = 0
			return
		}
	}
	p.samples += int64(p.samplesPerFrame)
	p.samplesPerFrame = 0
}

func (p *mp3Parser) xing() bool {
	if p.captured < p.xingOffset+8 {
		return false
	}
	b := p.probe[p.xingOffset:p.captured]
	if string(b[:4]) != "Xing" && string(b[:4]) != "Info" {
		return false
	}
	flags := binary.BigEndian.Uint32(b[4:8])
	pos := 8
	if flags&1 != 0 && len(b) >= 12 {
		p.declared = binary.BigEndian.Uint32(b[8:12])
		pos += 4
	}
	if flags&2 != 0 {
		pos += 4
	}
	if flags&4 != 0 {
		pos += 100
	}
	if flags&8 != 0 {
		pos += 4
	}
	if len(b) >= pos+24 {
		encoder := string(b[pos : pos+4])
		if encoder == "LAME" || encoder == "Lavc" || encoder == "Lavf" {
			a, m, z := b[pos+21], b[pos+22], b[pos+23]
			p.delay, p.padding = int64(a)<<4|int64(m>>4), int64(m&15)<<8|int64(z)
		}
	}
	return true
}

func (p *mp3Parser) duration() time.Duration {
	clock := p.audioClock
	clock.samples -= p.delay
	// End padding can only be removed once all advertised frames arrived.
	if p.declared != 0 && uint32(p.frames-1) == p.declared {
		clock.samples -= p.padding
	}
	return clock.duration()
}

func (p *mp3Parser) info() (Info, error) {
	if p.have != 0 || p.skip != 0 || p.footer || p.samples == 0 ||
		(p.isXing && p.declared != 0 && uint32(p.frames-1) != p.declared) {
		return Info{}, invalidAudio
	}
	clock := p.audioClock
	clock.samples -= p.delay + p.padding
	return clock.info()
}
