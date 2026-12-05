export type View = 'engine' | 'http' | 'disk'
export type MetricID = 'rate' | 'bandwidth' | 'p50' | 'p95' | 'p99' | 'errors'
  | 'load' | 'size' | 'allocated' | 'open' | 'first'

export interface Scenario {
  id: string
  layer: 'engine' | 'http' | 'filesystem'
  operation: string
  order: string
  records: number
  value_bytes: number
  operations: number
  workers: number
  batch: number
  update_percent: number
}
interface Metric {
  attempts: number
  completed: number
  errors: number
  timeouts: number
  logical_bytes: number
  latency: { p50_ns: number; p95_ns: number; p99_ns: number; max_ns: number }
}
interface Sample {
  scenario: string
  status: string
  wall_ns?: number
  database_file_bytes?: number
  allocated_file_bytes?: number
  reopen_ns?: number
  first_read_ns?: number
  metrics?: Record<string, Metric>
}
interface Engine {
  id: string
  engine_version: string
  driver_version: string
  durability: string
}
interface Trial {
  engine: Engine
  runtime: string
  repeat: number
  results: Sample[]
}
export interface Report {
  id: string
  started_utc: string
  profile: string
  seed: number
  commit: string
  status: string
  actions_url?: string
  artifact_url?: string
  repeats: number
  host: {
    cpu: string
    os: string
    arch: string
    go_version: string
    logical_cpus: number
    gomaxprocs: number
    filesystem: string
    runner_image: string
    kernel: string
  }
  scenarios: Scenario[]
  trials: Trial[]
}
export interface RunSummary {
  id: string
  started_utc: string
  commit: string
  engine_count: number
}
export interface Manifest {
  schema_version: number
  latest: string
  runs: RunSummary[]
}
export interface Cell {
  median: number
  min: number
  max: number
  repeats: number
}
export interface Row {
  id: string
  scenario: Scenario
  operation?: string
  cells: Record<string, Cell | null>
}
export interface Filters {
  view: View
  metric: MetricID
  search: string
  engines?: string[]
  workers: string
  valueSize: string
  sort: string
  descending: boolean
}

export const views = [
  { id: 'engine', label: 'Direct storage', description: 'Measured at the database adapter, with fixture preparation and result verification outside the timed section.' },
  { id: 'http', label: 'HTTP load', description: 'A separate HTTP client measures the full loopback request through the last response byte.' },
  { id: 'disk', label: 'Disk & reopen', description: 'Load speed, on-disk size and reopen latency after a clean close. The host filesystem cache is retained.' },
] as const

const standardMetrics = [
  { id: 'rate', label: 'Throughput', unit: 'ops/s', precision: 0 },
  { id: 'bandwidth', label: 'Logical bandwidth', unit: 'MiB/s', precision: 2 },
  { id: 'p50', label: 'p50 latency', unit: 'ms', precision: 3 },
  { id: 'p95', label: 'p95 latency', unit: 'ms', precision: 3 },
  { id: 'p99', label: 'p99 latency', unit: 'ms', precision: 3 },
  { id: 'errors', label: 'Total errors', unit: 'errors', precision: 0 },
] as const
const diskMetrics = [
  { id: 'load', label: 'Seed throughput', unit: 'MiB/s', precision: 2 },
  { id: 'size', label: 'File size', unit: 'MiB', precision: 2 },
  { id: 'allocated', label: 'Allocated size', unit: 'MiB', precision: 2 },
  { id: 'open', label: 'Reopen time', unit: 'ms', precision: 3 },
  { id: 'first', label: 'First-read latency', unit: 'ms', precision: 3 },
] as const

export function metricsFor(view: View) {
  return view === 'disk' ? diskMetrics : standardMetrics
}

export function readFilters(search: string): Filters {
  const params = new URLSearchParams(search)
  const view = views.find((item) => item.id === params.get('view'))?.id ?? 'engine'
  const metrics = metricsFor(view)
  const metric = metrics.find((item) => item.id === params.get('metric'))?.id ?? metrics[0].id
  return {
    view, metric, search: params.get('q')?.slice(0, 120) ?? '',
    engines: params.get('engines')?.split(',').filter(Boolean),
    workers: params.get('workers') ?? '', valueSize: params.get('size') ?? '',
    sort: params.get('sort') ?? '', descending: params.get('dir') === 'desc',
  }
}

export function toQuery(filters: Filters): string {
  const params = new URLSearchParams()
  if (filters.view !== 'engine') params.set('view', filters.view)
  if (filters.metric !== metricsFor(filters.view)[0].id) params.set('metric', filters.metric)
  if (filters.search) params.set('q', filters.search)
  if (filters.engines) params.set('engines', filters.engines.join(','))
  if (filters.workers) params.set('workers', filters.workers)
  if (filters.valueSize) params.set('size', filters.valueSize)
  if (filters.sort) {
    params.set('sort', filters.sort)
    if (filters.descending) params.set('dir', 'desc')
  }
  const query = params.toString()
  return query ? '?' + query : ''
}

