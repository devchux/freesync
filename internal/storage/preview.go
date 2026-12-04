package storage

import (
	"path"
	"strings"
)

var previewTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif",
	".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm",
	".heic": "image/heic", ".heif": "image/heif", ".pdf": "application/pdf",
	".mov": "video/quicktime", ".ogv": "video/ogg",
}

func PreviewContentType(key string) string {
	if contentType := previewTypes[strings.ToLower(path.Ext(key))]; contentType != "" {
		return contentType
	}
	switch strings.ToLower(path.Ext(key)) {
	case ".docx", ".xlsx", ".xls", ".ods", ".csv", ".tsv", ".txt", ".md", ".log",
		".json", ".xml", ".html", ".css", ".js", ".jsx", ".ts", ".tsx", ".go",
		".py", ".rs", ".java", ".c", ".cpp", ".h", ".sh", ".sql", ".yaml", ".yml", ".toml":
		return "application/octet-stream"
	}
	return ""
}
