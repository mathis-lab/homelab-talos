import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { Alert, Capacity, Cert, Event, Health, Node, Pods, Resource, SeriesSet, Storage, Summary, Workload } from "./types";
import { bytes, daysLeft, duration, num, pct, rate, relative, time } from "./format";
import { Spark } from "./Spark";

function Card(props: { title: string; extra?: ComponentChildren; class?: string; children: ComponentChildren }) {
  return (
    <section class={`card ${props.class ?? ""}`}>
      <header>
        <h2>{props.title}</h2>
        {props.extra && <span class="muted small">{props.extra}</span>}
      </header>
      {props.children}
    </section>
  );
}

const Empty = ({ children }: { children: ComponentChildren }) => <p class="empty">{children}</p>;

// Barre de remplissage : couleur selon le seuil (≥ warn orange, ≥ crit rouge).
function Bar({ value, marker, warn = 0.8, crit = 0.9 }: { value: number; marker?: number; warn?: number; crit?: number }) {
  const v = Math.max(0, Math.min(1, value));
  const cls = value >= crit ? "crit" : value >= warn ? "warn" : "ok";
  return (
    <div class="bar">
      <div class={`fill ${cls}`} style={{ width: `${v * 100}%` }} />
      {marker != null && <div class="marker" style={{ left: `${Math.min(1, marker) * 100}%` }} title="requests" />}
    </div>
  );
}

const Dot = ({ level }: { level: "ok" | "warn" | "crit" | "muted" }) => <span class={`dot ${level}`} />;

/* ---------- Bandeau ---------- */

const LABEL = { ok: "Tout est nominal", warn: "À surveiller", crit: "Problème en cours" };