export function enginesOf(report: Report): Engine[] {
  const byID = new Map<string, Engine>()
  for (const trial of report.trials) {
    if (trial.engine.id !== 'filesystem') byID.set(trial.engine.id, trial.engine)
  }
  return [...byID.values()].sort((a, b) => a.id.localeCompare(b.id))
}

export function displayEngine(id: string): string {
  return ({ sqlite: 'SQLite', duckdb: 'DuckDB', lmdb: 'LMDB', pebble: 'Pebble', badger: 'Badger' } as Record<string, string>)[id] ?? id
}

export function scenariosFor(report: Report, view: View): Scenario[] {
  return report.scenarios.filter((scenario) => {
    if (view === 'disk') return scenario.operation === 'reopen'
    return scenario.layer === view && scenario.operation !== 'reopen'
  })
}

export function valueLabel(bytes: number): string {
  return bytes >= 1024 ? number(bytes / 1024, 1) + ' KiB' : number(bytes) + ' B'
}

export function scenarioLabel(s: Scenario): string {
  switch (s.operation) {
    case 'get': return s.order === 'random' ? 'Random read' : 'Sequential read'
    case 'miss': return 'Missing-key read'
    case 'insert': return s.batch > 1 ? `Atomic insert · ${s.batch} records` : s.order === 'random' ? 'Random insert' : 'Sequential insert'
    case 'update': return 'Random update'
    case 'delete': return 'Random delete'
    case 'scan': return `Range read · ${s.batch} records`
    case 'mixed': return s.update_percent ? `Mixed · ${100 - s.update_percent}% read / ${s.update_percent}% update` : 'Read only'
    case 'http': return s.order === 'burst' ? 'Burst CRUD' : 'Steady CRUD'
    case 'reopen': return 'Seed and reopen'
    default: return s.id
  }
}

export function operationLabel(operation: string): string {
  return ({get: 'Read', miss: 'Missing-key read', insert: 'Insert', update: 'Update', delete: 'Delete', scan: 'Range read'} as Record<string, string>)[operation] ?? operation
}

const MiB = 1024 ** 2

export function aggregate(values: number[]): Cell | null {
  if (values.length === 0) return null
  const sorted = values.toSorted((a, b) => a - b)
  const middle = Math.floor(sorted.length / 2)
  return {
    median: (sorted[middle] + sorted[Math.floor((sorted.length - 1) / 2)]) / 2,
    min: sorted[0], max: sorted.at(-1)!, repeats: sorted.length,
  }
}

const latencyKey = { p50: 'p50_ns', p95: 'p95_ns', p99: 'p99_ns' } as const

function isLatency(metric: MetricID): metric is keyof typeof latencyKey {
  return metric === 'p50' || metric === 'p95' || metric === 'p99'
}

type Samples = Map<string, Map<string, Sample[]>>

export function indexSamples(report: Report): Samples {
  const samples: Samples = new Map()
  for (const trial of report.trials) {
    let byScenario = samples.get(trial.engine.id)
    if (!byScenario) {
      byScenario = new Map()
      samples.set(trial.engine.id, byScenario)
    }
    for (const sample of trial.results) {
      const existing = byScenario.get(sample.scenario) ?? []
      existing.push(sample)
      byScenario.set(sample.scenario, existing)
    }
  }
  return samples
}

export function cellFor(samples: Sample[], metric: MetricID, operation?: string): Cell | null {
  const values: number[] = []
  for (const sample of samples) {
    const measurements = sample.metrics ?? {}
    const selected = operation ? [measurements[operation]].filter(Boolean) : Object.values(measurements)
    if (metric === 'errors') {
      if (selected.length) values.push(selected.reduce((total, value) => total + value.errors, 0))
      continue
    }
    if (sample.status !== 'Passed') continue
    const seconds = (sample.wall_ns ?? 0) / 1e9
    let value: number | undefined
    if (isLatency(metric)) {
      if (operation && measurements[operation]) value = measurements[operation].latency[latencyKey[metric]] / 1e6
    } else {
      switch (metric) {
        case 'rate': if (seconds) value = selected.reduce((total, m) => total + m.completed, 0) / seconds; break
        case 'load':
        case 'bandwidth': if (seconds) value = selected.reduce((total, m) => total + m.logical_bytes, 0) / MiB / seconds; break
        case 'size': if (sample.database_file_bytes) value = sample.database_file_bytes / MiB; break
        case 'allocated': if (sample.allocated_file_bytes) value = sample.allocated_file_bytes / MiB; break
        case 'open': if (sample.reopen_ns) value = sample.reopen_ns / 1e6; break
        case 'first': if (sample.first_read_ns) value = sample.first_read_ns / 1e6; break
      }
    }
    if (value !== undefined && Number.isFinite(value)) values.push(value)
  }
  const result = aggregate(values)
  if (result && metric === 'errors') result.median = values.reduce((sum, value) => sum + value, 0)
  return result
}

