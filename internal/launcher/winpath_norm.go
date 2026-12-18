package launcher

import (
	"strings"
	"unicode/utf16"
)

const win32MaxPathUTF16 = 259 // Leave 1 code unit for trailing NUL within MAX_PATH (260).

var winReservedDeviceNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {}, "COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {}, "LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// NormalizeWindowsVerbatimPathForLegacyConsumer strips the Windows extended-length verbatim
// prefix (`\\?\` or `\\?\UNC\`) ONLY for explicit legacy Win32/C++ consumers (e.g. llama-server
// CLI arguments or Win32 AF_UNIX socket paths) AND ONLY when all safety/equivalence invariants hold:
//  1. The path actually starts with `\\?\` (regular paths and `\\.\` device paths are untouched).
//  2. The stripped result fits within Win32 MAX_PATH (<= 259 UTF-16 code units).
//  3. Stripping preserves exact Win32 path semantics: no forward slashes, no empty interior segments,
//     no `.` or `..` segments, no trailing space or dot on any segment, and no reserved DOS device names.
//
// If ANY condition fails (including genuinely long paths > 259 UTF-16 units), the original verbatim
// path is returned unchanged so valid long paths are never corrupted (v0.5.1 Batch 3.1).
func NormalizeWindowsVerbatimPathForLegacyConsumer(raw string) string {
	if !strings.HasPrefix(raw, `\\?\`) {
		return raw
	}
	rest := raw[4:]
	var candidate string
	var tail string

	switch {
	case len(rest) >= 4 && strings.EqualFold(rest[:4], `UNC\`):
		uncBody := rest[4:]
		if uncBody == "" {
			return raw
		}
		candidate = `\\` + uncBody
		tail = uncBody
	case len(rest) >= 3 && isASCIIAlpha(rest[0]) && rest[1] == ':' && rest[2] == '\\':
		candidate = rest
		tail = rest[3:]
	default:
		// Non-drive / non-UNC verbatim namespace (e.g. \\?\Volume{...}\) — keep intact.
		return raw
	}

	if len(utf16.Encode([]rune(candidate))) > win32MaxPathUTF16 {
		return raw
	}
	// Forward slashes are treated literally under \\?\ but converted to separators in Win32 paths.
	if strings.ContainsRune(candidate, '/') {
		return raw
	}

	// Validate UNC server\share structure and all path segments for exact semantic equivalence.
	segments := strings.Split(tail, `\`)
	if strings.HasPrefix(candidate, `\\`) {
		if len(segments) < 2 || segments[0] == "" || segments[1] == "" {
			return raw
		}
	}
	for i, seg := range segments {
		// Allow a single trailing slash on directory roots (e.g. C:\ or C:\dir\).
		if seg == "" {
			if i == len(segments)-1 && tail != "" {
				continue
			}
			// Interior double-backslash (e.g. C:\a\\b) is semantically distinct in verbatim paths.
			if !(len(segments) == 1 && seg == "") {
				return raw
			}
			continue
		}
		if seg == "." || seg == ".." {
			return raw
		}
		last := seg[len(seg)-1]
		if last == ' ' || last == '.' {
			return raw
		}
		base := seg
		if dot := strings.IndexByte(base, '.'); dot >= 0 {
			base = base[:dot]
		}
		if _, reserved := winReservedDeviceNames[strings.ToUpper(base)]; reserved {
			return raw
		}
	}
	return candidate
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}
