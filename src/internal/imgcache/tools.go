package imgcache

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"path"
	"strings"
)

var supportedImageExts = []string{
	".png",
	".jpg",
	".jpeg",
	".webp",
	".gif",
	".svg",
	".ico",
}

func strToMD5(str string) string {
	md5Hasher := md5.New()
	md5Hasher.Write([]byte(str))
	return hex.EncodeToString(md5Hasher.Sum(nil))
}

func indexOfString(str string, slice []string) int {
	for i, v := range slice {
		if str == v {
			return i
		}
	}
	return -1
}

func removeAllStringFromSlice(str string, slice []string) []string {
	out := slice[:0]
	for _, v := range slice {
		if v != str {
			out = append(out, v)
		}
	}
	return out
}

func isValidImageExt(ext string) bool {
	ext = strings.ToLower(ext)
	for _, candidate := range supportedImageExts {
		if ext == candidate {
			return true
		}
	}
	return false
}

func validURLImageExt(urlPath string) string {
	ext := strings.ToLower(path.Ext(urlPath))
	if isValidImageExt(ext) {
		return ext
	}
	return ""
}

func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

func parseMediaType(contentType string) string {
	mediaType := strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.IndexByte(mediaType, ';'); idx >= 0 {
		mediaType = strings.TrimSpace(mediaType[:idx])
	}
	return mediaType
}

func trimBOMAndLeadingSpace(data []byte) []byte {
	if bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		data = data[3:]
	}
	return bytes.TrimLeft(data, " \t\r\n")
}

func isHTMLPayload(data []byte, contentType string) bool {
	switch parseMediaType(contentType) {
	case "text/html", "application/xhtml+xml":
		return true
	}

	trimmed := trimBOMAndLeadingSpace(data)
	limit := len(trimmed)
	if limit > 512 {
		limit = 512
	}
	head := strings.ToLower(string(trimmed[:limit]))

	if strings.HasPrefix(head, "<!doctype html") ||
		strings.HasPrefix(head, "<html") ||
		strings.HasPrefix(head, "<head") ||
		strings.HasPrefix(head, "<body") ||
		strings.Contains(head, "<html") {
		return true
	}
	if strings.HasPrefix(head, "<!doctype") && !strings.Contains(head, "svg") {
		return true
	}
	return false
}

func looksLikeSVG(data []byte) bool {
	trimmed := trimBOMAndLeadingSpace(data)
	if len(trimmed) < 5 {
		return false
	}
	limit := len(trimmed)
	if limit > 4096 {
		limit = 4096
	}
	sample := strings.ToLower(string(trimmed[:limit]))
	if strings.Contains(sample, "<html") || strings.Contains(sample, "<!doctype html") {
		return false
	}
	if !strings.HasPrefix(sample, "<svg") &&
		!strings.HasPrefix(sample, "<?xml") &&
		!strings.HasPrefix(sample, "<!doctype") &&
		!strings.HasPrefix(sample, "<!--") {
		return false
	}
	idx := strings.Index(sample, "<svg")
	if idx == -1 {
		return false
	}
	after := idx + 4
	if after >= len(sample) {
		return false
	}
	next := sample[after]
	return next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '>' || next == '/' || next == ':'
}

func detectImageMagicExt(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return ".png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg"
	case len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return ".gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp"
	case len(data) >= 6 && bytes.Equal(data[:4], []byte{0x00, 0x00, 0x01, 0x00}) && (data[4] != 0 || data[5] != 0):
		return ".ico"
	case looksLikeSVG(data):
		return ".svg"
	default:
		return ""
	}
}

func validateAndResolveExt(data []byte, contentType string, urlExt string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty response body")
	}
	if isHTMLPayload(data, contentType) {
		return "", errors.New("html error page rejected")
	}

	magicExt := detectImageMagicExt(data)
	if magicExt == "" {
		return "", errors.New("response is not a recognized image")
	}

	// Preserve .jpeg if the URL explicitly used it for JPEG bytes; otherwise use the
	// actual payload format so served Content-Type always matches the cached bytes.
	if magicExt == ".jpg" && urlExt == ".jpeg" {
		return ".jpeg", nil
	}
	return magicExt, nil
}
