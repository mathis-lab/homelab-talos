## Quoi / pourquoi

<!-- Composant(s) touché(s) et raison du changement. -->

## À appliquer (par l'humain, depuis la racine du repo)

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
# commandes kubectl / helm (--version !) / talosctl
```

## Checklist

- [ ] README du dossier à jour (prérequis → déployer → vérifier → désinstaller)
- [ ] Aucun secret en clair ; aucun NodePort / LoadBalancer / route publique ajouté
- [ ] `helm upgrade` avec `--version` ; table des versions de `kube/README.md` à jour si bump
- [ ] **Homepage** (`kube/homepage/homepage.yaml`) : tuile ajoutée / modifiée / retirée
      pour toute app exposée (Ingress Tailscale, `tailscale.com/expose`, route publique)
      — ou **N/A** : pas de changement d'exposition
- [ ] Ce qui n'est pas vérifiable hors cluster est signalé
