package learning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // decoders for Redraw
	"image/jpeg"
	"image/png"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/webp" // the standard library reads no WebP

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

// maxImagePixels bounds what decoding an upload may allocate, as the
// download preview's does.
const maxImagePixels = 16_000_000

// Redraw decodes an uploaded picture and writes it again, so only its pixels
// are kept: bytes hidden behind the image and metadata such as a photo's
// place and author are dropped (spec §31). A JPEG stays a JPEG. Everything
// else comes back as a PNG: Go writes no WebP, and holds every frame of a GIF
// animation in memory before it knows how many there are, so a GIF is kept
// as its first frame.
func Redraw(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return nil, &Problem{Code: "invalid", Message: "An image must be 1 byte to 2 MB."}
	}
	unreadable := &Problem{Code: "invalid", Message: "An image must be a PNG, JPEG, GIF or WebP file that can be read."}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !slices.Contains(imageTypes, "image/"+format) {
		return nil, unreadable
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxImagePixels {
		return nil, &Problem{Code: "invalid", Message: "An image can have at most 16 million pixels."}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, unreadable
	}
	var out bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img)
	}
	if err != nil {
		return nil, fmt.Errorf("learning: redraw image: %w", err)
	}
	if out.Len() > MaxImageBytes {
		return nil, &Problem{Code: "invalid", Message: "Drawn again without its extra data, this image is over 2 MB. Make it smaller, or save it as a JPEG."}
	}
	return out.Bytes(), nil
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
