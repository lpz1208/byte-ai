package filetype

import (
	"os"
	"strings"
)

// BOM is the UTF-8 Byte Order Mark character (U+FEFF).
var BOM = string([]byte{0xEF, 0xBB, 0xBF})

// SplitBOM separates a UTF-8 BOM from the beginning of a text string.
// Returns whether a BOM was present and the content without the BOM.
func SplitBOM(text string) (bom bool, content string) {
	if strings.HasPrefix(text, BOM) {
		return true, text[len(BOM):]
	}
	return false, text
}

// JoinBOM adds a UTF-8 BOM to the text if bom is true.
// Any existing BOM in the text is stripped first to avoid duplicates.
func JoinBOM(text string, bom bool) string {
	_, content := SplitBOM(text)
	if bom {
		return BOM + content
	}
	return content
}

// HasBOM checks whether a file has a UTF-8 BOM by reading its first few bytes.
// Returns false if the file does not exist or cannot be read.
func HasBOM(filePath string) bool {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	return strings.HasPrefix(string(data), BOM)
}
