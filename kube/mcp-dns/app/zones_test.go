package main

import (
	"context"
	"slices"
	"testing"
)

func TestPickFixed(t *testing.T) {
	f := &fakeAPI{}
	zs := Zones{api: f, def: "autre-zone.fr", fixed: []string{"autre-zone.fr", "mathis-garcia.fr"}}
	for in, want := range map[string]string{"": "autre-zone.fr", "Mathis-Garcia.fr.": "mathis-garcia.fr"} {
		z, err := zs.pick(context.Background(), in)
		if err != nil || z.name != want {
			t.Errorf("pick(%q) = %v, %v ; attendu %s", in, z, err, want)
		}
	}
	if _, err := zs.pick(context.Background(), "autre.fr"); err == nil {
		t.Error("zone hors liste acceptée")
	}
	if len(f.calls) != 0 {
		t.Errorf("liste fixe : aucun appel OVH attendu, eu %v", f.calls)
	}
}

func TestPickAll(t *testing.T) {
	f := &fakeAPI{}
	zs := Zones{api: f, def: "autre-zone.fr", fixed: []string{"autre-zone.fr"}, all: true}
	z, err := zs.pick(context.Background(), "mathis-garcia.fr")
	if err != nil || z.name != "mathis-garcia.fr" {
		t.Fatalf("pick = %v, %v", z, err)
	}
	if _, err := zs.pick(context.Background(), "pas-a-moi.fr"); err == nil {
		t.Error("zone absente du compte acceptée")
	}
	l, err := zs.List(context.Background())
	if err != nil || !slices.Equal(l, []string{"autre-zone.fr", "mathis-garcia.fr"}) {
		t.Errorf("List = %v, %v", l, err)
	}
	// Écriture sur la zone choisie : chemins OVH de cette zone.
	if _, err := z.Create(context.Background(), "TXT", "test", "ok", 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "POST /domain/zone/mathis-garcia.fr/refresh") {
		t.Errorf("refresh de la mauvaise zone : %v", f.calls)
	}
}
