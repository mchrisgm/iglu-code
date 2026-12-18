package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestPresetsKeepFiveByNameAndReplaceOneOfTheSameName(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	small := map[string]json.RawMessage{"igloos.cores": json.RawMessage("2")}
	for i := range MaxPresets {
		if _, err := f.SavePreset(ctx, f.owner, Preset{Name: fmt.Sprintf("Preset %d", i), Template: "base", Settings: small}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.SavePreset(ctx, f.owner, Preset{Name: "One too many", Settings: small}); refusal(err) != "preset_limit" {
		t.Fatalf("sixth preset: %v", err)
	}
	large := map[string]json.RawMessage{"igloos.cores": json.RawMessage("8")}
	saved, err := f.SavePreset(ctx, f.owner, Preset{Name: "Preset 0", Settings: large})
	if err != nil {
		t.Fatal(err)
	}
	all, err := f.Presets(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != MaxPresets || all[0].Name != "Preset 0" || all[0].ID != saved.ID || string(all[0].Settings["igloos.cores"]) != "8" || all[0].Template != "" {
		t.Fatalf("presets %+v", all)
	}
	for _, bad := range []Preset{{Name: "", Settings: small}, {Name: string(make([]byte, 61)), Settings: small}} {
		if _, err := f.SavePreset(ctx, f.owner, bad); refusal(err) != "bad_name" {
			t.Fatalf("name %q: %v", bad.Name, err)
		}
	}

	if err := f.DeletePreset(ctx, f.owner, saved.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.DeletePreset(ctx, f.owner, saved.ID); refusal(err) != "no_preset" {
		t.Fatalf("deleted twice: %v", err)
	}
	other := "00000000-0000-4000-8000-000000000999"
	if err := f.DeletePreset(ctx, other, all[1].ID); refusal(err) != "no_preset" {
		t.Fatalf("someone else's preset: %v", err)
	}
}
