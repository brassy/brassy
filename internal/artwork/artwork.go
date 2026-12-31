// Package artwork stores album art by content hash, resizes it on demand and
// serves it over HTTP with long-lived cache headers.
package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // register decoder
	"image/jpeg"
	_ "image/png" // register decoder
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rs/zerolog"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register decoder

	"github.com/brassy/brassy/internal/scanner/meta"
	"github.com/brassy/brassy/internal/store"
	"github.com/brassy/brassy/internal/zipfs"
)

// Sizes are the resized variants that can be requested; other sizes snap to the next one up.
var Sizes = []int{64, 128, 300, 600, 1200}

// maxPixels bounds the memory needed to decode a cover: a small file can claim a huge image.
const maxPixels = 64_000_000

// Image is a decoded-and-hashed artwork candidate, prepared off the DB writer path.
type Image struct {
	Hash   string
	MIME   string
	Width  int
	Height int
	Color  string
	Data   []byte
}

// Service manages the on-disk artwork cache.
type Service struct {
	db    *store.DB
	dir   string
	log   zerolog.Logger
	locks sync.Map // cache key -> *sync.Mutex
}

// New creates a service caching under dataDir/art.
func New(db *store.DB, dataDir string, log zerolog.Logger) *Service {
	return &Service{db: db, dir: filepath.Join(dataDir, "art"), log: log}
}

// Prepare hashes and inspects image bytes. It returns nil for data that is not a decodable image
// or is larger than maxPixels.
func Prepare(data []byte, mime string) *Image {
	if len(data) == 0 {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil
	}
	sum := sha256.Sum256(data)
	img := &Image{Hash: hex.EncodeToString(sum[:]), Width: cfg.Width, Height: cfg.Height, Data: data}
	switch format {
	case "jpeg":
		img.MIME = "image/jpeg"
	case "png":
		img.MIME = "image/png"
	case "gif":
		img.MIME = "image/gif"
	case "webp":
		img.MIME = "image/webp"
	default:
		img.MIME = mime
	}
	if decoded, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		img.Color = DominantColor(decoded)
	}
	return img
}

// originalPath is where the original bytes of an image are kept.
func (s *Service) originalPath(hash string) string {
	return filepath.Join(s.dir, "orig", hash[:2], hash)
}

func (s *Service) resizedPath(hash string, size int) string {
	return filepath.Join(s.dir, fmt.Sprint(size), hash[:2], hash+".jpg")
}

// Save writes the original bytes to the cache unless they are already there.
func (s *Service) Save(img *Image) error {
	p := s.originalPath(img.Hash)
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	return writeAtomic(p, img.Data)
}

// Upsert records img in the artwork table and returns its id.
func Upsert(ctx context.Context, q store.Querier, img *Image, source, path string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `INSERT INTO artwork(hash, source, path, mime, width, height, color)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(hash) DO UPDATE SET path = excluded.path, source = excluded.source
		RETURNING id`, img.Hash, source, path, img.MIME, img.Width, img.Height, nullStr(img.Color)).Scan(&id)
	return id, err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// record is an artwork row.
type record struct {
	hash, source, path, mime string
}

func (s *Service) lookup(ctx context.Context, id int64) (record, error) {
	var r record
	var path sql.NullString
	err := s.db.R.QueryRowContext(ctx, `SELECT hash, source, path, mime FROM artwork WHERE id = ?`, id).
		Scan(&r.hash, &r.source, &path, &r.mime)
	r.path = path.String
	return r, err
}

