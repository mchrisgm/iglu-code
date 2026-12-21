package learning

import (
	"encoding/json"
	"testing"
)

func TestADocumentRoundTripsWithItsAnswers(t *testing.T) {
	cat, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	orig := cat["handling-firm-data"]
	doc, err := orig.Document()
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	if err := json.Unmarshal(doc, &probe); err != nil || probe["id"] != "handling-firm-data" {
		t.Fatalf("document = %s (%v)", doc, err)
	}
	back, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := back.Document()
	if string(again) != string(doc) {
		t.Errorf("round trip changed it:\n%s\n%s", doc, again)
	}
	for i, s := range orig.Steps {
		if s.Quiz != nil && back.Steps[i].Quiz.Answer != s.Quiz.Answer {
			t.Errorf("step %d lost its answer", i)
		}
	}
}
