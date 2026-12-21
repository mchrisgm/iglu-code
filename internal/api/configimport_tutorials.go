package api

import (
	"net/http"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
)

// tutorialImages stores the pictures a bundle's tutorials show. An image is
// named by its hash, so one this Iglu holds is the same picture and is left.
func (im *importer) tutorialImages(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		id := o.Path[len("tutorial-images/"):]
		img, err := o.Value.(*configio.TutorialImageFile).Image(id)
		if err != nil {
			return &stepRefused{o.Path, err.Error()}
		}
		if _, err := im.s.learning.SaveImage(im.ctx, img.Data); err != nil {
			return err
		}
		im.s.record(im.ctx, audit.Event{Action: "tutorial.image_upload", TargetType: "tutorial_image", TargetID: img.ID, Outcome: audit.Success,
			Details: map[string]any{"content_type": img.ContentType, "bytes": len(img.Data), "import": true}})
		if action == ImportResultAppliedActionKeepBoth {
			action = ImportResultAppliedActionUpdate // the same bytes: there is nothing to keep beside it
		}
		im.note(o.Path, action)
	}
	return nil
}

// tutorials publishes a bundle's custom tutorials through the tutorial
// routes, so validation, four-eyes publishing, versions and audit apply.
// A tutorial comes after the prerequisites the bundle also holds; keep
// both publishes "<id>-imported", and its copies' prerequisites follow.
func (im *importer) tutorials(objects []configio.Object) error {
	ordered := make([]configio.Object, 0, len(objects))
	placed := map[string]bool{}
	for len(ordered) < len(objects) {
		progressed := false
		for _, o := range objects {
			f := o.Value.(*configio.TutorialFile)
			t, err := f.Tutorial()
			if err != nil {
				return &stepRefused{o.Path, err.Error()}
			}
			if placed[t.ID] {
				continue
			}
			ready := !slices.ContainsFunc(t.Prerequisites, func(p string) bool {
				return !placed[p] && slices.ContainsFunc(objects, func(x configio.Object) bool { return x.Path == "tutorials/"+p })
			})
			if ready {
				ordered, placed[t.ID], progressed = append(ordered, o), true, true
			}
		}
		if !progressed {
			return &stepRefused{"tutorials", "The bundle's tutorials list each other as prerequisites in a circle."}
		}
	}
	for _, o := range ordered {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		doc := map[string]any(*o.Value.(*configio.TutorialFile))
		id, _ := doc["id"].(string)
		if prereqs, ok := doc["prerequisites"].([]any); ok {
			for i, p := range prereqs {
				if s, ok := p.(string); ok {
					prereqs[i] = im.catalogueID("tutorials", s)
				}
			}
		}
		switch action {
		case ImportResultAppliedActionUpdate:
			c, err := im.s.learning.CustomOf(im.ctx, id)
			if err != nil {
				return err
			}
			if _, err := im.call(o.Path, "ChangeTutorial", http.MethodPut, "/api/admin/tutorials/"+id,
				map[string]any{"document": doc, "revision": c.Revision}); err != nil {
				return err
			}
		default:
			if action == ImportResultAppliedActionKeepBoth {
				if im.renamed["tutorials"] == nil {
					im.renamed["tutorials"] = map[string]string{}
				}
				im.renamed["tutorials"][id] = id + "-imported"
				doc["id"] = id + "-imported"
				doc["title"] = trimmed(doc["title"].(string), 120-len(" (imported)")) + " (imported)"
			}
			if _, err := im.call(o.Path, "CreateTutorial", http.MethodPost, "/api/admin/tutorials", map[string]any{"document": doc}); err != nil {
				return err
			}
		}
		im.note(o.Path, action)
	}
	return nil
}
