package main

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Record : un enregistrement de la zone, tel que le renvoie l'API OVH
// (GET /domain/zone/{zone}/record/{id}).
type Record struct {
	ID        int64  `json:"id" jsonschema:"identifiant OVH de l'enregistrement"`
	SubDomain string `json:"subDomain" jsonschema:"sous-domaine relatif à la zone, vide pour l'apex"`
	FieldType string `json:"fieldType" jsonschema:"type : A, AAAA, CNAME, TXT…"`
	Target    string `json:"target" jsonschema:"valeur de l'enregistrement"`
	TTL       int    `json:"ttl" jsonschema:"TTL en secondes, 0 = TTL par défaut de la zone"`
}

// api : le sous-ensemble de *ovh.Client utilisé (remplacé par un faux dans les tests).
type api interface {
	GetWithContext(ctx context.Context, url string, resType any) error
	PostWithContext(ctx context.Context, url string, reqBody, resType any) error
	PutWithContext(ctx context.Context, url string, reqBody, resType any) error
	DeleteWithContext(ctx context.Context, url string, resType any) error
}

// Zone : une seule zone, fixée au démarrage. Toutes les écritures (syntaxe vérifiée) sont
// appliquées (POST /refresh) dans la foulée.
type Zone struct {
	name string
	api  api
}

func (z *Zone) base() string { return "/domain/zone/" + url.PathEscape(z.name) }

func (z *Zone) List(ctx context.Context, fieldType, subDomain string) ([]Record, error) {
	q := url.Values{}
	if fieldType != "" {
		q.Set("fieldType", strings.ToUpper(fieldType))
	}
	var ids []int64
	if err := z.api.GetWithContext(ctx, z.base()+"/record?"+q.Encode(), &ids); err != nil {
		return nil, err
	}
	// Le filtre subDomain d'OVH ne sait pas cibler l'apex (vide = pas de filtre) : filtré ici.
	want, filter := "", subDomain != ""
	if filter {
		want = z.normalize(subDomain)
	}
	out := make([]Record, 0, len(ids))
	for _, id := range ids {
		r, err := z.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if filter && r.SubDomain != want {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Record) int {
		return strings.Compare(a.SubDomain+" "+a.FieldType, b.SubDomain+" "+b.FieldType)
	})
	return out, nil
}

func (z *Zone) Get(ctx context.Context, id int64) (Record, error) {
	var r Record
	err := z.api.GetWithContext(ctx, fmt.Sprintf("%s/record/%d", z.base(), id), &r)
	return r, err
}

func (z *Zone) Export(ctx context.Context) (string, error) {
	var s string
	err := z.api.GetWithContext(ctx, z.base()+"/export", &s)
	return s, err
}

func (z *Zone) Create(ctx context.Context, fieldType, subDomain, target string, ttl int) (Record, error) {
	fieldType, subDomain = strings.ToUpper(fieldType), z.normalize(subDomain)
	if err := checkName(subDomain); err != nil {
		return Record{}, err
	}
	if err := checkValue(target, ttl); err != nil {
		return Record{}, err
	}
	body := map[string]any{"fieldType": fieldType, "subDomain": subDomain, "target": target, "ttl": ttl}
	var r Record
	if err := z.api.PostWithContext(ctx, z.base()+"/record", body, &r); err != nil {
		return Record{}, err
	}
	return r, z.refresh(ctx)
}

// Update : le type ne change pas (l'API OVH ne le permet pas) ; champs nil = inchangés.
func (z *Zone) Update(ctx context.Context, id int64, subDomain, target *string, ttl *int) (before, after Record, err error) {
	before, err = z.Get(ctx, id)
	if err != nil {
		return
	}
	after = before
	if subDomain != nil {
		after.SubDomain = z.normalize(*subDomain)
	}
	if target != nil {
		after.Target = *target
	}
	if ttl != nil {
		after.TTL = *ttl
	}
	if err = checkName(after.SubDomain); err != nil {
		return
	}
	if err = checkValue(after.Target, after.TTL); err != nil {
		return
	}
	body := map[string]any{"subDomain": after.SubDomain, "target": after.Target, "ttl": after.TTL}
	if err = z.api.PutWithContext(ctx, fmt.Sprintf("%s/record/%d", z.base(), id), body, nil); err != nil {
		return
	}
	err = z.refresh(ctx)
	return
}

func (z *Zone) Delete(ctx context.Context, id int64) (Record, error) {
	r, err := z.Get(ctx, id)
	if err != nil {
		return Record{}, err
	}
	if err := z.api.DeleteWithContext(ctx, fmt.Sprintf("%s/record/%d", z.base(), id), nil); err != nil {
		return Record{}, err
	}
	return r, z.refresh(ctx)
}

// refresh : une modif OVH n'est servie par les DNS qu'après POST /refresh.
func (z *Zone) refresh(ctx context.Context) error {
	if err := z.api.PostWithContext(ctx, z.base()+"/refresh", nil, nil); err != nil {
		return fmt.Errorf("modification enregistrée mais zone non rafraîchie (relancer une écriture ou rafraîchir dans l'espace client) : %w", err)
	}
	return nil
}

// normalize : "@", "" ou le nom de la zone → apex (""), FQDN de la zone → relatif, minuscules.
func (z *Zone) normalize(sub string) string {
	s := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(sub)), ".")
	switch {
	case s == "@" || s == z.name:
		return ""
	case strings.HasSuffix(s, "."+z.name):
		return strings.TrimSuffix(s, "."+z.name)
	}
	return s
}

var subDomainRe = regexp.MustCompile(`^(\*|[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*$`)

// checkName : syntaxe du sous-domaine seulement ("" = apex). Aucune restriction de nom ni de type : le
// connecteur a tous les droits sur la zone, bornés par la clé API OVH (zone seule).
func checkName(subDomain string) error {
	if subDomain != "" && !subDomainRe.MatchString(subDomain) {
		return fmt.Errorf("sous-domaine invalide : %q", subDomain)
	}
	return nil
}

func checkValue(target string, ttl int) error {
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("target vide")
	}
	if ttl != 0 && (ttl < 60 || ttl > 86400) {
		return fmt.Errorf("ttl %d hors bornes (0 = défaut de la zone, sinon 60 à 86400)", ttl)
	}
	return nil
}
