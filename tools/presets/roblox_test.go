package main

import (
	"slices"
	"testing"
)

func TestRobloxCatalog(t *testing.T) {
	r, err := loadRecipe("recipe.yaml")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := loadCatalog("compatibility.json")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := loadSnapshot("sources.snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range r.Presets {
		if spec.ID != "roblox" {
			continue
		}
		root := t.TempDir()
		r.Presets = []presetSpec{spec}
		sources := map[string]*loadedSource{"v2fly": {root: root, spec: source{Format: "v2fly"}}}
		managed, order, err := compose(r, sources, &snapshot, false)
		if err != nil {
			t.Fatal(err)
		}
		out, err := assembleCatalog(legacy, managed, order)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyNetwork("../..", out, spec); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(out, func(p preset) bool { return p.ID == "roblox" })
		if i < 1 || out[i-1].ID != "warthunder" || len(out) != len(legacy)+1 ||
			!slices.Equal(out[i].Domains, []string{"roblox.com", "rbxcdn.com"}) ||
			!slices.Equal(out[i].Prefixes, []string{"128.116.0.0/17"}) {
			t.Fatal("unexpected Roblox location or routing scope")
		}
		return
	}
	t.Fatal("missing Roblox recipe")
}
