package media

type flacSubPhase uint8

const (
	subHeader flacSubPhase = iota
	subWasted
	subSkip
	subPrecision
	subRiceHeader
	subRiceParam
	subRiceEscape
	subRiceUnary
	subRiceRemainder
	subDone
)

type flacBody struct {
	phase, afterSkip      flacSubPhase
	kind, width, order    int
	left, partitions      int
	partSize, partSamples int
	riceWidth, rice       int
	unary                 uint64
}

func (p *flacParser) beginSubframe() {
	width := p.depth
	if (p.assignment == 8 || p.assignment == 10) && p.channel == 1 ||
		p.assignment == 9 && p.channel == 0 {
		width++
	}
	p.body = flacBody{phase: subHeader, width: width}
}

func (p *flacParser) readBody() error {
	s := &p.body
	for {
		switch s.phase {
		case subHeader:
			v, ok := p.takeBits(8)
			if !ok {
				return nil
			}
			s.kind = int(v>>1) & 63
			if v&128 != 0 || (s.kind >= 2 && s.kind <= 7) || (s.kind >= 13 && s.kind <= 31) {
				return invalidAudio
			}
			if v&1 != 0 {
				s.width--
				s.phase = subWasted
				continue
			}
			if err := p.subframePayload(); err != nil {
				return err
			}
		case subWasted:
			v, ok := p.takeBits(1)
			if !ok {
				return nil
			}
			if s.width <= 0 {
				return invalidAudio
			}
			if v == 0 {
				s.width--
			} else if err := p.subframePayload(); err != nil {
				return err
			}
		case subSkip:
			n := min(p.bitlen, s.left)
			p.bitlen -= n
			s.left -= n
			if s.left > 0 {
				return nil
			}
			s.phase = s.afterSkip
		case subPrecision:
			v, ok := p.takeBits(9)
			if !ok {
				return nil
			}
			if v>>5 == 15 || v&16 != 0 {
				return invalidAudio
			}
			s.skip((1+int(v>>5))*s.order, subRiceHeader)
		case subRiceHeader:
			v, ok := p.takeBits(6)
			if !ok {
				return nil
			}
			if v>>4 > 1 {
				return invalidAudio
			}
			s.riceWidth = 4 + int(v>>4)
			s.partitions = 1 << (v & 15)
			s.partSize = p.block / s.partitions
			if p.block%s.partitions != 0 || s.partSize <= s.order {
				return invalidAudio
			}
			s.partSamples = s.partSize - s.order
			s.phase = subRiceParam
		case subRiceParam:
			v, ok := p.takeBits(s.riceWidth)
			if !ok {
				return nil
			}
			s.rice = int(v)
			if s.rice == (1<<s.riceWidth)-1 {
				s.phase = subRiceEscape
			} else {
				s.unary = 0
				s.phase = subRiceUnary
			}
		case subRiceEscape:
			v, ok := p.takeBits(5)
			if !ok {
				return nil
			}
			n := int(v) * s.partSamples
			s.nextPartition()
			s.skip(n, s.phase)
		case subRiceUnary:
			v, ok := p.takeBits(1)
			if !ok {
				return nil
			}
			if v == 0 {
				s.unary++
				if s.unary > 0xfffffffe>>s.rice {
					return invalidAudio
				}
			} else {
				s.phase = subRiceRemainder
			}
		case subRiceRemainder:
			v, ok := p.takeBits(s.rice)
			if !ok {
				return nil
			}
			if (s.unary<<s.rice | v) >= 0xffffffff {
				return invalidAudio
			}
			s.partSamples--
			if s.partSamples == 0 {
				s.nextPartition()
			} else {
				s.unary = 0
				s.phase = subRiceUnary
			}
		case subDone:
			p.channel++
			if p.channel != p.format.Channels {
				p.beginSubframe()
				continue
			}
			if padding, _ := p.takeBits(p.bitlen); padding != 0 {
				return invalidAudio
			}
			p.phase, p.have, p.need = flacFooter, 0, 2
			return nil
		}
	}
}

func (p *flacParser) subframePayload() error {
	s := &p.body
	switch {
	case s.kind == 0:
		s.skip(s.width, subDone)
	case s.kind == 1:
		s.skip(s.width*p.block, subDone)
	case s.kind < 32:
		s.order = s.kind & 7
		if s.order >= p.block {
			return invalidAudio
		}
		s.skip(s.width*s.order, subRiceHeader)
	default:
		s.order = (s.kind & 31) + 1
		if s.order >= p.block {
			return invalidAudio
		}
		s.skip(s.width*s.order, subPrecision)
	}
	return nil
}

func (p *flacParser) takeBits(n int) (uint64, bool) {
	if p.bitlen < n {
		return 0, false
	}
	p.bitlen -= n
	return (p.bitbuf >> p.bitlen) & ((1 << n) - 1), true
}

func (s *flacBody) skip(n int, phase flacSubPhase) {
	s.left, s.phase, s.afterSkip = n, subSkip, phase
}

func (s *flacBody) nextPartition() {
	s.partitions--
	s.phase = subDone
	if s.partitions != 0 {
		s.partSamples = s.partSize
		s.phase = subRiceParam
	}
}
