package api

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sendImage(s *Server, body []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/admin/tutorial-images", bytes.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/octet-stream")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// Spec §29.3: tutorial images are uploaded, at most 2 MB each, and shown
// to the people taking the tutorial without being able to run anything.
func TestTutorialImagesAreUploadedCheckedAndServedSafely(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // learning.manage
	dave := signIn(t, s, "microsoft", "dave")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	// What an upload hides behind its pixels is not kept (spec §31).
	hidden := []byte("PK\x03\x04 a zip behind the picture")
	pic := append(b.Bytes(), hidden...)

	if rec := sendImage(s, pic, dave); rec.Code != http.StatusForbidden {
		t.Errorf("an upload without learning.manage = %d", rec.Code)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
	if rec := sendImage(s, svg, frank); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an SVG = %d %s", rec.Code, rec.Body)
	}
	if rec := sendImage(s, append(pic, make([]byte, 2<<20)...), frank); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("an image over 2 MB = %d", rec.Code)
	}
	rec := sendImage(s, pic, frank)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	got := decode[UploadTutorialImage201JSONResponse](t, rec)
	if len(got.Id) != 64 || got.ContentType != "image/png" || got.Bytes == 0 || got.Bytes >= len(pic) {
		t.Fatalf("uploaded = %+v", got)
	}
	if again := decode[UploadTutorialImage201JSONResponse](t, sendImage(s, pic, frank)); again.Id != got.Id {
		t.Error("the same picture should keep its id")
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'tutorial.image_upload' AND target_id = $1`, got.Id).Scan(&audited); err != nil || audited == 0 {
		t.Errorf("upload audit = %d (%v)", audited, err)
	}

	served := call(s, http.MethodGet, "/api/tutorial-images/"+got.Id, dave)
	if served.Code != http.StatusOK || served.Body.Len() != got.Bytes || bytes.Contains(served.Body.Bytes(), hidden) {
		t.Fatalf("serve = %d, %d bytes", served.Code, served.Body.Len())
	}
	if drawn, err := png.Decode(bytes.NewReader(served.Body.Bytes())); err != nil || drawn.Bounds().Dx() != 4 {
		t.Fatalf("the served picture: %v", err)
	}
	h := served.Header()
	if h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("served headers = %v", h)
	}
	if rec := call(s, http.MethodGet, "/api/tutorial-images/"+got.Id); rec.Code != http.StatusUnauthorized {
		t.Errorf("an image for nobody signed in = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/tutorial-images/"+strings.Repeat("0", 64), dave); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown image = %d", rec.Code)
	}

	// A step can show it only once it is uploaded, and needs words for it.
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	doc := func(image, alt string) string {
		return `{"document":{"id":"with-a-picture","version":1,"title":"With a picture","audience":["everyone"],"duration_min":1,` +
			`"steps":[{"title":"Look","image":"` + image + `","image_alt":"` + alt + `"}]}}`
	}
	if rec := send(s, http.MethodPost, "/api/admin/tutorials", doc(strings.Repeat("1", 64), "A chart"), frank); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a step naming a missing image = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/tutorials", doc(got.Id, "A chart of prices"), frank); rec.Code != http.StatusCreated {
		t.Fatalf("a step with an image = %d %s", rec.Code, rec.Body)
	}
	player := call(s, http.MethodGet, "/api/tutorials/with-a-picture", dave)
	if !strings.Contains(player.Body.String(), got.Id) || !strings.Contains(player.Body.String(), "A chart of prices") {
		t.Errorf("the player's step = %s", player.Body)
	}
}

// Spec §29.3: custom tutorials, with their pictures, are part of
// configuration export and import (§13.4).
func TestCustomTutorialsTravelInConfigurationBundles(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	ctx := t.Context()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	pic := decode[UploadTutorialImage201JSONResponse](t, sendImage(s, b.Bytes(), carol)).Id
	for _, d := range []string{
		`{"id":"desk-basics","version":1,"title":"Desk basics","audience":["everyone"],"duration_min":2,"steps":[{"title":"Look","image":"` + pic + `","image_alt":"The desk"},{"title":"Quiz","quiz":{"question":"Which?","options":["a","b"],"answer":1}}]}`,
		`{"id":"desk-advanced","version":1,"title":"Desk advanced","audience":["everyone"],"duration_min":2,"prerequisites":["desk-basics"],"steps":[{"title":"More"}]}`,
	} {
		if rec := send(s, http.MethodPost, "/api/admin/tutorials", `{"document":`+d+`}`, carol); rec.Code != http.StatusCreated {
			t.Fatalf("create = %d %s", rec.Code, rec.Body)
		}
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["tutorials"]}`, carol).Body.Bytes()
	if _, err := pool.Exec(ctx, `DELETE FROM custom_tutorials; DELETE FROM tutorial_images`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if len(v.Problems) > 0 || got["tutorials/desk-basics"] != "create" || got["tutorials/desk-advanced"] != "create" || got["tutorial-images/"+pic] != "create" {
		t.Fatalf("diff = %v, problems %v", got, v.Problems)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"skip"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	back := decode[AdminTutorial](t, call(s, http.MethodGet, "/api/admin/tutorials/desk-basics", carol))
	if back.Document.Steps[0].Image == nil || *back.Document.Steps[0].Image != pic || back.Document.Steps[1].Quiz.Answer != 1 {
		t.Fatalf("imported tutorial = %+v", back.Document)
	}
	if rec := call(s, http.MethodGet, "/api/tutorial-images/"+pic, carol); rec.Code != http.StatusOK {
		t.Errorf("imported image = %d", rec.Code)
	}

	// Changed here, then imported again keeping both: the copy's
	// prerequisite is the copy.
	if _, err := pool.Exec(ctx, `UPDATE custom_tutorials SET document = jsonb_set(document, '{summary}', '"Changed here"')`); err != nil {
		t.Fatal(err)
	}
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"keep_both"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("keep both = %d %s", rec.Code, rec.Body)
	}
	copied := decode[AdminTutorial](t, call(s, http.MethodGet, "/api/admin/tutorials/desk-advanced-imported", carol))
	if copied.Document.Prerequisites == nil || (*copied.Document.Prerequisites)[0] != "desk-basics-imported" || copied.Document.Title != "Desk advanced (imported)" {
		t.Errorf("kept copy = %+v", copied.Document)
	}

	// A picture whose bytes do not match its name is refused.
	tampered := bytes.ReplaceAll(bundle, []byte(pic), []byte(strings.Repeat("e", 64)))
	if v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", tampered, carol)); len(v.Problems) == 0 {
		t.Error("a tampered bundle had no problems")
	}
}
