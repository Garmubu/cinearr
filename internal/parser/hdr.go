package parser

import (
	"regexp"
	"strings"

	"cinearr/internal/quality"
)

// Formats of HDR told by the name of a release, only to be shown: the score
// has its own term (decision.HDRTerm), which counts the same names, HLG and
// Dolby Vision left aside.
var (
	hdr10PlusRe   = regexp.MustCompile(`(?i)\bHDR10(?:\+|(?:P|[ .-]?Plus)\b)`)
	hdr10Re       = regexp.MustCompile(`(?i)\bHDR10\b`)
	hlgRe         = regexp.MustCompile(`(?i)\bHLG\b`)
	hdrRe         = regexp.MustCompile(`(?i)\bHDR\b`)
	dolbyVisionRe = regexp.MustCompile(`(?i)\b(?:DV|DoVi|Dolby[ .-]?Vision)\b`)

	// what ends the title of a series, that of a film, or else any title
	seasonEndRe = regexp.MustCompile(`(?i)\b(?:` + seasonWord + `[ .-]?\d{1,2}(?:[ .-]?E\d{1,3}|\b)|\d{1,2}x\d{2,3}\b)`)
	yearRe      = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
	pictureRe   = regexp.MustCompile(`(?i)\b(?:\d{3,4}[pi]|4K|UHD|Blu-?ray|WEB(?:-?DL|-?Rip)?|HDTV|Remux|[xh]\.?26[45]|HEVC)\b`)
)

// ParseHDR reads the formats of HDR in the name of a release: Dolby Vision
// first, then the most precise of the others. The title does not count.
func ParseHDR(name string) []string {
	about := afterTitle(strings.ReplaceAll(name, "_", " "))
	var out []string
	if dolbyVisionRe.MatchString(about) {
		out = append(out, quality.DolbyVision)
	}
	switch {
	case hdr10PlusRe.MatchString(about):
		out = append(out, quality.HDR10Plus)
	case hdr10Re.MatchString(about):
		out = append(out, quality.HDR10)
	case hlgRe.MatchString(about):
		out = append(out, quality.HLG)
	case hdrRe.MatchString(about):
		out = append(out, quality.HDR)
	}
	return out
}

// afterTitle returns what follows the title in the name of a release: its
// season or its year ends it, or else the description of the picture.
func afterTitle(name string) string {
	if m := seasonEndRe.FindStringIndex(name); m != nil {
		return name[m[1]:]
	}
	picture := pictureRe.FindStringIndex(name)
	end := len(name)
	if picture != nil {
		end = picture[0]
	}
	// the last year before the picture: the others belong to the title
	if years := yearRe.FindAllStringIndex(name[:end], -1); len(years) > 0 {
		return name[years[len(years)-1][1]:]
	}
	return name[end:]
}
