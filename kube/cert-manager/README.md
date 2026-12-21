# cert-manager sur Talos

Émission et renouvellement automatiques des certificats TLS (Let's Encrypt),
intégrés à **Gateway API / Cilium**.
Cluster mono-node aujourd'hui, prêt à passer à 3 nodes.

Les valeurs Helm sont dans [`cert-manager-values.yaml`](./cert-manager-values.yaml).
Les ClusterIssuers sont dans [`clusterissuer.yaml`](./clusterissuer.yaml).

---

## 1. Prérequis

- Les **CRDs Gateway API** installées (voir `../gateway`) — cert-manager a
  besoin de l'API Gateway pour le solver HTTP-01 et l'annotation des Gateway.
- Le **Gateway Cilium** déployé avec un listener **HTTP/80** : c'est lui qui
  sert les challenges ACME HTTP-01 (cert-manager y attache des HTTPRoute
  temporaires).
- DNS : les hostnames doivent pointer vers
  l'IP des nodes pour que Let's Encrypt puisse valider le challenge.

---

## 2. Installer cert-manager (Helm)

```bash
export KUBECONFIG=./talos/kubeconfig

helm repo add jetstack https://charts.jetstack.io
helm repo update

helm upgrade -i cert-manager jetstack/cert-manager \
  --namespace cert-manager \
  --create-namespace \
  --version v1.21.2 \
  -f kube/cert-manager/cert-manager-values.yaml
```

> **Upgrade v1.20 → v1.21** (sans action chez nous) : les values
> `prometheus.servicemonitor.targetPort/path` sont supprimées (on ne les utilise pas,
> le schéma refuserait sinon le `helm upgrade`), le port metrics est renommé
> `http-metrics` (ServiceMonitor généré par le chart, suit tout seul), et
> `enableGatewayAPI` → `gatewayAPI.enabled` (déjà migré dans les values). Matrice :
> Kubernetes 1.33 → 1.36.

> Les composants ne détectent l'API Gateway **qu'au démarrage**. Si tu installes
> les CRDs Gateway API après cert-manager, redémarre-le :
>
> ```bash
> kubectl -n cert-manager rollout restart deployment/cert-manager
> ```

### Vérifier

```bash
kubectl -n cert-manager get pods   # cert-manager / webhook / cainjector Running

# Vérifier que les resources.requests sont bien posés (sinon le dashboard
# "Memory Requests by Namespace" affiche 0 et les pods sont BestEffort) :
kubectl -n cert-manager get pods \
  -o custom-columns=NAME:.metadata.name,QOS:.status.qosClass
# -> doit afficher "Burstable" (et non "BestEffort") pour les 3 composants.
```

> **resources** : le chart cert-manager ne définit aucun request par défaut. On
> en pose dans les values (voir commentaire) pour sortir les pods du QoS
> *BestEffort* (premiers évincés en cas de pression mémoire). Pour les appliquer,
> il suffit de relancer le `helm upgrade -i` de l'étape 2.

---

## 3. ClusterIssuers Let's Encrypt

```bash
# ⚠️ Éditer l'email dans clusterissuer.yaml avant d'appliquer.
kubectl apply -f kube/cert-manager/clusterissuer.yaml

kubectl get clusterissuer   # letsencrypt-staging + letsencrypt-prod -> Ready=True
```

> Workflow recommandé : tester d'abord avec `letsencrypt-staging` (quotas LE
> prod stricts), vérifier que le cert est émis, puis pointer le Gateway sur
> `letsencrypt-prod` (annotation `cert-manager.io/cluster-issuer`).

---

## 4. Comment le cert est émis

Le `gateway.yaml` (dans `../gateway`) porte l'annotation
`cert-manager.io/cluster-issuer: letsencrypt-prod` et 2 listeners HTTPS pointant
vers le Secret `letsencrypt-api`. À l'`apply` du Gateway :

1. cert-manager détecte l'annotation + les listeners HTTPS.
2. Il crée un `Certificate` multi-SAN (les 2 hostnames) -> Secret `letsencrypt-api`.
3. Pour valider, il crée une `HTTPRoute` temporaire sur le listener HTTP/80
   (chemin `/.well-known/acme-challenge/...`), Let's Encrypt la query, puis elle
   est supprimée. La redirection HTTP->HTTPS ne gêne pas : le chemin du
   challenge est plus spécifique que `/` et passe donc en priorité.

```bash
kubectl -n kube-system get certificate
kubectl -n kube-system describe certificate letsencrypt-api
```

---

## 5. désinstallation

```bash
# Désinstaller (⚠️ supprime les CRDs et donc les Certificate/Issuer)
helm uninstall cert-manager -n cert-manager
kubectl delete namespace cert-manager
```
