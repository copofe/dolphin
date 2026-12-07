package media

import "slices"

// FileProbeFormats adds one container-level proof when no explicit audio
// tuple already exercises the declared file input format.
func FileProbeFormats(formats []Format, inputs []string) []Format {
	out := slices.Clone(formats)
	for _, name := range inputs {
		if !slices.ContainsFunc(out, func(f Format) bool { return f.Format == name }) {
			out = append(out, Format{Format: name})
		}
	}
	return out
}
