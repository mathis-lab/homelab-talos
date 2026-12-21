package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listIn struct {
	Zone      string `json:"zone,omitempty" jsonschema:"zone visée (voir la liste dans la description), absente = zone par défaut"`
	FieldType string `json:"fieldType,omitempty" jsonschema:"filtre sur le type (A, AAAA, CNAME, TXT…)"`
	SubDomain string `json:"subDomain,omitempty" jsonschema:"filtre exact sur le sous-domaine (@ pour l'apex)"`
}

type recordsOut struct {
	Zone    string   `json:"zone"`
	Records []Record `json:"records"`
}

type idIn struct {
	Zone string `json:"zone,omitempty" jsonschema:"zone visée (voir la liste dans la description), absente = zone par défaut"`
	ID   int64  `json:"id" jsonschema:"identifiant OVH (voir dns_list_records)"`
}

type createIn struct {
	Zone      string `json:"zone,omitempty" jsonschema:"zone visée (voir la liste dans la description), absente = zone par défaut"`
	FieldType string `json:"fieldType" jsonschema:"type d'enregistrement OVH (A, AAAA, CNAME, TXT, MX, NS, SRV, CAA…)"`
	SubDomain string `json:"subDomain" jsonschema:"sous-domaine relatif (ex. www), @ pour l'apex"`
	Target    string `json:"target" jsonschema:"valeur (IP, nom cible terminé par un point pour un CNAME, texte…)"`
	TTL       int    `json:"ttl,omitempty" jsonschema:"TTL en secondes, 0 ou absent = défaut de la zone"`
}

type updateIn struct {
	Zone      string  `json:"zone,omitempty" jsonschema:"zone visée (voir la liste dans la description), absente = zone par défaut"`
	ID        int64   `json:"id" jsonschema:"identifiant OVH (voir dns_list_records)"`
	SubDomain *string `json:"subDomain,omitempty" jsonschema:"nouveau sous-domaine, absent = inchangé"`
	Target    *string `json:"target,omitempty" jsonschema:"nouvelle valeur, absente = inchangée"`
	TTL       *int    `json:"ttl,omitempty" jsonschema:"nouveau TTL, absent = inchangé"`
}

type updateOut struct {
	Before Record `json:"before"`
	After  Record `json:"after"`
}

type zoneIn struct {
	Zone string `json:"zone,omitempty" jsonschema:"zone visée (voir la liste dans la description), absente = zone par défaut"`
}

type zonesOut struct {
	Default string   `json:"default" jsonschema:"zone utilisée quand le paramètre zone est absent"`
	Zones   []string `json:"zones"`
}

type exportOut struct {
	Zone    string `json:"zone"`
	Content string `json:"content" jsonschema:"zone au format BIND"`
}

func ptr[T any](v T) *T { return &v }

