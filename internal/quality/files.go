package quality

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"cinearr/internal/i18n"
)

// What a download may hold. Its videos and its subtitles are imported, or taken
// from its RAR archives when it has no video beside them, a file that can run
// refuses it (FileRisk), and everything else is ignored: neither imported, nor
// opened, nor taken for the film. The same rules apply to what an archive holds.

// File-type safety lists from Radarr's FileExtensions.
var (
	DangerousExtensions  = set(".arj", ".lnk", ".lzh", ".ps1", ".scr", ".vbs", ".zipx")
	ExecutableExtensions = set(".bat", ".cmd", ".exe", ".sh")
	ArchiveExtensions    = set(".7z", ".bz2", ".gz", ".r00", ".rar", ".tar.bz2", ".tar.gz", ".tar", ".tb2", ".tbz2", ".tgz", ".zip")
)

// Extra extensions treated as unsafe in addition to Radarr's lists: they are
// never part of a film release and run something once opened. Left out on
// purpose: ".pl", which ends the name of a site as often as that of a script,
// and what the copy of a disc holds (".inf", ".crt").
var ExtraUnsafeExtensions = set(
	// Windows: programs, installers, libraries
	".com", ".pif", ".cpl", ".msi", ".msp", ".mst", ".msu", ".msix", ".msixbundle", ".appx", ".appxbundle", ".appinstaller",
	".application", ".appref-ms", ".gadget", ".xbap", ".dll", ".ocx", ".sys", ".drv",
	// Windows: scripts, and the files that start a command or change a setting
	".js", ".jse", ".vb", ".vbe", ".ws", ".wsc", ".wsf", ".wsh", ".sct", ".hta", ".ps1xml", ".ps2", ".ps2xml", ".psc1", ".psc2",
	".psd1", ".psm1", ".chm", ".hlp", ".msc", ".reg", ".scf", ".shb", ".shs", ".job", ".ins", ".isp", ".diagcab", ".wsb", ".rdp",
	".library-ms", ".search-ms", ".searchconnector-ms", ".settingcontent-ms", ".theme", ".themepack", ".deskthemepack",
	// macOS
	".app", ".dmg", ".pkg", ".mpkg", ".command", ".tool", ".terminal", ".scpt", ".applescript", ".fileloc", ".inetloc", ".mobileconfig", ".dylib",
	// Linux
	".bash", ".csh", ".fish", ".ksh", ".zsh", ".run", ".appimage", ".deb", ".rpm", ".flatpak", ".flatpakref", ".flatpakrepo", ".snap", ".desktop", ".so",
	// phones
	".apk", ".apkm", ".apks", ".xapk", ".aab", ".ipa",
	// other languages
	".jar", ".jnlp", ".py", ".pyc", ".pyw", ".pyz", ".pyzw", ".rb", ".lua", ".ahk", ".au3",
	// documents that hold programs
	".docm", ".dotm", ".xla", ".xlam", ".xll", ".xlsb", ".xlsm", ".xltm", ".potm", ".ppam", ".ppsm", ".pptm", ".sldm", ".iqy", ".slk",
)

// programFolders are the folders macOS opens as one program.
var programFolders = set(".action", ".app", ".kext", ".mpkg", ".pkg", ".prefpane", ".saver", ".scptd", ".workflow")

// extraArchives are the archives beside those of Radarr's list; archivePart
// matches the parts of one ("film.r01", "film.z01", "film.7z.001").
var (
	extraArchives = set(".ace", ".alz", ".arc", ".br", ".cab", ".cpio", ".egg", ".lha", ".lz", ".lz4", ".lzma", ".lzo", ".sit", ".sitx",
		".taz", ".tlz", ".txz", ".tzst", ".xar", ".xz", ".z", ".zoo", ".zst")
	archivePart = regexp.MustCompile(`^\.([rsz]\d\d|0\d\d)$`)
)

