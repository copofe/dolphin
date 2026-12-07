package media

import (
	"encoding/binary"
	"math/bits"
)

type flacPhase uint8

const (
	flacMagic flacPhase = iota
	flacMetadata
	flacStreamInfo
	flacSkipMetadata
	flacHeader
	flacSubframes
	flacFooter
)

type flacParser struct {
	audioClock
	header                     [34]byte
	phase                      flacPhase
	have, need                 int
	lastMetadata, streamInfo   bool
	depth, minBlock, maxBlock  int
	declared, frames           int64
	fixedBlock, previousBlock  int
	variable                   bool
	block, assignment, channel int
	crc                        uint16
	bitbuf                     uint64
	bitlen                     int
	body                       flacBody
}

func (p *flacParser) write(b []byte) error {
	for len(b) != 0 {
		if p.phase == flacSkipMetadata {
			n := min(p.need, len(b))
			p.need -= n
			b = b[n:]
			if p.need == 0 {
				p.nextMetadata()
			}
			continue
		}
		if p.phase == flacSubframes {
			v := b[0]
			b = b[1:]
			p.crc = flacCRC16(p.crc, v)
			p.bitbuf = p.bitbuf<<8 | uint64(v)
			p.bitlen += 8
			if err := p.readBody(); err != nil {
				return err
			}
			continue
		}
		n := copy(p.header[p.have:p.need], b)
		p.have += n
		b = b[n:]
		if p.have != p.need {
			continue
		}
		switch p.phase {
		case flacMagic:
			if string(p.header[:4]) != "fLaC" {
				return invalidAudio
			}
			p.phase = flacMetadata
		case flacMetadata:
			h := p.header[:4]
			n := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
			p.lastMetadata = h[0]&128 != 0
			switch h[0] & 127 {
			case 0:
				if p.streamInfo || n != 34 {
					return invalidAudio
				}
				p.phase, p.have, p.need = flacStreamInfo, 0, n
			case 127:
				return invalidAudio
			default:
				if !p.streamInfo {
					return invalidAudio
				}
				p.phase, p.have, p.need = flacSkipMetadata, 0, n
				if n == 0 {
					p.nextMetadata()
				}
			}
			continue
		case flacStreamInfo:
			if err := p.readStreamInfo(); err != nil {
				return err
			}
			p.nextMetadata()
			continue
		case flacHeader:
			if err := p.readHeader(); err != nil {
				return err
			}
			continue
		case flacFooter:
			if binary.BigEndian.Uint16(p.header[:2]) != p.crc {
				return invalidAudio
			}
			p.samples += int64(p.block)
			p.frames++
			p.previousBlock = p.block
			p.phase, p.have, p.need = flacHeader, 0, 4
			continue
		}
		p.have, p.need = 0, 4
	}
	return nil
}

func (p *flacParser) nextMetadata() {
	p.phase, p.have, p.need = flacMetadata, 0, 4
	if p.lastMetadata {
		p.phase = flacHeader
	}
}

func (p *flacParser) readStreamInfo() error {
	h := p.header[:34]
	p.minBlock, p.maxBlock = int(binary.BigEndian.Uint16(h[:2])), int(binary.BigEndian.Uint16(h[2:4]))
	packed := binary.BigEndian.Uint64(h[10:18])
	p.depth = 1 + int((packed>>36)&31)
	p.declared = int64(packed & ((1 << 36) - 1))
	if p.minBlock < 16 || p.maxBlock < p.minBlock || p.depth < 4 {
		return invalidAudio
	}
	p.streamInfo = true
	return p.tuple(int(packed>>44), 1+int((packed>>41)&7), "flac")
}

