package learning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxImageBytes is the largest picture a tutorial can show (spec §29.3).
const MaxImageBytes = 2 << 20

// imageTypes are the pictures kept: raster only, since an SVG can carry
// script.
var imageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// Image is an uploaded picture, named by the SHA-256 of its bytes.
type Image struct {
	ID          string
	ContentType string
	Data        []byte
}

// ImageOf checks a picture's bytes and names it, without storing it. Its
// type is read from the bytes, never taken from the uploader.
func ImageOf(data []byte) (Image, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return Image{}, &Problem{Code: "invalid", Message: "An image must be 1 byte to 2 MB."}
	}
	kind := http.DetectContentType(data)
	if !slices.Contains(imageTypes, kind) {
		return Image{}, &Problem{Code: "invalid", Message: "An image must be a PNG, JPEG, GIF or WebP file."}
	}
	sum := sha256.Sum256(data)
	return Image{ID: hex.EncodeToString(sum[:]), ContentType: kind, Data: data}, nil
}

// SaveImage checks and stores a picture; storing one twice keeps one copy.
func (p *Progress) SaveImage(ctx context.Context, data []byte) (Image, error) {
	img, err := ImageOf(data)
	if err != nil {
		return Image{}, err
	}
	if err := store.New(p.pool).InsertTutorialImage(ctx, store.InsertTutorialImageParams{ID: img.ID, ContentType: img.ContentType, Data: img.Data}); err != nil {
		return Image{}, fmt.Errorf("learning: save image: %w", err)
	}
	return img, nil
}

// ImageByID is a stored picture; ErrNotFound when there is none.
func (p *Progress) ImageByID(ctx context.Context, id string) (Image, error) {
	if !imagePattern.MatchString(id) {
		return Image{}, ErrNotFound
	}
	r, err := store.New(p.pool).TutorialImage(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	if err != nil {
		return Image{}, fmt.Errorf("learning: image: %w", err)
	}
	return Image{ID: r.ID, ContentType: r.ContentType, Data: r.Data}, nil
}
