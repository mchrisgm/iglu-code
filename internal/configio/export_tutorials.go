package configio

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// tutorialFile is a custom tutorial in its own format, quiz answers
// included (spec §29.3: custom tutorials are part of configuration export).
// Required training is in the policies, which carry it.
type tutorialFile map[string]any

// Tutorial parses the file as the tutorial routes would.
func (f tutorialFile) Tutorial() (learning.Tutorial, error) {
	raw, err := json.Marshal(normal(map[string]any(f)))
	if err != nil {
		return learning.Tutorial{}, err
	}
	return learning.Parse(raw)
}

// tutorialImageFile is a picture a custom tutorial shows, named by its
// SHA-256 and carried as base64.
type tutorialImageFile struct {
	ContentType string `json:"content_type" yaml:"content_type"`
	Data        string `json:"data" yaml:"data"`
}

// Image is the picture, checked as an upload is and against its name.
func (f tutorialImageFile) Image(id string) (learning.Image, error) {
	data, err := base64.StdEncoding.DecodeString(f.Data)
	if err != nil {
		return learning.Image{}, errors.New("data is not base64")
	}
	img, err := learning.ImageOf(data)
	if err != nil {
		return learning.Image{}, err
	}
	if img.ID != id {
		return learning.Image{}, errors.New("the image's bytes do not match its name")
	}
	return img, nil
}

// tutorialFiles are the custom tutorials and the images they show.
func (e *Exporter) tutorialFiles(ctx context.Context, only string) ([]file, error) {
	q := store.New(e.Pool)
	rows, err := q.CustomTutorials(ctx)
	if err != nil {
		return nil, fmt.Errorf("configio: tutorials: %w", err)
	}
	var out []file
	images := map[string]bool{}
	for _, r := range rows {
		if only != "" && r.ID != only {
			continue
		}
		f := tutorialFile{}
		if err := json.Unmarshal(r.Document, &f); err != nil {
			return nil, fmt.Errorf("configio: tutorial %s: %w", r.ID, err)
		}
		out = append(out, file{kind: "tutorials", path: "tutorials/" + r.ID, object: &f})
		if t, err := f.Tutorial(); err == nil {
			for _, id := range t.Images() {
				images[id] = true
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(images)) {
		img, err := q.TutorialImage(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("configio: tutorial image %s: %w", id, err)
		}
		out = append(out, file{kind: "tutorial_images", path: "tutorial-images/" + id,
			object: &tutorialImageFile{ContentType: img.ContentType, Data: base64.StdEncoding.EncodeToString(img.Data)}})
	}
	return out, nil
}

// imagesHeld marks, as held, the images that a bundle's tutorials name and
// this Iglu already stores, since exports carry only tutorials' images.
func (e *Exporter) imagesHeld(ctx context.Context, have map[string]map[string]bool, objects []object) error {
	var named []string
	for _, o := range objects {
		if f, ok := o.value.(*tutorialFile); ok {
			if t, err := f.Tutorial(); err == nil {
				named = append(named, t.Images()...)
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	missing, err := store.New(e.Pool).TutorialImagesMissing(ctx, named)
	if err != nil {
		return fmt.Errorf("configio: tutorial images: %w", err)
	}
	if have["tutorial_images"] == nil {
		have["tutorial_images"] = map[string]bool{}
	}
	gone := map[string]bool{}
	for _, id := range missing {
		gone[id] = true
	}
	for _, id := range named {
		if !gone[id] {
			have["tutorial_images"][id] = true
		}
	}
	return nil
}
