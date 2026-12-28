package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// ThumbMaxDimension is the default maximum width/height for catalog grid thumbnails.
	ThumbMaxDimension = 512
	// EmbedMaxDimension is the maximum width/height sent to multimodal embedding backends.
	EmbedMaxDimension = 1024

	embedRawPassthroughLimit = 512 * 1024
)

type thumbLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	thumbLocksMu sync.Mutex
	thumbLocks   = make(map[string]*thumbLockEntry)
	thumbSem     = make(chan struct{}, 4)
)

func lockThumbKey(key string) func() {
	thumbLocksMu.Lock()
	entry, ok := thumbLocks[key]
	if !ok {
		entry = &thumbLockEntry{}
		thumbLocks[key] = entry
	}
	entry.refs++
	thumbLocksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		thumbLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(thumbLocks, key)
		}
		thumbLocksMu.Unlock()
	}
}

// ThumbnailLockCount returns the number of currently tracked per-key thumbnail locks.
// Intended for diagnostics and leak-prevention tests.
func ThumbnailLockCount() int {
	thumbLocksMu.Lock()
	defer thumbLocksMu.Unlock()
	return len(thumbLocks)
}

// ThumbnailCachePath returns the deterministic JPEG cache path for a media file thumbnail.
func ThumbnailCachePath(cacheDir, absPath string, size int64, modTime time.Time) string {
	sum := sha256.Sum256([]byte(absPath))
	cacheName := fmt.Sprintf("%x-%d-%d.jpg", sum, size, modTime.UnixNano())
	return filepath.Join(cacheDir, "thumbs", cacheName)
}

// IsVideoThumbnailExt reports whether the given file extension should be thumbnailed via first-frame extraction.
func IsVideoThumbnailExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".mp4", ".webm", ".mov", ".m4v", ".mkv", ".gif":
		return true
	default:
		return false
	}
}

// EnsureThumbnail returns the path to a cached JPEG thumbnail for absPath, creating it atomically if missing.
// Supports PNG, JPEG, WebP, GIF, and video containers (via ffmpeg first-frame extraction).
func EnsureThumbnail(ctx context.Context, absPath, cacheDir string, maxDim int) (string, error) {
	if maxDim <= 0 {
		maxDim = ThumbMaxDimension
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", os.ErrNotExist
	}

	cachePath := ThumbnailCachePath(cacheDir, absPath, info.Size(), info.ModTime())
	if _, err := os.Stat(cachePath); err == nil {
		return cachePath, nil
	}

	unlock := lockThumbKey(filepath.Base(cachePath))
	defer unlock()

	if _, err := os.Stat(cachePath); err == nil {
		return cachePath, nil
	}

	select {
	case thumbSem <- struct{}{}:
		defer func() { <-thumbSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	if _, err := os.Stat(cachePath); err == nil {
		return cachePath, nil
	}

	if err := os.MkdirAll(filepath.Dir(cachePath), 0755); err != nil {
		return "", err
	}

	var img image.Image
	if IsVideoThumbnailExt(filepath.Ext(absPath)) {
		frameBytes, err := extractVideoFirstFrame(ctx, absPath)
		if err != nil {
			return "", err
		}
		img, _, err = image.Decode(bytes.NewReader(frameBytes))
		if err != nil {
			return "", err
		}
	} else {
		f, err := os.Open(absPath)
		if err != nil {
			return "", err
		}
		img, _, err = image.Decode(f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	}

	out := scaleOverDark(img, maxDim)
	if err := writeAtomicJPEG(cachePath, out, 82); err != nil {
		return "", err
	}
	return cachePath, nil
}

// EncodeResizedJPEGForEmbedding decodes absPath and returns a resized JPEG (max dimension maxDim)
// suitable for multimodal embedding requests. Small files within maxDim and 512 KB are returned directly.
func EncodeResizedJPEGForEmbedding(absPath string, maxDim int) ([]byte, error) {
	if maxDim <= 0 {
		maxDim = EmbedMaxDimension
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	cfg, _, cfgErr := image.DecodeConfig(f)
	_ = f.Close()
	if cfgErr == nil && cfg.Width > 0 && cfg.Height > 0 &&
		cfg.Width <= maxDim && cfg.Height <= maxDim && info.Size() <= embedRawPassthroughLimit {
		return os.ReadFile(absPath)
	}

	f, err = os.Open(absPath)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	_ = f.Close()
	if err != nil {
		return nil, err
	}

	out := scaleOverDark(img, maxDim)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func scaleOverDark(src image.Image, maxDim int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}

	scale := math.Min(float64(maxDim)/float64(sw), float64(maxDim)/float64(sh))
	if scale > 1 {
		scale = 1
	}
	dw := int(math.Round(float64(sw) * scale))
	dh := int(math.Round(float64(sh) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	bg := color.RGBA{R: 13, G: 13, B: 15, A: 255}
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, sb, xdraw.Over, nil)
	return dst
}

func writeAtomicJPEG(dstPath string, img image.Image, quality int) error {
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "thumb-*.jpg")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	encErr := jpeg.Encode(tmp, img, &jpeg.Options{Quality: quality})
	closeErr := tmp.Close()
	if encErr != nil {
		_ = os.Remove(tmpName)
		return encErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpName)
		return closeErr
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