// addTools : 4 outils en lecture, 3 en écriture. Chaque écriture est journalisée (stdout → Loki) avec
// l'enregistrement avant/après ; Pomerium journalise en plus qui a appelé quoi.
func addTools(s *mcp.Server, zs Zones) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dns_list_records",
		Description: "Liste les enregistrements d'une zone DNS OVH (" + zs.names() + "), avec filtres optionnels.",
		Annotations: ro,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, recordsOut, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, recordsOut{}, err
		}
		var rs []Record
		rs, err = z.List(ctx, in.FieldType, in.SubDomain)
		return nil, recordsOut{Zone: z.name, Records: rs}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dns_list_zones",
		Description: "Liste les zones DNS gérables (" + zs.names() + ").",
		Annotations: ro,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, zonesOut, error) {
		l, err := zs.List(ctx)
		return nil, zonesOut{Default: zs.def, Zones: l}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dns_get_record",
		Description: "Détail d'un enregistrement d'une zone (" + zs.names() + ") par son id.",
		Annotations: ro,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, Record, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, Record{}, err
		}
		var r Record
		r, err = z.Get(ctx, in.ID)
		return nil, r, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dns_export_zone",
		Description: "Exporte une zone (" + zs.names() + ") au format BIND (sauvegarde, relecture complète).",
		Annotations: ro,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in zoneIn) (*mcp.CallToolResult, exportOut, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, exportOut{}, err
		}
		var c string
		c, err = z.Export(ctx)
		return nil, exportOut{Zone: z.name, Content: c}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "dns_create_record",
		Description: "Crée un enregistrement dans une zone (" + zs.names() + ") puis rafraîchit la zone (effectif " +
			"sous quelques minutes). Tous types et tous sous-domaines, apex compris.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, Record, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, Record{}, err
		}
		var r Record
		r, err = z.Create(ctx, in.FieldType, in.SubDomain, in.Target, in.TTL)
		audit("create", err, slog.String("zone", z.name), slog.Any("after", r), slog.Any("request", in))
		return nil, r, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "dns_update_record",
		Description: "Modifie le sous-domaine, la valeur ou le TTL d'un enregistrement (le type ne change pas : " +
			"supprimer puis recréer) puis rafraîchit la zone.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateIn) (*mcp.CallToolResult, updateOut, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, updateOut{}, err
		}
		var b, a Record
		b, a, err = z.Update(ctx, in.ID, in.SubDomain, in.Target, in.TTL)
		audit("update", err, slog.String("zone", z.name), slog.Any("before", b), slog.Any("after", a))
		return nil, updateOut{Before: b, After: a}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "dns_delete_record",
		Description: "Supprime un enregistrement par son id puis rafraîchit la zone.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, Record, error) {
		z, err := zs.pick(ctx, in.Zone)
		if err != nil {
			return nil, Record{}, err
		}
		var r Record
		r, err = z.Delete(ctx, in.ID)
		audit("delete", err, slog.String("zone", z.name), slog.Int64("id", in.ID), slog.Any("before", r))
		return nil, r, err
	})
}

// Zones : zones gérées. def = zone par défaut (paramètre zone absent) ; fixed = zones listées ; all = toutes
// les zones du compte OVH (GET /domain/zone à chaque appel, donc un nouveau domaine est pris sans redéploiement).
type Zones struct {
	api   api
	def   string
	fixed []string
	all   bool
}

func (zs Zones) names() string {
	if zs.all {
		return "toutes les zones DNS du compte OVH, cf. dns_list_zones ; défaut " + zs.def
	}
	return strings.Join(zs.fixed, ", ") + " ; défaut " + zs.def
}

// List : zones utilisables (celles du compte OVH si all, sinon la liste fixe), triées.
func (zs Zones) List(ctx context.Context) ([]string, error) {
	if !zs.all {
		return slices.Sorted(slices.Values(zs.fixed)), nil
	}
	var out []string
	if err := zs.api.GetWithContext(ctx, "/domain/zone", &out); err != nil {
		return nil, fmt.Errorf("liste des zones OVH : %w", err)
	}
	for i := range out {
		out[i] = strings.ToLower(out[i])
	}
	slices.Sort(out)
	return out, nil
}

// pick : "" → zone par défaut ; sinon nom exact (casse et point final ignorés), refusé s'il n'est pas dans
// List (avant tout appel d'écriture ; la clé API borne de toute façon aux zones DNS).
func (zs Zones) pick(ctx context.Context, name string) (*Zone, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if n == "" {
		n = zs.def
	}
	if n == zs.def || slices.Contains(zs.fixed, n) {
		return &Zone{name: n, api: zs.api}, nil
	}
	if zs.all {
		l, err := zs.List(ctx)
		if err != nil {
			return nil, err
		}
		if slices.Contains(l, n) {
			return &Zone{name: n, api: zs.api}, nil
		}
	}
	return nil, fmt.Errorf("zone %q non gérée (%s)", name, zs.names())
}

func audit(action string, err error, attrs ...any) {
	if err != nil {
		slog.Warn("dns "+action+" refusé ou en échec", append(attrs, slog.String("error", err.Error()))...)
		return
	}
	slog.Info("dns "+action, attrs...)
}
