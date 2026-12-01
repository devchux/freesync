package dashboard

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg" // Register JPEG decoding.
	"image/png"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/service"
)

const (
	maxPreviewBytes  = 5 << 20
	maxPreviewPixels = 16_000_000
	previewEdge      = 192
)

var previewSlots = make(chan struct{}, 4)

func (d *dashboardStorage) previewFile(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ConnectionID string `json:"connectionId"`
		Passphrase   string `json:"passphrase"`
		Path         string `json:"path"`
	}
	if !localJSON(w, r, &input) {
		return
	}
	if !fs.ValidPath(input.Path) || input.Path == "." {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch strings.ToLower(path.Ext(input.Path)) {
	case ".jpg", ".jpeg", ".png", ".gif":
	default:
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	select {
	case previewSlots <- struct{}{}:
		defer func() { <-previewSlots }()
	case <-ctx.Done():
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}

	cfg, err := savedStorage(d.dir, input.ConnectionID, input.Passphrase)
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	file, err := store.Stat(ctx, input.Path)
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if file.Size <= 0 || file.Size > maxPreviewBytes {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	data := make([]byte, int(file.Size))
	disk, _ := cache.OpenDisk(config.StorageCachePath(d.dir, cfg.StorageConfig))
	if disk != nil {
		defer disk.Close()
	}
	reader := cache.NewReader(ctx, store, disk, 30*time.Second)
	if n, err := reader.Read(ctx, file, new(cache.ReadPattern), 0, data); err != nil || n != len(data) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "gif") ||
		config.Height <= 0 || config.Width <= 0 || config.Width > maxPreviewPixels/config.Height {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	original, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	bounds := original.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	longest := max(width, height)
	width, height = max(1, width*min(longest, previewEdge)/longest), max(1, height*min(longest, previewEdge)/longest)
	thumbnail := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			thumbnail.Set(x, y, original.At(bounds.Min.X+x*bounds.Dx()/width, bounds.Min.Y+y*bounds.Dy()/height))
		}
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = png.Encode(w, thumbnail)
}
