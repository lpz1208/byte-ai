package filetype

import (
	"path/filepath"
	"strings"
)

// FileType classifies a file as text, binary, or image.
type FileType int

const (
	TypeText   FileType = iota
	TypeBinary
	TypeImage
)

// Comprehensive binary extension set (~100 extensions).
// Based on OpenCode's binary detection in file/index.ts.
var binaryExts = map[string]bool{
	// Executables & native
	"exe": true, "dll": true, "pdb": true, "bin": true, "so": true,
	"dylib": true, "o": true, "a": true, "lib": true,

	// Audio
	"wav": true, "mp3": true, "ogg": true, "oga": true, "ogv": true,
	"ogx": true, "flac": true, "aac": true, "wma": true, "m4a": true,
	"weba": true,

	// Video
	"mp4": true, "avi": true, "mov": true, "wmv": true, "flv": true,
	"webm": true, "mkv": true,

	// Archives
	"zip": true, "tar": true, "gz": true, "gzip": true, "bz": true,
	"bz2": true, "bzip": true, "bzip2": true, "7z": true, "rar": true,
	"xz": true, "lz": true, "z": true,

	// Documents
	"pdf": true, "doc": true, "docx": true, "ppt": true, "pptx": true,
	"xls": true, "xlsx": true,

	// Disk images
	"dmg": true, "iso": true, "img": true, "vmdk": true,

	// Fonts
	"ttf": true, "otf": true, "woff": true, "woff2": true, "eot": true,

	// Databases
	"sqlite": true, "db": true, "mdb": true,

	// Mobile packages
	"apk": true, "ipa": true, "aab": true, "xapk": true,

	// OS packages
	"app": true, "pkg": true, "deb": true, "rpm": true, "snap": true,
	"flatpak": true, "appimage": true, "msi": true, "msp": true,

	// JVM
	"jar": true, "war": true, "ear": true, "class": true,
	"kotlin_module": true, "dex": true, "vdex": true, "odex": true,
	"oat": true, "art": true,

	// Low-level / system
	"wasm": true, "wat": true, "bc": true, "ll": true, "s": true,
	"ko": true, "sys": true, "drv": true, "efi": true, "rom": true,
	"com": true,
}

// Image extensions that should be treated as viewable images.
var imageExts = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "bmp": true,
	"webp": true, "ico": true,
	"tif": true, "tiff": true, "svg": true, "svgz": true,
	"avif": true, "apng": true, "jxl": true,
	"heic": true, "heif": true,
	"raw": true, "cr2": true, "nef": true, "arw": true,
	"dng": true, "orf": true, "raf": true, "pef": true, "x3f": true,
}

// Text extensions for known source and config files.
var textExts = map[string]bool{
	"ts": true, "tsx": true, "mts": true, "cts": true,
	"js": true, "jsx": true, "mjs": true, "cjs": true,
	"sh": true, "bash": true, "zsh": true, "fish": true,
	"ps1": true, "psm1": true, "cmd": true, "bat": true,
	"json": true, "jsonc": true, "json5": true,
	"yaml": true, "yml": true, "toml": true,
	"md": true, "mdx": true, "txt": true, "xml": true,
	"html": true, "htm": true,
	"css": true, "scss": true, "sass": true, "less": true,
	"graphql": true, "gql": true, "sql": true,
	"ini": true, "cfg": true, "conf": true, "env": true,
	"go": true, "py": true, "pyi": true, "pyx": true,
	"rs": true, "java": true, "kt": true, "kts": true,
	"c": true, "h": true, "cpp": true, "cc": true, "cxx": true,
	"hpp": true, "hxx": true,
	"cs": true, "fs": true, "fsx": true,
	"rb": true, "rake": true, "gemspec": true,
	"php": true, "phtml": true,
	"swift": true, "scala": true, "clj": true, "cljs": true,
	"lua": true, "r": true, "R": true, "jl": true,
	"dart": true, "ex": true, "exs": true, "eex": true,
	"erl": true, "hrl": true,
	"vue": true, "svelte": true, "astro": true,
	"proto": true, "tf": true, "hcl": true,
	"cmake": true, "makefile": true, "mk": true,
	"lock": true, "mod": true, "sum": true,
}

// Well-known text file names that don't have extensions.
var textNames = map[string]bool{
	"dockerfile":     true,
	"makefile":       true,
	".gitignore":     true,
	".gitattributes": true,
	".editorconfig":  true,
	".npmrc":         true,
	".nvmrc":         true,
	".prettierrc":    true,
	".eslintrc":      true,
	".env":           true,
	".babelrc":       true,
	".eslintignore":  true,
	".prettierignore": true,
}

// MIME type mapping for image files.
var imageMimeTypes = map[string]string{
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"bmp":  "image/bmp",
	"webp": "image/webp",
	"ico":  "image/x-icon",
	"tif":  "image/tiff",
	"tiff": "image/tiff",
	"svg":  "image/svg+xml",
	"svgz": "image/svg+xml",
	"avif": "image/avif",
	"apng": "image/apng",
	"jxl":  "image/jxl",
	"heic": "image/heic",
	"heif": "image/heif",
}

// ext returns the lowercase file extension without the dot.
func ext(file string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(file), "."))
}

// name returns the lowercase base name of the file.
func name(file string) string {
	return strings.ToLower(filepath.Base(file))
}

// IsImageByExtension checks if the file is an image based on its extension.
func IsImageByExtension(file string) bool {
	return imageExts[ext(file)]
}

// IsBinaryByExtension checks if the file is binary based on its extension.
func IsBinaryByExtension(file string) bool {
	return binaryExts[ext(file)]
}

// IsTextByExtension checks if the file is known text based on its extension.
func IsTextByExtension(file string) bool {
	return textExts[ext(file)]
}

// IsTextByName checks if the file is known text based on its name (no-extension files).
func IsTextByName(file string) bool {
	return textNames[name(file)]
}

// GetImageMimeType returns the MIME type for an image file, or an empty string.
func GetImageMimeType(file string) string {
	return imageMimeTypes[ext(file)]
}

// Detect returns the file type based on extension analysis.
func Detect(file string) FileType {
	if IsImageByExtension(file) {
		return TypeImage
	}
	knownText := IsTextByExtension(file) || IsTextByName(file)
	if IsBinaryByExtension(file) && !knownText {
		return TypeBinary
	}
	return TypeText
}

// IsBinaryContent performs content-based binary detection by sampling
// the first 512 bytes of data. Returns true if the content appears binary.
func IsBinaryContent(data []byte) bool {
	if len(data) == 0 {
		return false
	}

	// Sample up to 512 bytes
	sampleLen := len(data)
	if sampleLen > 512 {
		sampleLen = 512
	}
	sample := data[:sampleLen]

	nonPrintableCount := 0
	for _, b := range sample {
		// Null byte detection: any null byte = binary
		if b == 0 {
			return true
		}
		// Count non-printable characters (excluding common whitespace)
		if b < 9 || (b > 13 && b < 32) {
			nonPrintableCount++
		}
	}

	// Heuristic: >30% non-printable characters = binary
	return float64(nonPrintableCount)/float64(sampleLen) > 0.3
}