func (p *flacParser) readHeader() error {
	h := p.header[:]
	blockCode, rateCode := h[2]>>4, h[2]&15
	channels, depthCode := int(h[3]>>4), (h[3]>>1)&7
	if p.need == 4 {
		if h[0] != 0xff || h[1]&0xfe != 0xf8 || blockCode == 0 || rateCode == 15 ||
			h[3]&1 != 0 || channels > 10 || depthCode == 3 {
			return invalidAudio
		}
		p.need = 5
		return nil
	}
	width := 1
	if h[4]&128 != 0 {
		width = bits.LeadingZeros8(^h[4])
		if width < 2 || width > 7 {
			return invalidAudio
		}
	}
	blockExt := 0
	if blockCode == 6 || blockCode == 7 {
		blockExt = int(blockCode) - 5
	}
	rateExt := 0
	switch rateCode {
	case 12:
		rateExt = 1
	case 13, 14:
		rateExt = 2
	}
	end := 4 + width + blockExt + rateExt
	p.need = end + 1
	if p.have < p.need {
		return nil
	}
	number := int64(h[4])
	if width > 1 {
		number &= (1 << (7 - width)) - 1
		for _, v := range h[5 : 4+width] {
			if v&0xc0 != 0x80 {
				return invalidAudio
			}
			number = number<<6 | int64(v&63)
		}
		if number < [...]int64{0, 0, 1 << 7, 1 << 11, 1 << 16, 1 << 21, 1 << 26, 1 << 31}[width] {
			return invalidAudio
		}
	}
	var crc8 uint8
	p.crc = 0
	for _, v := range h[:end+1] {
		p.crc = flacCRC16(p.crc, v)
		crc8 ^= v
		for range 8 {
			if crc8&128 != 0 {
				crc8 = crc8<<1 ^ 7
			} else {
				crc8 <<= 1
			}
		}
	}
	if crc8 != 0 {
		return invalidAudio
	}
	block := 0
	i := 4 + width
	switch {
	case blockCode == 1:
		block = 192
	case blockCode <= 5:
		block = 576 << (blockCode - 2)
	case blockCode == 6:
		block = 1 + int(h[i])
	case blockCode == 7:
		block = 1 + int(binary.BigEndian.Uint16(h[i:]))
	default:
		block = 256 << (blockCode - 8)
	}
	i += blockExt
	rate := [...]int{p.format.SampleRate, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000, 0, 0, 0}[rateCode]
	switch rateCode {
	case 12:
		rate = 1000 * int(h[i])
	case 13:
		rate = int(binary.BigEndian.Uint16(h[i:]))
	case 14:
		rate = 10 * int(binary.BigEndian.Uint16(h[i:]))
	}
	depth := [...]int{p.depth, 8, 12, 0, 16, 20, 24, 32}[depthCode]
	channelCount := channels + 1
	if channels >= 8 {
		channelCount = 2
	}
	variable := h[1]&1 != 0
	if p.frames == 0 {
		p.variable, p.fixedBlock = variable, block
	}
	if rate != p.format.SampleRate || depth != p.depth || channelCount != p.format.Channels ||
		block > p.maxBlock || p.samples+int64(block) > (1<<36)-1 || (p.declared != 0 && p.samples+int64(block) > p.declared) ||
		variable != p.variable || (p.frames != 0 && p.previousBlock < p.minBlock) {
		return invalidAudio
	}
	if variable {
		if number != p.samples {
			return invalidAudio
		}
	} else if number != p.frames || number >= 1<<31 || block > p.fixedBlock || (p.frames != 0 && p.previousBlock != p.fixedBlock) {
		return invalidAudio
	}
	p.block, p.assignment, p.channel = block, channels, 0
	p.phase = flacSubframes
	p.bitbuf, p.bitlen = 0, 0
	p.beginSubframe()
	return nil
}

func flacCRC16(crc uint16, b byte) uint16 {
	crc ^= uint16(b) << 8
	for range 8 {
		if crc&0x8000 != 0 {
			crc = crc<<1 ^ 0x8005
		} else {
			crc <<= 1
		}
	}
	return crc
}

func (p *flacParser) info() (Info, error) {
	if p.phase != flacHeader || p.have != 0 || p.frames == 0 ||
		(p.declared != 0 && p.declared != p.samples) {
		return Info{}, invalidAudio
	}
	return p.audioClock.info()
}