export function HealthBanner({ health, errors }: { health: Health; errors: string[] }) {
  return (
    <section class={`banner ${health.level}`} role="status">
      <strong>{LABEL[health.level]}</strong>
      {health.reasons.length > 0 && <span>{health.reasons.join(" · ")}</span>}
      {errors.length > 0 && (
        <details>
          <summary>{errors.length} source(s) en erreur</summary>
          <ul>
            {errors.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}

/* ---------- KPIs + sparklines ---------- */

export function Kpis({ s, series }: { s: Summary; series: SeriesSet | null }) {
  const c = s.capacity;
  const cpu = c.cpu.used != null && c.cpu.allocatable ? c.cpu.used / c.cpu.allocatable : null;
  const mem = c.mem.used != null && c.mem.allocatable ? c.mem.used / c.mem.allocatable : null;
  const t = series?.t ?? [];
  const L = series?.lines;
  return (
    <div class="kpis">
      <div class="kpi">
        <span class="label">CPU</span>
        <span class="value">{pct(cpu)}</span>
        <span class="muted small">
          {num(c.cpu.used)} / {num(c.cpu.allocatable, 0)} cœurs
        </span>
        {L?.cpu && <Spark t={t} max={1} format={pct} lines={[{ label: "CPU", values: L.cpu, color: "--c1" }]} />}
      </div>
      <div class="kpi">
        <span class="label">Mémoire</span>
        <span class="value">{pct(mem)}</span>
        <span class="muted small">
          {bytes(c.mem.used)} / {bytes(c.mem.allocatable)}
        </span>
        {L?.mem && <Spark t={t} max={1} format={pct} lines={[{ label: "RAM", values: L.mem, color: "--c2" }]} />}
      </div>
      <div class="kpi">
        <span class="label">Pods</span>
        <span class="value">
          {s.pods.running}
          <span class="muted"> / {s.pods.total}</span>
        </span>
        <span class="muted small">
          running{s.pods.pending > 0 && <> · {s.pods.pending} pending</>}
          {s.pods.failed > 0 && <> · {s.pods.failed} failed</>}
        </span>
      </div>
      <div class="kpi">
        <span class="label">Réseau</span>
        <span class="value small-value">
          ↓ {rate(s.network.rxBps)} <span class="muted">↑ {rate(s.network.txBps)}</span>
        </span>
        <span class="muted small">
          drops Cilium : {num(s.network.dropsPps, 2)} pkt/s
          {(s.network.drops ?? []).length > 0 && <> ({s.network.drops!.map((d) => d.reason).join(", ")})</>}
        </span>
        {L?.rx && L?.tx && (
          <Spark
            t={t}
            format={rate}
            lines={[
              { label: "↓", values: L.rx, color: "--c3" },
              { label: "↑", values: L.tx, color: "--c4" },
            ]}
          />
        )}
      </div>
    </div>
  );
}

/* ---------- Nodes ---------- */

export function NodesCard({ nodes }: { nodes: Node[] }) {
  return (
    <Card title="Nodes" extra={`${nodes.filter((n) => n.ready).length}/${nodes.length} Ready`}>
      {nodes.map((n) => (
        <div class="node" key={n.name}>
          <div class="row">
            <Dot level={n.ready ? "ok" : "crit"} />
            <strong>{n.name}</strong>
            <span class="muted small">{n.internalIP}</span>
            <span class="tags">
              {(n.roles ?? []).map((r) => (
                <span class="tag" key={r}>
                  {r}
                </span>
              ))}
            </span>
          </div>
          <dl class="metrics">
            <dt>CPU</dt>
            <dd>
              <Bar value={n.cpuPct ?? 0} />
              <span>{pct(n.cpuPct)}</span>
            </dd>
            <dt>RAM</dt>
            <dd>
              <Bar value={n.memPct ?? 0} />
              <span>{pct(n.memPct)}</span>
            </dd>
          </dl>
          <p class="muted small">
            load {num(n.load1, 2)} · {n.cpuCores} cœurs · {bytes(n.memBytes)} · pods {n.pods}/{n.podsMax} · up {duration(n.bootAt)}
          </p>
          <p class="muted small mono">
            {n.os} · k8s {n.kubelet} · {n.kernel} · {n.runtime}
          </p>
        </div>
      ))}
    </Card>
  );
}

/* ---------- Capacité ---------- */

function ResRow({ label, r, fmt }: { label: string; r: Resource; fmt: (v: number) => string }) {
  const used = r.used != null && r.allocatable ? r.used / r.allocatable : 0;
  const req = r.allocatable ? r.requests / r.allocatable : 0;
  const lim = r.allocatable ? r.limits / r.allocatable : 0;
  return (
    <div class="res">
      <div class="row between">
        <strong>{label}</strong>
        <span class="muted small">allouable {fmt(r.allocatable)}</span>
      </div>
      <Bar value={used} marker={req} />
      <div class="legend small">
        <span>
          <Dot level="ok" /> utilisé {r.used != null ? fmt(r.used) : "—"} ({pct(used)})
        </span>
        <span>
          <span class="tick" /> requests {fmt(r.requests)} ({pct(req)})
        </span>
        <span class={lim > 1 ? "warn-text" : "muted"}>limits {pct(lim)}</span>
      </div>
    </div>
  );
}

export function CapacityCard({ cap }: { cap: Capacity }) {
  return (
    <Card title="Capacité" extra="utilisé · réservé · allouable">
      <ResRow label="CPU" r={cap.cpu} fmt={(v) => `${num(v)} cœurs`} />
      <ResRow label="Mémoire" r={cap.mem} fmt={bytes} />
      <p class="muted small">Requests &gt; allouable = plus rien ne se schedule. Limits &gt; 100 % = surengagement (OOM possible).</p>
    </Card>
  );
}

/* ---------- Alertes ---------- */

export function AlertsCard({ alerts }: { alerts: Alert[] }) {
  return (
    <Card title="Alertes" extra={`${alerts.length} active(s)`}>
      {alerts.length === 0 ? (
        <Empty>Aucune alerte active.</Empty>
      ) : (
        <ul class="list">
          {alerts.map((a, i) => (
            <li key={a.name + i}>
              <div class="row">
                <Dot level={a.severity === "critical" ? "crit" : a.severity === "warning" ? "warn" : "muted"} />
                <strong>{a.name}</strong>
                {a.namespace && <span class="tag">{a.namespace}</span>}
                <span class="muted small push">{relative(a.since)}</span>
              </div>
              {a.summary && <p class="muted small">{a.summary}</p>}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

/* ---------- Pods ---------- */

export function PodsCard({ pods }: { pods: Pods }) {
  const problems = pods.problems ?? [];
  const restarts = pods.restarts ?? [];
  return (
    <Card title="Pods" extra={`${pods.total} au total`}>
      <div class="counts">
        <span>
          <b>{pods.running}</b> running
        </span>
        <span class={pods.pending ? "warn-text" : ""}>
          <b>{pods.pending}</b> pending
        </span>
        <span class={pods.failed ? "crit-text" : ""}>
          <b>{pods.failed}</b> failed
        </span>
        <span class="muted">
          <b>{pods.succeeded}</b> terminés
        </span>
      </div>
      <h3>En difficulté</h3>
      {problems.length === 0 ? (
        <Empty>Aucun conteneur bloqué ni OOMKilled sur 24 h.</Empty>
      ) : (
        <ul class="list compact">
          {problems.map((p, i) => (
            <li key={i} class="row">
              <Dot level={p.reason === "OOMKilled" ? "warn" : "crit"} />
              <span class="mono">
                {p.namespace}/{p.pod}
                {p.container && <span class="muted">:{p.container}</span>}
              </span>
              <span class="tag push">{p.reason}</span>
              {p.at && <span class="muted small">{relative(p.at)}</span>}
            </li>
          ))}
        </ul>
      )}
      <h3>Restarts (1 h)</h3>
      {restarts.length === 0 ? (
        <Empty>Aucun restart.</Empty>
      ) : (
        <ul class="list compact">
          {restarts.map((r) => (
            <li key={r.namespace + r.pod} class="row">
              <span class="mono">
                {r.namespace}/{r.pod}
              </span>
              <b class="push">{num(r.restarts, 0)}</b>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

/* ---------- Workloads ---------- */

export function WorkloadsCard({ workloads }: { workloads: Workload[] }) {
  const [showAll, setShowAll] = useState(false);
  const bad = workloads.filter((w) => w.ready < w.desired);
  // Par namespace : nombre prêts / total, pour la vue condensée.
  const byNs = new Map<string, { ok: number; total: number }>();
  for (const w of workloads) {
    const e = byNs.get(w.namespace) ?? { ok: 0, total: 0 };
    e.total++;
    if (w.ready >= w.desired) e.ok++;
    byNs.set(w.namespace, e);
  }
  const shown = showAll ? workloads : bad;
  return (
    <Card
      title="Workloads"
      extra={
        <button class="link" onClick={() => setShowAll(!showAll)}>
          {showAll ? "problèmes seulement" : `tout voir (${workloads.length})`}
        </button>
      }
    >
      <div class="ns-grid">
        {[...byNs.entries()]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([ns, e]) => (
            <span key={ns} class={`ns ${e.ok < e.total ? "bad" : ""}`} title={`${e.ok}/${e.total} prêts`}>
              <Dot level={e.ok < e.total ? "warn" : "ok"} /> {ns}
              <span class="muted small">
                {" "}
                {e.ok}/{e.total}
              </span>
            </span>
          ))}
      </div>
      {shown.length === 0 ? (
        <Empty>Tous les workloads sont prêts.</Empty>
      ) : (
        <ul class="list compact">
          {shown.map((w) => (
            <li key={w.kind + w.namespace + w.name} class="row">
              <Dot level={w.ready >= w.desired ? "ok" : w.ready === 0 ? "crit" : "warn"} />
              <span class="mono">
                {w.namespace}/{w.name}
              </span>
              <span class="muted small">{w.kind}</span>
              <b class="push">
                {w.ready}/{w.desired}
              </b>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

/* ---------- Stockage ---------- */

const VOL_LABEL: Record<string, string> = { healthy: "sains", degraded: "dégradés", faulted: "en panne", unknown: "détachés" };
const VOL_LEVEL: Record<string, "ok" | "warn" | "crit" | "muted"> = { healthy: "ok", degraded: "warn", faulted: "crit", unknown: "muted" };

export function StorageCard({ storage }: { storage: Storage }) {
  const vols = storage.volumes ?? [];
  const counts: Record<string, number> = {};
  for (const v of vols) counts[v.state] = (counts[v.state] ?? 0) + 1;
  const notHealthy = vols.filter((v) => v.state !== "healthy");
  return (
    <Card title="Stockage" extra="Longhorn">
      <div class="counts">
        {["healthy", "degraded", "faulted", "unknown"].map((st) =>
          counts[st] ? (
            <span key={st}>
              <Dot level={VOL_LEVEL[st]} /> <b>{counts[st]}</b> {VOL_LABEL[st]}
            </span>
          ) : null,
        )}
      </div>
      {notHealthy.length > 0 && (
        <ul class="list compact">
          {notHealthy.map((v) => (
            <li key={v.namespace + v.pvc} class="row">
              <Dot level={VOL_LEVEL[v.state] ?? "muted"} />
              <span class="mono">
                {v.namespace}/{v.pvc}
              </span>
              <span class="tag push">{VOL_LABEL[v.state] ?? v.state}</span>
            </li>
          ))}
        </ul>
      )}
      <h3>Disques</h3>
      {(storage.disks ?? []).map((d) => (
        <div key={d.node} class="res">
          <div class="row between small">
            <span>{d.node}</span>
            <span class="muted">
              {bytes(d.used)} / {bytes(d.capacity)}
            </span>
          </div>
          <Bar value={d.capacity ? d.used / d.capacity : 0} warn={0.85} crit={0.95} />
        </div>
      ))}
      <h3>PVC les plus pleins</h3>
      {(storage.pvcs ?? []).map((p) => (
        <div key={p.namespace + p.pvc} class="res">
          <div class="row between small">
            <span class="mono ellipsis" title={`${p.namespace}/${p.pvc}`}>
              {p.namespace}/{p.pvc}
            </span>
            <span class="muted">
              {bytes(p.used)} / {bytes(p.capacity)}
            </span>
          </div>
          <Bar value={p.used / p.capacity} />
        </div>
      ))}
    </Card>
  );
}

/* ---------- Certificats ---------- */

export function CertsCard({ certs }: { certs: Cert[] }) {
  return (
    <Card title="Certificats" extra="cert-manager">
      {certs.length === 0 ? (
        <Empty>Aucun certificat remonté.</Empty>
      ) : (
        <ul class="list compact">
          {certs.map((c) => {
            const d = daysLeft(c.expiresAt);
            return (
              <li key={c.namespace + c.name} class="row">
                <Dot level={d < 7 ? "crit" : d < 21 ? "warn" : "ok"} />
                <span class="mono ellipsis">{c.name}</span>
                <span class="muted small">{c.issuer}</span>
                <b class="push">{Math.floor(d)} j</b>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

/* ---------- Événements ---------- */

export function EventsCard({ events }: { events: Event[] }) {
  return (
    <Card title="Événements Warning" extra="les plus récents" class="wide">
      {events.length === 0 ? (
        <Empty>Aucun événement Warning (rétention des events : ~1 h).</Empty>
      ) : (
        <table class="events">
          <tbody>
            {events.map((e, i) => (
              <tr key={i}>
                <td class="muted small nowrap">{time(e.at)}</td>
                <td class="mono small">
                  {e.namespace && <span class="muted">{e.namespace}/</span>}
                  {e.object}
                </td>
                <td>
                  <span class="tag">{e.reason}</span>
                  {e.count > 1 && <span class="muted small"> ×{e.count}</span>}
                </td>
                <td class="small msg">{e.message}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}
