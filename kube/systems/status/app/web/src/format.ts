const nf1 = new Intl.NumberFormat("fr-FR", { maximumFractionDigits: 1 });
const nf0 = new Intl.NumberFormat("fr-FR", { maximumFractionDigits: 0 });

export const pct = (v: number | null | undefined) => (v == null ? "—" : `${nf0.format(v * 100)} %`);

export const num = (v: number | null | undefined, digits = 1) =>
  v == null ? "—" : new Intl.NumberFormat("fr-FR", { maximumFractionDigits: digits }).format(v);

const units = ["o", "Kio", "Mio", "Gio", "Tio"];
export function bytes(v: number | null | undefined): string {
  if (v == null) return "—";
  let i = 0;
  while (Math.abs(v) >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? nf0.format(v) : nf1.format(v)} ${units[i]}`;
}

export function rate(v: number | null | undefined): string {
  if (v == null) return "—";
  // Réseau en bits/s, comme les box et les liens.
  const bits = v * 8;
  const u = ["b/s", "Kb/s", "Mb/s", "Gb/s"];
  let i = 0;
  let x = bits;
  while (x >= 1000 && i < u.length - 1) {
    x /= 1000;
    i++;
  }
  return `${nf1.format(x)} ${u[i]}`;
}

// « il y a 3 min » / « dans 12 j »
export function relative(iso: string | null | undefined, now = Date.now()): string {
  if (!iso) return "—";
  const d = (new Date(iso).getTime() - now) / 1000;
  const a = Math.abs(d);
  const fmt = a < 60 ? `${Math.round(a)} s` : a < 3600 ? `${Math.round(a / 60)} min` : a < 86400 ? `${Math.round(a / 3600)} h` : `${Math.round(a / 86400)} j`;
  return d < 0 ? `il y a ${fmt}` : `dans ${fmt}`;
}

export function duration(sinceIso: string | null | undefined, now = Date.now()): string {
  if (!sinceIso) return "—";
  const s = (now - new Date(sinceIso).getTime()) / 1000;
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  if (d > 0) return `${d} j ${h} h`;
  const m = Math.floor((s % 3600) / 60);
  return h > 0 ? `${h} h ${m} min` : `${m} min`;
}

export const daysLeft = (iso: string, now = Date.now()) => (new Date(iso).getTime() - now) / 86400000;

export const time = (iso: string) =>
  new Date(iso).toLocaleTimeString("fr-FR", { hour: "2-digit", minute: "2-digit" });
