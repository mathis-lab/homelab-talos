import { useEffect, useState } from "preact/hooks";
import type { Range, SeriesSet, Summary } from "./types";
import { relative } from "./format";
import {
  AlertsCard,
  CapacityCard,
  CertsCard,
  EventsCard,
  HealthBanner,
  Kpis,
  NodesCard,
  PodsCard,
  StorageCard,
  WorkloadsCard,
} from "./sections";

const POLL_MS = 15_000;
const SERIES_MS = 60_000;

const FAVICON: Record<string, string> = { ok: "%2322c55e", warn: "%23f59e0b", crit: "%23ef4444" };

async function getJSON<T>(url: string, signal?: AbortSignal): Promise<T> {
  const r = await fetch(url, { signal });
  if (!r.ok) throw new Error(`${url} : HTTP ${r.status}`);
  return r.json() as Promise<T>;
}

// Rafraîchit `load` toutes les `ms` (et au retour sur l'onglet), sans requêtes en parallèle.
function usePoll<T>(load: (s: AbortSignal) => Promise<T>, ms: number, deps: unknown[]) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const ctrl = new AbortController();
    let timer: number | undefined;
    const tick = async () => {
      clearTimeout(timer);
      try {
        setData(await load(ctrl.signal));
        setError(null);
      } catch (e) {
        if (!ctrl.signal.aborted) setError(String(e));
      }
      if (!ctrl.signal.aborted) timer = window.setTimeout(tick, ms);
    };
    const onVisible = () => document.visibilityState === "visible" && tick();
    document.addEventListener("visibilitychange", onVisible);
    tick();
    return () => {
      ctrl.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, deps);
  return { data, error };
}

export function App() {
  const [range, setRange] = useState<Range>("1h");
  const [, setNow] = useState(Date.now());
  const summary = usePoll((s) => getJSON<Summary>("/api/summary", s), POLL_MS, []);
  const series = usePoll((s) => getJSON<SeriesSet>(`/api/series?range=${range}`, s), SERIES_MS, [range]);

  // Les « il y a X s » avancent entre deux rafraîchissements.
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 5000);
    return () => clearInterval(t);
  }, []);

  const s = summary.data;
  const level = s?.health.level ?? "warn";
  useEffect(() => {
    const link = document.querySelector<HTMLLinkElement>("link[rel=icon]");
    if (link) {
      link.href = `data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'%3E%3Ccircle cx='8' cy='8' r='6' fill='${FAVICON[level]}'/%3E%3C/svg%3E`;
    }
    document.title = s ? `${level === "ok" ? "✓" : level === "warn" ? "!" : "✕"} Cluster status` : "Cluster status";
  }, [level, !!s]);

  return (
    <main>
      <header class="top">
        <div>
          <h1>homelab · cluster</h1>
          <p class="muted small">
            {s ? <>Mis à jour {relative(s.generatedAt)}</> : "Chargement…"}
            {summary.error && <span class="err"> · {summary.error}</span>}
          </p>
        </div>
        <div class="seg" role="group" aria-label="Fenêtre des courbes">
          {(["1h", "24h"] as Range[]).map((r) => (
            <button key={r} aria-pressed={range === r} onClick={() => setRange(r)}>
              {r}
            </button>
          ))}
        </div>
      </header>

      {s && (
        <>
          <HealthBanner health={s.health} errors={s.errors ?? []} />
          <Kpis s={s} series={series.data} />
          <div class="grid">
            <NodesCard nodes={s.nodes ?? []} />
            <CapacityCard cap={s.capacity} />
            <AlertsCard alerts={s.health.alerts} />
            <PodsCard pods={s.pods} />
            <WorkloadsCard workloads={s.workloads ?? []} />
            <StorageCard storage={s.storage} />
            <CertsCard certs={s.certs ?? []} />
            <EventsCard events={s.events ?? []} />
          </div>
        </>
      )}
    </main>
  );
}
