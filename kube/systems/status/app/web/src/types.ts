// Miroir des structures Go (internal/collect/types.go). Les dates arrivent en RFC 3339.

export type Level = "ok" | "warn" | "crit";

export interface Summary {
  generatedAt: string;
  health: Health;
  nodes: Node[] | null;
  capacity: Capacity;
  pods: Pods;
  workloads: Workload[] | null;
  storage: Storage;
  network: Network;
  certs: Cert[] | null;
  events: Event[] | null;
  errors: string[] | null;
}

export interface Health {
  level: Level;
  reasons: string[];
  alerts: Alert[];
}

export interface Alert {
  name: string;
  severity: string;
  namespace?: string;
  summary?: string;
  since: string;
}

export interface Node {
  name: string;
  ready: boolean;
  roles: string[] | null;
  internalIP: string;
  os: string;
  kubelet: string;
  kernel: string;
  runtime: string;
  cpuCores: number;
  memBytes: number;
  cpuPct: number | null;
  memPct: number | null;
  load1: number | null;
  bootAt: string | null;
  pods: number;
  podsMax: number;
}

export interface Resource {
  used: number | null;
  requests: number;
  limits: number;
  allocatable: number;
}

export interface Capacity {
  cpu: Resource;
  mem: Resource;
}

export interface Pods {
  total: number;
  running: number;
  pending: number;
  failed: number;
  succeeded: number;
  problems: PodProblem[] | null;
  restarts: PodRestarts[] | null;
}

export interface PodProblem {
  namespace: string;
  pod: string;
  container: string;
  reason: string;
  at?: string;
}

export interface PodRestarts {
  namespace: string;
  pod: string;
  restarts: number;
}

export interface Workload {
  kind: string;
  namespace: string;
  name: string;
  ready: number;
  desired: number;
}

export interface Storage {
  volumes: Volume[] | null;
  disks: Disk[] | null;
  pvcs: PVCUsage[] | null;
}

export interface Volume {
  namespace: string;
  pvc: string;
  state: string;
}

export interface Disk {
  node: string;
  used: number;
  capacity: number;
}

export interface PVCUsage {
  namespace: string;
  pvc: string;
  used: number;
  capacity: number;
}

export interface Network {
  rxBps: number | null;
  txBps: number | null;
  dropsPps: number | null;
  drops: { reason: string; pps: number }[] | null;
}

export interface Cert {
  name: string;
  namespace: string;
  issuer: string;
  expiresAt: string;
}

export interface Event {
  at: string;
  namespace: string;
  object: string;
  reason: string;
  message: string;
  count: number;
}

export type Range = "1h" | "24h";

export interface SeriesSet {
  range: Range;
  t: number[];
  lines: Record<"cpu" | "mem" | "rx" | "tx", (number | null)[]>;
}
