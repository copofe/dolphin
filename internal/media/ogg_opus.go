package media

import (
	"encoding/binary"
	"math"
)

var oggCRC = func() [256]uint32 {
	var table [256]uint32
	for i := range table {
		crc := uint32(i) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
		table[i] = crc
	}
	return table
}()

func updateOgg(crc uint32, b []byte) uint32 {
	for _, v := range b {
		crc = crc<<8 ^ oggCRC[byte(crc>>24)^v]
	}
	return crc
}

type oggParser struct {
	audioClock
	header                 [27]byte
	lacing                 [255]byte
	prefix                 [29]byte
	headerN, laceN         int
	segment, remain        int
	packetBytes, packets   int64
	decodedPage, granule   int64
	preSkip                int64
	serial, seq, crc, want uint32
	pageHeader, continued  bool
	audioGranule, ended    bool
	tags                   opusTags
}

func (p *oggParser) write(b []byte) error {
	for len(b) > 0 || p.pageHeader {
		if p.ended {
			if len(b) != 0 {
				return invalidAudio
			}
			break
		}
		if p.headerN < len(p.header) {
			n := copy(p.header[p.headerN:], b)
			p.headerN += n
			b = b[n:]
			if p.headerN < len(p.header) {
				break
			}
			if err := p.startPage(); err != nil {
				return err
			}
		}
		laceCount := int(p.header[26])
		if p.laceN < laceCount {
			n := copy(p.lacing[p.laceN:laceCount], b)
			p.crc = updateOgg(p.crc, b[:n])
			p.laceN += n
			b = b[n:]
			if p.laceN < laceCount {
				break
			}
			p.remain = int(p.lacing[0])
		}
		for p.segment < laceCount {
			n := min(len(b), p.remain)
			if n == 0 && p.remain != 0 {
				return nil
			}
			part := b[:n]
			if err := p.packetPart(part); err != nil {
				return err
			}
			p.crc = updateOgg(p.crc, part)
			b = b[n:]
			p.remain -= n
			if p.remain != 0 {
				return nil
			}
			p.continued = p.lacing[p.segment] == 255
			if !p.continued {
				if err := p.endPacket(); err != nil {
					return err
				}
			}
			p.segment++
			if p.segment < laceCount {
				p.remain = int(p.lacing[p.segment])
			}
		}
		if err := p.endPage(); err != nil {
			return err
		}
	}
	return nil
}

func (p *oggParser) startPage() error {
	h := p.header[:]
	le := binary.LittleEndian
	flags := h[5]
	serial, seq := le.Uint32(h[14:18]), le.Uint32(h[18:22])
	if string(h[:4]) != "OggS" || h[4] != 0 || flags&^7 != 0 || (flags&1 != 0) != p.continued {
		return invalidAudio
	}
	if p.packets == 0 {
		if flags != 2 || seq != 0 || h[26] != 1 {
			return invalidAudio
		}
		p.serial = serial
	} else if flags&2 != 0 || serial != p.serial || seq != p.seq+1 {
		return invalidAudio
	}
	p.seq, p.want = seq, le.Uint32(h[22:26])
	clear(h[22:26])
	p.crc = updateOgg(0, h)
	p.pageHeader = true
	return nil
}

func (p *oggParser) packetPart(b []byte) error {
	if p.packets == 1 {
		if err := p.tags.write(b); err != nil {
			return err
		}
	} else if p.packetBytes < int64(len(p.prefix)) {
		copy(p.prefix[p.packetBytes:], b)
	}
	p.packetBytes += int64(len(b))
	return nil
}

func (p *oggParser) endPacket() error {
	switch p.packets {
	case 0:
		if err := p.opusHead(); err != nil {
			return err
		}
	case 1:
		if p.tags.phase != opusTagPadding || p.segment+1 != int(p.header[26]) {
			return invalidAudio
		}
	default:
		toc := p.prefix[0]
		if p.packetBytes == 0 || toc&3 == 3 && p.packetBytes < 2 {
			return invalidAudio
		}
		frames := 1
		switch toc & 3 {
		case 1, 2:
			frames = 2
		case 3:
			frames = int(p.prefix[1] & 63)
		}
		config := toc >> 3
		var samples int
		switch {
		case config >= 16:
			samples = 120 << (config & 3)
		case config >= 12:
			samples = 480 << (config & 1)
		default:
			samples = [...]int{480, 960, 1920, 2880}[config&3]
		}
		if frames == 0 || frames*samples > 5760 {
			return invalidAudio
		}
		p.decodedPage += int64(frames * samples)
	}
	p.packets++
	p.packetBytes = 0
	return nil
}

