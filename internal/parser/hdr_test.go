package parser

import (
	"strings"
	"testing"
)

func TestParseHDR(t *testing.T) {
	for name, want := range map[string]string{
		// each way to write them
		"Dune.2021.2160p.BluRay.HDR.x265-GRP":             "HDR",
		"Dune.2021.2160p.BluRay.HDR10.x265-GRP":           "HDR10",
		"Dune.2021.2160p.BluRay.HDR10+.x265-GRP":          "HDR10+",
		"Dune.2021.2160p.BluRay.HDR10Plus.x265-GRP":       "HDR10+",
		"Dune.2021.2160p.BluRay.HDR10P.x265-GRP":          "HDR10+",
		"Dune 2021 2160p BluRay HDR10 Plus x265":          "HDR10+",
		"Dune.2021.2160p.WEB-DL.HLG.H.265-GRP":            "HLG",
		"Dune.2021.2160p.WEB-DL.DV.H.265-GRP":             "Dolby Vision",
		"Dune.2021.2160p.WEB-DL.DoVi.H.265-GRP":           "Dolby Vision",
		"Dune 2021 2160p WEB-DL Dolby Vision H.265-GRP":   "Dolby Vision",
		"Dune.2021.2160p.WEB-DL.Dolby.Vision.H.265-GRP":   "Dolby Vision",
		"Dune.2021.2160p.WEB-DL.DolbyVision.H.265-GRP":    "Dolby Vision",
		"Dune.2021.2160p.WEB-DL.DV.HDR10.H.265-GRP":       "Dolby Vision HDR10",
		"Dune.2021.2160p.WEB-DL.HDR10+DV.H.265-GRP":       "Dolby Vision HDR10+",
		"Dune.2021.HDR.DV.2160p.WEB.H265-GRP":             "Dolby Vision HDR",
		"Dune_(2021)_2160p_[DV_HDR10+]":                   "Dolby Vision HDR10+",
		"dune.2021.2160p.hdr.hdr10.hlg.dv":                "Dolby Vision HDR10",
		"1917.2019.2160p.UHD.BluRay.HDR10.x265-GRP":       "HDR10",
		"Blade.Runner.2049.2017.2160p.HDR.x265-GRP":       "HDR",
		"Severance.S02E05.2160p.WEB-DL.DV.HDR.H.265-GRP":  "Dolby Vision HDR",
		"Severance.S02.HDR10.2022.2160p.WEB-DL-GRP":       "HDR10",
		"Severance 1x02 HLG 2160p":                        "HLG",
		"Severance.Saison.2.MULTi.2160p.HDR.WEB.x265-GRP": "HDR",
		"[Group] Some Anime - 05 [2160p HDR10]":           "HDR10",
		"Dune.2160p.UHD.BluRay.HDR.x265-GRP":              "HDR", // without a year
		// an image that is not in HDR, or a word of the title
		"Dune.2021.2160p.UHD.BluRay.SDR.x265-GRP":     "",
		"Dune.2021.1080p.BluRay.x264-GRP":             "",
		"Dune.2021.FRENCH.DVDRip.XviD-GRP":            "",
		"Dune.2021.MULTi.DVD-R":                       "",
		"Dune.2021.HDRip.x264-GRP":                    "",
		"DV.2019.1080p.WEB-DL.H264-GRP":               "",
		"The.HDR.Story.2020.1080p.BluRay.x264-GRP":    "",
		"HDR10.and.DV.S01E03.1080p.WEB.H264-GRP":      "",
		"The HDR Story (2020)":                        "",
		"The.HDR.Story.1080p.BluRay.x264-GRP":         "",
		"2001.HDR.Nights.2020.1080p.BluRay.x264-GRP":  "",
		"Dolby Vision, a history 2018 1080p WEB h264": "",
		"HDR": "",
		"":    "",
	} {
		if got := strings.Join(ParseHDR(name), " "); got != want {
			t.Errorf("%s: %q instead of %q", name, got, want)
		}
	}
}