// original returns the original image bytes, re-extracting them from the
// source file if the cache was cleared.
func (s *Service) original(r record) ([]byte, error) {
	if b, err := os.ReadFile(s.originalPath(r.hash)); err == nil {
		return b, nil
	}
	var data []byte
	switch r.source {
	case "folder":
		b, err := zipfs.ReadFile(r.path)
		if err != nil {
			return nil, err
		}
		data = b
	default:
		info, err := meta.ReadFile(r.path)
		if err != nil {
			return nil, err
		}
		if info.Picture == nil {
			return nil, errors.New("embedded picture no longer present")
		}
		data = info.Picture.Data
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != r.hash {
		return nil, errors.New("artwork source changed since the last scan")
	}
	_ = writeAtomic(s.originalPath(r.hash), data)
	return data, nil
}

// resized returns a JPEG no larger than size×size, generating and caching it on first use.
func (s *Service) resized(r record, size int) ([]byte, error) {
	p := s.resizedPath(r.hash, size)
	if b, err := os.ReadFile(p); err == nil {
		return b, nil
	}
	mu, _ := s.locks.LoadOrStore(p, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	defer s.locks.Delete(p)
	if b, err := os.ReadFile(p); err == nil {
		return b, nil
	}
	orig, err := s.original(r)
	if err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(orig))
	if err != nil {
		return nil, err
	}
	out, err := Resize(src, size)
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(p, out); err != nil {
		s.log.Warn().Err(err).Str("path", p).Msg("cannot cache resized artwork")
	}
	return out, nil
}

// Resize scales src to fit in size×size (never upscaling) and encodes it as JPEG.
func Resize(src image.Image, size int) ([]byte, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > size || h > size {
		if w >= h {
			h = max(1, h*size/w)
			w = size
		} else {
			w = max(1, w*size/h)
			h = size
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// JPEG has no alpha: composite onto black first.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DominantColor returns an accent colour (#rrggbb) for img, favouring saturated,
// mid-brightness pixels so that the result works as a UI accent.
func DominantColor(img image.Image) string {
	const n = 24
	small := image.NewRGBA(image.Rect(0, 0, n, n))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	var rs, gs, bs, ws float64
	var ra, ga, ba float64
	for i := 0; i < len(small.Pix); i += 4 {
		r, g, b := float64(small.Pix[i]), float64(small.Pix[i+1]), float64(small.Pix[i+2])
		ra, ga, ba = ra+r, ga+g, ba+b
		mx, mn := max(r, g, b), min(r, g, b)
		l := (mx + mn) / 2
		if mx == 0 || l < 25 || l > 235 {
			continue
		}
		sat := (mx - mn) / mx
		w := sat*sat + 0.01
		rs, gs, bs, ws = rs+r*w, gs+g*w, bs+b*w, ws+w
	}
	if ws < 0.5 { // nothing colourful: fall back to the plain average
		count := float64(n * n)
		return hexColor(ra/count, ga/count, ba/count)
	}
	return hexColor(rs/ws, gs/ws, bs/ws)
}

func hexColor(r, g, b float64) string {
	return fmt.Sprintf("#%02x%02x%02x", uint8(r+0.5), uint8(g+0.5), uint8(b+0.5))
}

// SnapSize maps a requested size to a cached variant; 0 means the original.
func SnapSize(n int) int {
	if n <= 0 {
		return 0
	}
	for _, s := range Sizes {
		if n <= s {
			return s
		}
	}
	return 0
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// folderArtNames are the base names (lower case, without extension) recognised as folder art,
// in order of preference.
var folderArtNames = []string{"cover", "folder", "front", "album", "albumart"}

var folderArtExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// FindFolderArt returns the preferred folder image among the file names in a directory.
func FindFolderArt(names []string) string {
	best, bestRank := "", len(folderArtNames)
	for _, name := range names {
		ext := strings.ToLower(filepath.Ext(name))
		if !folderArtExts[ext] || strings.HasPrefix(name, ".") {
			continue
		}
		base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		for rank, want := range folderArtNames {
			if (base == want || strings.HasPrefix(base, want+" ") || strings.HasPrefix(base, want+"_")) &&
				rank < bestRank {
				best, bestRank = name, rank
			}
		}
	}
	return best
}
