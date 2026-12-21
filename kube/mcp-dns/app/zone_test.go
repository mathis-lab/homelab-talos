package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// fakeAPI : zone en mémoire, journal des appels.
type fakeAPI struct {
	records map[int64]Record
	calls   []string
}

func (f *fakeAPI) GetWithContext(_ context.Context, u string, res any) error {
	f.calls = append(f.calls, "GET "+u)
	var v any
	switch {
	case u == "/domain/zone":
		v = []string{"Mathis-Garcia.fr", "autre-zone.fr"}
	case strings.Contains(u, "/record?"):
		ids := []int64{}
		for id := range f.records {
			ids = append(ids, id)
		}
		v = ids
	case strings.Contains(u, "/record/"):
		var id int64
		fmt.Sscanf(u[strings.LastIndex(u, "/")+1:], "%d", &id)
		r, ok := f.records[id]
		if !ok {
			return fmt.Errorf("404")
		}
		v = r
	default:
		v = "$TTL 3600\n"
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, res)
}

func (f *fakeAPI) PostWithContext(_ context.Context, u string, body, res any) error {
	f.calls = append(f.calls, "POST "+u)
	if res != nil {
		b, _ := json.Marshal(body)
		var r Record
		_ = json.Unmarshal(b, &r)
		r.ID = 99
		b, _ = json.Marshal(r)
		return json.Unmarshal(b, res)
	}
	return nil
}

func (f *fakeAPI) PutWithContext(_ context.Context, u string, _, _ any) error {
	f.calls = append(f.calls, "PUT "+u)
	return nil
}

func (f *fakeAPI) DeleteWithContext(_ context.Context, u string, _ any) error {
	f.calls = append(f.calls, "DELETE "+u)
	return nil
}

func newZone() (*Zone, *fakeAPI) {
	f := &fakeAPI{records: map[int64]Record{
		1: {ID: 1, SubDomain: "", FieldType: "MX", Target: "1 mx1.mail.ovh.net."},
		2: {ID: 2, SubDomain: "demo", FieldType: "A", Target: "203.0.113.10"},
		3: {ID: 3, SubDomain: "mcp-kube", FieldType: "A", Target: "203.0.113.10"},
		4: {ID: 4, SubDomain: "blog", FieldType: "CNAME", Target: "example.org."},
	}}
	return &Zone{name: "mathis-garcia.fr", api: f}, f
}

func TestNormalize(t *testing.T) {
	z, _ := newZone()
	for in, want := range map[string]string{
		"@": "", "": "", "mathis-garcia.fr": "", "mathis-garcia.fr.": "",
		"WWW": "www", "www.mathis-garcia.fr.": "www", " a.b ": "a.b",
	} {
		if got := z.normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, c := range []struct {
		sub string
		ok  bool
	}{
		{"www", true},
		{"_dmarc", true},
		{"*", true},
		{"a.b", true},
		{"", true},         // apex : autorisé
		{"demo", true},     // plus de sous-domaine protégé
		{"mcp-kube", true}, // idem
		{"bad name", false},
		{"-x", false},
	} {
		if err := checkName(c.sub); (err == nil) != c.ok {
			t.Errorf("checkName(%q) = %v, want ok=%v", c.sub, err, c.ok)
		}
	}
}

func TestCreateRefreshes(t *testing.T) {
	z, f := newZone()
	r, err := z.Create(context.Background(), "a", "www.mathis-garcia.fr", "203.0.113.20", 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 99 || r.SubDomain != "www" || r.FieldType != "A" {
		t.Errorf("record = %+v", r)
	}
	if got := f.calls[len(f.calls)-1]; got != "POST /domain/zone/mathis-garcia.fr/refresh" {
		t.Errorf("dernier appel = %q, want refresh", got)
	}
	if _, err := z.Create(context.Background(), "A", "w", "1.2.3.4", 30); err == nil {
		t.Error("ttl 30 accepté")
	}
}

func TestUpdateDeleteAnyName(t *testing.T) {
	z, f := newZone()
	ctx := context.Background()
	// Plus de sous-domaine protégé : apex, demo, mcp-* s'écrivent comme le reste.
	if _, err := z.Delete(ctx, 2); err != nil {
		t.Errorf("suppression de demo refusée : %v", err)
	}
	if _, _, err := z.Update(ctx, 3, nil, ptr("198.51.100.1"), nil); err != nil {
		t.Errorf("modification de mcp-kube refusée : %v", err)
	}
	if _, err := z.Create(ctx, "MX", "@", "10 mx.example.org.", 0); err != nil {
		t.Errorf("MX à l'apex refusé : %v", err)
	}
	// La syntaxe reste vérifiée, avant tout appel d'écriture.
	before := len(f.calls)
	if _, _, err := z.Update(ctx, 4, ptr("bad name"), nil, nil); err == nil {
		t.Error("renommage vers un nom invalide accepté")
	}
	for _, c := range f.calls[before:] {
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("écriture envoyée malgré le refus : %s", c)
		}
	}
	b, a, err := z.Update(ctx, 4, nil, ptr("example.net."), ptr(300))
	if err != nil || b.Target != "example.org." || a.Target != "example.net." || a.TTL != 300 {
		t.Errorf("update blog = %+v → %+v, %v", b, a, err)
	}
}

func TestListFilters(t *testing.T) {
	z, _ := newZone()
	rs, err := z.List(context.Background(), "", "@")
	if err != nil || len(rs) != 1 || rs[0].FieldType != "MX" {
		t.Errorf("apex = %+v, %v", rs, err)
	}
	rs, _ = z.List(context.Background(), "", "")
	if len(rs) != 4 || rs[0].SubDomain != "" {
		t.Errorf("tout = %+v", rs)
	}
}