func (p *oggParser) opusHead() error {
	h := p.prefix[:]
	channels := int(h[9])
	if p.packetBytes < 19 || string(h[:8]) != "OpusHead" || h[8] == 0 || h[8] > 15 {
		return invalidAudio
	}
	switch h[18] {
	case 0:
		if channels > 2 || (h[8] == 1 && p.packetBytes != 19) {
			return invalidAudio
		}
	case 1, 255:
		if channels > 8 || p.packetBytes < int64(21+channels) || h[19] == 0 || h[20] > h[19] || int(h[19])+int(h[20]) > 255 {
			return invalidAudio
		}
		for _, index := range h[21 : 21+channels] {
			if index != 255 && int(index) >= int(h[19])+int(h[20]) {
				return invalidAudio
			}
		}
	default:
		return invalidAudio
	}
	p.preSkip = int64(binary.LittleEndian.Uint16(h[10:12]))
	return p.tuple(48000, channels, "opus")
}

func (p *oggParser) endPage() error {
	if p.crc != p.want {
		return invalidAudio
	}
	g := int64(binary.LittleEndian.Uint64(p.header[6:14]))
	eos := p.header[5]&4 != 0
	switch {
	case p.packets <= 2:
		if p.packets == 0 || (p.packets == 2 && g != 0) ||
			(p.packets == 1 && g != 0 && !(p.continued && g == -1)) || eos {
			return invalidAudio
		}
	case p.decodedPage == 0:
		if g != -1 || eos {
			return invalidAudio
		}
	default:
		if g < 0 || g > math.MaxInt64/int64(1e9)*48000 ||
			(p.audioGranule && (g < p.granule || g-p.granule > p.decodedPage || (!eos && g-p.granule != p.decodedPage))) ||
			(!p.audioGranule && !eos && g < p.decodedPage) {
			return invalidAudio
		}
		p.granule, p.audioGranule = g, true
		p.samples = max(0, g-p.preSkip)
	}
	if eos && (p.continued || p.samples == 0) {
		return invalidAudio
	}
	p.ended = eos
	p.headerN, p.laceN, p.segment, p.remain, p.decodedPage = 0, 0, 0, 0, 0
	p.pageHeader = false
	return nil
}

func (p *oggParser) info() (Info, error) {
	if !p.ended {
		return Info{}, invalidAudio
	}
	return p.audioClock.info()
}

const (
	opusTagMagic = iota
	opusTagVendorLen
	opusTagVendor
	opusTagCount
	opusTagCommentLen
	opusTagComment
	opusTagPadding
)

type opusTags struct {
	phase    int
	have     int
	buf      [8]byte
	left     uint32
	comments uint32
}

func (t *opusTags) write(b []byte) error {
	for len(b) != 0 {
		switch t.phase {
		case opusTagPadding:
			return nil
		case opusTagVendor, opusTagComment:
			n := min(len(b), int(t.left))
			t.left -= uint32(n)
			b = b[n:]
		default:
			need := 4
			if t.phase == opusTagMagic {
				need = 8
			}
			n := copy(t.buf[t.have:need], b)
			t.have += n
			b = b[n:]
			if t.have != need {
				continue
			}
			t.have = 0
			value := binary.LittleEndian.Uint32(t.buf[:4])
			switch t.phase {
			case opusTagMagic:
				if string(t.buf[:]) != "OpusTags" {
					return invalidAudio
				}
				t.phase = opusTagVendorLen
			case opusTagVendorLen:
				t.phase, t.left = opusTagVendor, value
			case opusTagCount:
				t.comments = value
				t.phase = opusTagCommentLen
				if t.comments == 0 {
					t.phase = opusTagPadding
				}
			case opusTagCommentLen:
				t.phase, t.left = opusTagComment, value
			}
		}
		if t.left == 0 {
			switch t.phase {
			case opusTagVendor:
				t.phase = opusTagCount
			case opusTagComment:
				t.comments--
				t.phase = opusTagCommentLen
				if t.comments == 0 {
					t.phase = opusTagPadding
				}
			}
		}
	}
	return nil
}