export function operationKinds(index: Samples, engines: string[], scenario: Scenario): string[] {
  const operations = engines.flatMap((id) =>
    (index.get(id)?.get(scenario.id) ?? []).flatMap((sample) => Object.keys(sample.metrics ?? {})),
  )
  return [...new Set(operations)].sort()
}

function numericSort(a: number | undefined, b: number | undefined, direction: number): number {
  if (a === undefined) return b === undefined ? 0 : 1
  if (b === undefined) return -1
  return (a - b) * direction
}

export function tableRows(report: Report, index: Samples, engines: string[], filters: Filters): Row[] {
  const terms = filters.search.toLowerCase().trim().split(/\s+/).filter(Boolean)
  const matches = (row: Row) => {
    const s = row.scenario
    const text = `${s.id} ${scenarioLabel(s)} ${valueLabel(s.value_bytes)} ${s.workers} workers ${row.operation ? operationLabel(row.operation) : ''}`.toLowerCase()
    return (!filters.workers || Number(filters.workers) === s.workers) &&
      (!filters.valueSize || Number(filters.valueSize) === s.value_bytes) &&
      terms.every((term) => text.includes(term))
  }
  const rows = scenariosFor(report, filters.view).flatMap((scenario) => {
    const operations = isLatency(filters.metric) ? operationKinds(index, engines, scenario) : [undefined]
    return operations.map((operation) => ({
      id: operation ? scenario.id + ':' + operation : scenario.id,
      scenario, operation,
      cells: Object.fromEntries(engines.map((engine) => [
        engine, cellFor(index.get(engine)?.get(scenario.id) ?? [], filters.metric, operation),
      ])),
    }))
  }).filter(matches)
  if (filters.sort) {
    const direction = filters.descending ? -1 : 1
    rows.sort((a, b) => {
      if (filters.sort === 'scenario') return scenarioLabel(a.scenario).localeCompare(scenarioLabel(b.scenario)) * direction
      if (filters.sort === 'workers') return (a.scenario.workers - b.scenario.workers) * direction
      return numericSort(a.cells[filters.sort]?.median, b.cells[filters.sort]?.median, direction)
    })
  }
  return rows
}

export function filesystemRows(index: Samples) {
  const samples = index.get('filesystem')?.get('file-sequential') ?? []
  return ['write + fsync', 'cached read'].map((kind) => ({
    name: kind === 'cached read' ? 'Cached read' : 'Sequential write + fsync',
    rate: aggregate(samples.flatMap((sample) => {
      const metric = sample.metrics?.[kind]
      return metric?.latency.max_ns ? [metric.logical_bytes / MiB / (metric.latency.max_ns / 1e9)] : []
    })),
  }))
}

export function requestCount(report: Report): number {
  return report.trials.flatMap((trial) => trial.results)
    .filter((sample) => sample.scenario.startsWith('http-'))
    .reduce((count, sample) => count + Object.values(sample.metrics ?? {}).reduce((sum, metric) => sum + metric.completed, 0), 0)
}

export function number(value: number, precision = 0): string {
  return new Intl.NumberFormat('en-US', { maximumFractionDigits: precision, minimumFractionDigits: precision }).format(value)
}

function csvValue(value: string | number | undefined) {
  if (typeof value === 'number') return String(value)
  const text = value ?? ''
  return '"' + (/^[=+@-]/.test(text) ? "'" : '') + text.replaceAll('"', '""') + '"'
}

export function makeCSV(rows: Row[], engines: string[], metric: MetricID, unit: string): string {
  const header = ['scenario', 'operation', 'records', 'value_bytes', 'workers', ...engines.flatMap((id) =>
    [`${id} ${metric} (${unit})`, `${id} min`, `${id} max`],
  )]
  const lines = rows.map((row) => [row.scenario.id, row.operation, row.scenario.records, row.scenario.value_bytes,
    row.scenario.workers, ...engines.flatMap((id) => {
      const cell = row.cells[id]
      return [cell?.median, cell?.min, cell?.max]
    }),
  ])
  return [header, ...lines].map((line) => line.map(csvValue).join(',')).join('\r\n') + '\r\n'
}
