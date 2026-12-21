import { useEffect, useRef } from "preact/hooks";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";

interface Props {
  t: number[];
  lines: { values: (number | null)[]; color: string; label: string }[];
  // Axe Y fixe (0..1 pour un pourcentage) ; sinon automatique.
  max?: number;
  format: (v: number) => string;
  height?: number;
}

// Sparkline uPlot : pas d'axes, une infobulle au survol (curseur + légende uPlot).
export function Spark({ t, lines, max, format, height = 56 }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const css = getComputedStyle(el);
    const opts: uPlot.Options = {
      width: el.clientWidth,
      height,
      pxAlign: false,
      cursor: { y: false, points: { size: 6 } },
      legend: { show: true, live: true },
      select: { show: false, left: 0, top: 0, width: 0, height: 0 },
      scales: { x: { time: true }, y: max != null ? { range: [0, max] } : { range: (_u, _min, mx) => [0, mx * 1.1 || 1] } },
      axes: [{ show: false }, { show: false }],
      series: [
        { label: "", value: (_u, v) => (v == null ? "" : new Date(v * 1000).toLocaleTimeString("fr-FR", { hour: "2-digit", minute: "2-digit" })) },
        ...lines.map((l) => {
          const color = css.getPropertyValue(l.color).trim() || l.color;
          return {
            label: l.label,
            stroke: color,
            width: 1.5,
            fill: color + "22",
            spanGaps: false,
            value: (_u: uPlot, v: number | null) => (v == null ? "—" : format(v)),
          };
        }),
      ],
    };
    const u = new uPlot(opts, [t, ...lines.map((l) => l.values)] as uPlot.AlignedData, el);
    plot.current = u;
    const ro = new ResizeObserver(() => u.setSize({ width: el.clientWidth, height }));
    ro.observe(el);
    return () => {
      ro.disconnect();
      u.destroy();
      plot.current = null;
    };
    // Recréé si le nombre de courbes change ; les données passent par setData ci-dessous.
  }, [lines.length, max, height]);

  useEffect(() => {
    plot.current?.setData([t, ...lines.map((l) => l.values)] as uPlot.AlignedData);
  }, [t, lines]);

  return <div class="spark" ref={box} />;
}