// downloadVideos are the videos taken from a download, in the formats
// mediainfo.CheckVideo recognises. A library may hold others (mediaExtensions),
// such as the image of a disc.
var downloadVideos = set(".mkv", ".mk3d", ".webm", ".mp4", ".m4v", ".mov", ".qt", ".3gp", ".avi", ".divx", ".xvid", ".bivx", ".ts", ".m2ts",
	".vob", ".mpg", ".mpeg", ".m2v", ".wmv", ".asf", ".dvr-ms", ".flv", ".ogm", ".ogv", ".rm", ".rmvb")

func set(v ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	return m
}

// Extension is the extension of a file as it will be on the disk, in lower
// case: the torrent clients leave out the separators and the characters that
// do not show, and Windows the dots and the spaces at the end.
func Extension(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '\\' || r == ':' || unicode.In(r, unicode.Cc, unicode.Cf) {
			return -1
		}
		return unicode.ToLower(r)
	}, path.Base(name))
	return path.Ext(strings.TrimRight(name, ". "))
}

// IsDownloadVideo reports whether a file of a download is one of its videos,
// by its name. The "._" files are what macOS writes beside the real ones.
func IsDownloadVideo(name string) bool {
	return downloadVideos[Extension(name)] && !strings.HasPrefix(path.Base(name), "._")
}

// FileRisk classifies a file by its path in a download (with slashes):
// "dangerous", "executable", "rejected" (by the user), "archive" or "". name
// is what to show: the file, or the folder that makes it dangerous.
func FileRisk(p string, rejected []string) (risk, name string) {
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if programFolders[Extension(dir)] {
			return "dangerous", path.Base(dir)
		}
	}
	name = path.Base(p)
	ext := Extension(name)
	switch {
	case DangerousExtensions[ext] || ExtraUnsafeExtensions[ext]:
		return "dangerous", name
	case ExecutableExtensions[ext]:
		return "executable", name
	case slices.Contains(rejected, ext):
		return "rejected", name
	case ArchiveExtensions[ext] || extraArchives[ext] || archivePart.MatchString(ext):
		return "archive", name
	}
	return "", name
}

// Refusal tells the user why a file of this risk refuses a release, "" when it
// does not: an archive alone is judged by the caller.
func Refusal(risk, name string) string {
	switch risk {
	case "dangerous":
		return i18n.Tf("potentially dangerous file: %s", name)
	case "executable":
		return i18n.Tf("executable file: %s", name)
	case "rejected":
		return i18n.Tf("file with an extension refused in the settings: %s", name)
	}
	return ""
}

// IsSample reports whether a video, by its path in a download (with slashes), is
// an extract of the film or of the episode: its name says so, or its folder.
func IsSample(p string) bool {
	p = strings.ToLower(p)
	return strings.Contains(path.Base(p), "sample") || strings.HasPrefix(p, "sample/") || strings.Contains(p, "/sample/")
}

// rarPart is the number of a volume named "film.part01.rar"; the older names are
// "film.rar" then "film.r00".
var (
	rarPart = regexp.MustCompile(`\.part(\d+)\.rar$`)
	rarNext = regexp.MustCompile(`^\.[rs]\d\d$`)
)

// RARVolume reports whether a file is, by its name, a volume of a RAR archive, and
// the one that opens it.
func RARVolume(name string) (volume, first bool) {
	ext := Extension(name)
	if ext != ".rar" {
		return rarNext.MatchString(ext), false
	}
	m := rarPart.FindStringSubmatch(strings.ToLower(strings.TrimRight(name, ". ")))
	if m == nil {
		return true, true
	}
	n, _ := strconv.Atoi(m[1])
	return true, n == 1
}

var extensionSyntax = regexp.MustCompile(`^\.[a-z0-9][a-z0-9_-]{0,15}$`)

// NormalizeExtensions cleans a list of extensions typed by the user
// ("ISO", "*.img", ".wmv") into ".iso", ".img", ".wmv".
func NormalizeExtensions(list []string) ([]string, error) {
	out := []string{}
	for _, e := range list {
		e = strings.ToLower(strings.TrimSpace(e))
		e = "." + strings.TrimLeft(e, "*.")
		if e == "." {
			continue
		}
		if !extensionSyntax.MatchString(e) {
			return nil, i18n.Errorf("invalid file extension: %s", e)
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out, nil
}
