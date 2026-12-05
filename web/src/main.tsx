import { Fragment, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import {
  cellFor, displayEngine, enginesOf, filesystemRows, indexSamples, makeCSV, metricsFor,
  number, operationKinds, operationLabel, readFilters, requestCount, scenarioLabel, scenariosFor,
  tableRows, toQuery, valueLabel, views,
} from './report'
import type { Cell, Filters, Manifest, Report, Row, RunSummary, Scenario, View } from './report'
import './style.css'

const base = new URL(document.baseURI)
const relativePath = window.location.pathname.slice(base.pathname.length)
const historicalID = /^runs\/([^/]+)\/(?:index\.html)?$/.exec(relativePath)?.[1]
const inHistory = relativePath === 'history.html' || relativePath === 'history/'
const repository = 'https://github.com/sametcn99/go-embedded-db-benchmarks'
const runPath = (id: string) => `runs/${encodeURIComponent(id)}/`
const formatDate = (value: string) => new Intl.DateTimeFormat('en-GB', {
  dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC',
}).format(new Date(value)) + ' UTC'

function githubLink(value?: string): string | undefined {
  if (!value) return
  try {
    const url = new URL(value)
    if (url.origin === 'https://github.com') {
      url.pathname = url.pathname.replace(/^\/sametcn99\/db-benchmarks\//, '/sametcn99/go-embedded-db-benchmarks/')
      return url.href
    }
  } catch {
    return
  }
}

function useJSON<T>(path?: string) {
  const [state, setState] = useState<{ data?: T; error?: string }>({})
  useEffect(() => {
    if (!path) return
    const request = new AbortController()
    fetch(new URL(path, base), { signal: request.signal })
      .then((response) => {
        if (!response.ok) throw new Error(`Server returned HTTP ${response.status}.`)
        return response.json() as Promise<T>
      })
      .then((data) => setState({ data }))
      .catch((error: Error) => { if (!request.signal.aborted) setState({ error: error.message }) })
    return () => request.abort()
  }, [path])
  return state
}

function App() {
  const manifest = useJSON<Manifest>('manifest.json')
  const id = historicalID ?? manifest.data?.latest
  const report = useJSON<Report>(inHistory || !id ? undefined : runPath(id) + 'results.json')
  const error = manifest.error || report.error
  return <>
    <a href="#main-content" className="skip-link" onClick={(event) => {
      event.preventDefault()
      document.getElementById('main-content')?.focus()
    }}>Skip to content</a>
    <header className="topbar">
      <nav className="frame navigation" aria-label="Main navigation">
        <a className="brand" href="./"><span className="brand-icon" aria-hidden="true"><i /><i /><i /></span>Go Embedded DB Benchmarks</a>
        <div className="nav-links">
          <a href="./" aria-current={!inHistory ? 'page' : undefined}>Explorer</a>
          <a href="history.html" aria-current={inHistory ? 'page' : undefined}>History</a>
          <a href={repository} className="source-link">GitHub <span aria-hidden="true">↗</span></a>
        </div>
      </nav>
    </header>
    <main className="frame" id="main-content" tabIndex={-1}>
      {error && <div className="notice" role="alert"><h1>Could not load benchmark data</h1><p>{error}</p><button onClick={() => window.location.reload()}>Retry</button></div>}
      {!error && !manifest.data && <p className="notice" role="status">Loading run history…</p>}
      {!error && manifest.data && (inHistory
        ? <History runs={manifest.data.runs} latest={manifest.data.latest} />
        : report.data ? <Explorer report={report.data} runs={manifest.data.runs} latest={manifest.data.latest} />
          : <p className="notice" role="status">Loading benchmark results…</p>)}
    </main>
    <footer className="frame footer">Go Embedded DB Benchmarks <a href={repository + '/blob/main/docs/worker-protocol.md'}>Worker protocol ↗</a></footer>
  </>
}

function History({ runs, latest }: { runs: RunSummary[]; latest: string }) {
  const [search, setSearch] = useState('')
  const filtered = runs.filter((run) =>
    [run.id, run.commit, run.started_utc, formatDate(run.started_utc)].join(' ').toLowerCase().includes(search.toLowerCase().trim()),
  )
  return <div className="history-page">
    <div className="intro"><h1>Run history</h1><p>Open a published run to explore its measurements or download the original report.</p></div>
    <div className="history-controls">
      <Search label="Find a run" value={search} onChange={setSearch} placeholder="Run ID, date or commit" />
      <span className="muted" role="status">{number(filtered.length)} of {number(runs.length)} runs</span>
    </div>
    <div className="table-region" tabIndex={0} role="region" aria-label="Run history table">
      <table className="history-table">
        <thead><tr><th scope="col">Run</th><th scope="col">Started</th><th scope="col">Commit</th><th scope="col">Engines</th><th scope="col">Downloads</th></tr></thead>
        <tbody>{filtered.map((run) => <tr key={run.id}>
          <th scope="row"><a href={runPath(run.id)}>{run.id}</a>{run.id === latest && <span className="tag">Latest</span>}</th>
          <td>{formatDate(run.started_utc)}</td><td><code>{run.commit.slice(0, 12)}</code></td><td>{run.engine_count}</td>
          <td className="downloads"><a href={runPath(run.id) + 'report.md'} download>Markdown</a><a href={runPath(run.id) + 'results.json'} download>JSON</a></td>
        </tr>)}</tbody>
      </table>
      {filtered.length === 0 && <p className="empty" role="status">No runs match “{search}”.</p>}
    </div>
  </div>
}

function Explorer({ report, runs, latest }: { report: Report; runs: RunSummary[]; latest: string }) {
  const [filters, setFilters] = useState(() => readFilters(window.location.search))
  const [expanded, setExpanded] = useState('')
  const [notice, setNotice] = useState('')
  const index = useMemo(() => indexSamples(report), [report])
  const engines = useMemo(() => enginesOf(report), [report])
  const visible = engines.map((engine) => engine.id).filter((id) => filters.engines === undefined || filters.engines.includes(id))
  const scenarios = scenariosFor(report, filters.view)
  const workers = [...new Set(scenarios.map((scenario) => scenario.workers))].toSorted((a, b) => a - b)
  const sizes = [...new Set(scenarios.map((scenario) => scenario.value_bytes))].toSorted((a, b) => a - b)
  const activeMetric = metricsFor(filters.view).find((metric) => metric.id === filters.metric)!
  const rows = tableRows(report, index, visible, filters)
  const actions = githubLink(report.actions_url)
  const httpRequests = useMemo(() => requestCount(report), [report])
  const query = toQuery(filters)
  useEffect(() => {
    if (window.location.search !== query) {
      window.history.replaceState(null, '', window.location.pathname + query + window.location.hash)
    }
  }, [query])

  function update(patch: Partial<Filters>) {
    setFilters((current) => ({ ...current, ...patch }))
    setNotice('')
  }
  function selectView(view: View) {
    update({ view, metric: metricsFor(view)[0].id, workers: '', valueSize: '', sort: '', descending: false })
    setExpanded('')
  }
  function toggleEngine(engine: string) {
    const next = visible.includes(engine) ? visible.filter((id) => id !== engine) : [...visible, engine]
    update({ engines: next.length === engines.length ? undefined : next, ...(filters.sort === engine ? { sort: '', descending: false } : {}) })
  }
  function sort(key: string) {
    const descending = filters.sort === key ? !filters.descending : key !== 'scenario' && key !== 'workers' && (filters.metric === 'rate' || filters.metric === 'bandwidth' || filters.metric === 'load')
    update({ sort: key, descending })
  }
  function reset() {
    update({ search: '', engines: undefined, workers: '', valueSize: '', sort: '', descending: false, metric: metricsFor(filters.view)[0].id })
  }
  function downloadCSV() {
    const blob = new Blob([makeCSV(rows, visible, filters.metric, activeMetric.unit)], { type: 'text/csv;charset=utf-8' })
    const href = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = href
    link.download = `benchmarks-${report.id}-${filters.view}.csv`
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(href), 1000)
  }
  async function copyView() {
    const url = new URL(runPath(report.id) + query, base).href
    try {
      await navigator.clipboard.writeText(url)
      setNotice('View link copied.')
    } catch {
      setNotice(url)
    }
  }

  return <>
    <section className="intro">
      <div className="intro-content">
        <div className="run-line"><span className="status"><span aria-hidden="true">●</span> {report.status}</span><span>{formatDate(report.started_utc)}</span></div>
        <h1>Embedded database benchmarks</h1>
        <p>Compare {engines.length} embedded engines on the same record fixtures, then inspect throughput, latency and disk usage.</p>
      </div>
      <div className="run-tools">
        <label className="field"><span>Benchmark run</span><select aria-label="Benchmark run" value={report.id} onChange={(event) => {
          window.location.assign(new URL(runPath(event.target.value) + query, base))
        }}>{runs.map((run) => <option key={run.id} value={run.id}>{run.id === latest ? 'Latest · ' : ''}{formatDate(run.started_utc)}</option>)}</select></label>
        <div className="downloads"><a href={runPath(report.id) + 'report.md'} download>Markdown ↓</a><a href={runPath(report.id) + 'results.json'} download>JSON ↓</a>{actions && <a href={actions}>Actions ↗</a>}</div>
      </div>
    </section>
    <dl className="overview">
      <Stat label="Database engines" value={number(engines.length)} />
      <Stat label="Scenarios per engine" value={number(report.scenarios.filter((s) => s.layer !== 'filesystem').length)} />
      <Stat label="HTTP requests completed" value={number(httpRequests)} />
      <Stat label="Repeats per engine" value={number(report.repeats)} />
    </dl>
    <section className="workspace" aria-label="Benchmark explorer">
      <div className="tabs" role="group" aria-label="Benchmark category">{views.map((view) =>
        <button className="tab" key={view.id} aria-pressed={filters.view === view.id} onClick={() => selectView(view.id)}>{view.label}</button>,
      )}</div>
      <div className="filters">
        <div className="filter-grid">
          <Search label="Search scenarios" value={filters.search} onChange={(search) => update({ search })} placeholder={filters.view === "http" ? "Try burst, steady…" : filters.view === "disk" ? "Try 4 KiB…" : "Try random read, 4 KiB…"} />
          <label className="field"><span>Metric</span><select value={filters.metric} onChange={(event) => update({ metric: metricsFor(filters.view).find((metric) => metric.id === event.target.value)!.id })}>
            {metricsFor(filters.view).map((metric) => <option value={metric.id} key={metric.id}>{metric.label}</option>)}
          </select></label>
          {workers.length > 1 && <label className="field"><span>Concurrency</span><select value={filters.workers} onChange={(event) => update({ workers: event.target.value })}><option value="">All workers</option>{workers.map((count) => <option key={count} value={count}>{count} workers</option>)}</select></label>}
          {sizes.length > 1 && <label className="field"><span>Record value</span><select value={filters.valueSize} onChange={(event) => update({ valueSize: event.target.value })}><option value="">All sizes</option>{sizes.map((size) => <option value={size} key={size}>{valueLabel(size)}</option>)}</select></label>}
        </div>
        <div className="engine-controls"><div className="engine-list" role="group" aria-label="Database engines">{engines.map(({ id }) =>
          <button key={id} className="engine" aria-pressed={visible.includes(id)} onClick={() => toggleEngine(id)}>{displayEngine(id)}</button>,
        )}</div><button className="text-button" onClick={reset}>Reset</button></div>
      </div>
      <div className="table-toolbar">
        <div><h2>{activeMetric.label} <span className="metric-unit">{activeMetric.unit}</span></h2>
          <p>{views.find((view) => view.id === filters.view)?.description}</p></div>
        <div className="toolbar-actions"><button onClick={() => void copyView()}>Share view</button><button className="strong-button" onClick={downloadCSV} disabled={rows.length === 0 || visible.length === 0}>Export CSV</button></div>
      </div>
      {notice && <p className="feedback" role="status">{notice}</p>}
      {visible.length === 0 ? <p className="empty" role="status">Select at least one database engine.</p> : <>
        <div className="table-region" tabIndex={0} role="region" aria-label="Benchmark comparison table">
          <table className="comparison">
            <thead><tr>
              <SortHeader id="scenario" filters={filters} onSort={sort}>Scenario</SortHeader>
              <SortHeader id="workers" filters={filters} onSort={sort}>{filters.view === 'http' ? 'Clients' : 'Workers'}</SortHeader>
              {visible.map((id) => <SortHeader key={id} id={id} filters={filters} onSort={sort}>{displayEngine(id)}</SortHeader>)}
            </tr></thead>
            <tbody>{rows.map((row) => <Fragment key={row.id}>
              <tr>
                <th scope="row"><button className="row-toggle" aria-expanded={expanded === row.id} onClick={() => setExpanded(expanded === row.id ? '' : row.id)}>
                  <span className="chevron" aria-hidden="true">{expanded === row.id ? '−' : '+'}</span>
                  <span><strong>{scenarioLabel(row.scenario)}{row.operation && ` · ${operationLabel(row.operation)}`}</strong><small>{valueLabel(row.scenario.value_bytes)} · {number(row.scenario.records)} records</small></span>
                </button></th>
                <td>{number(row.scenario.workers)}</td>
                {visible.map((id) => <td key={id}><CellValue cell={row.cells[id]} precision={activeMetric.precision} total={filters.metric === 'errors'} /></td>)}
              </tr>
              {expanded === row.id && <tr className="detail-row"><td colSpan={visible.length + 2}><ScenarioDetails row={row} engines={visible} index={index} /></td></tr>}
            </Fragment>)}</tbody>
          </table>
          {rows.length === 0 && <p className="empty" role="status">No scenarios match these filters.</p>}
        </div>
        <div className="table-foot"><span role="status">{number(rows.length)} rows · {number(visible.length)} engines</span><span>{filters.metric === 'errors' ? 'Total over all repeats' : 'Median and range across repeats'}</span></div>
      </>}
    </section>
    {filters.view === 'disk' && <section className="context-panel"><h2>Filesystem baseline</h2><p>Same runner volume as the benchmark data. Write throughput includes fsync.</p>
      <dl className="baseline">{filesystemRows(index).map(({ name, rate }) => <div key={name}><dt>{name}</dt><dd><CellValue cell={rate} precision={2} /> <small>MiB/s</small></dd></div>)}</dl>
    </section>}
    <RunContext report={report} engines={engines} />
  </>
}

function Search({ label, value, onChange, placeholder }: { label: string; value: string; onChange: (value: string) => void; placeholder: string }) {
  return <label className="field search-field"><span>{label}</span><span className="search-input"><span aria-hidden="true">⌕</span><input type="search" maxLength={120} value={value} onChange={(event) => onChange(event.target.value)} placeholder={placeholder} /></span></label>
}
function Stat({ label, value }: { label: string; value: string }) {
  return <div><dt>{label}</dt><dd>{value}</dd></div>
}
function CellValue({ cell, precision, total }: { cell: Cell | null; precision: number; total?: boolean }) {
  if (!cell) return <span className="muted" aria-label="No samples">—</span>
  return <span className="cell-value"><strong>{number(cell.median, precision)}</strong>
    {!total && cell.repeats > 1 && <small>{number(cell.min, precision)}–{number(cell.max, precision)}</small>}</span>
}
function SortHeader({ id, filters, onSort, children }: { id: string; filters: Filters; onSort: (id: string) => void; children: ReactNode }) {
  const direction = filters.sort === id ? filters.descending ? 'descending' : 'ascending' : undefined
  return <th scope="col" aria-sort={direction}><button onClick={() => onSort(id)}>{children}<span className="sort-icon" aria-hidden="true">{direction === 'ascending' ? '↑' : direction === 'descending' ? '↓' : '↕'}</span></button></th>
}

function ScenarioDetails({ row, engines, index }: { row: Row; engines: string[]; index: ReturnType<typeof indexSamples> }) {
  const s: Scenario = row.scenario
  const kinds = row.operation ? [row.operation] : operationKinds(index, engines, s)
  return <div className="detail">
    <h3>{scenarioLabel(s)} · measurement details</h3>
    <p>{number(s.operations)} {s.operation === 'reopen' ? 'seed records' : 'operations'} per repeat · {s.batch} record{s.batch === 1 ? '' : 's'} per batch</p>
    <table className="detail-table"><thead><tr><th scope="col">Engine</th><th scope="col">Operation</th><th scope="col">p50 ms</th><th scope="col">p95 ms</th><th scope="col">p99 ms</th><th scope="col">Errors</th></tr></thead>
      <tbody>{engines.flatMap((engine) => kinds.map((kind) => {
        const samples = index.get(engine)?.get(s.id) ?? []
        return <tr key={engine + ':' + kind}><th scope="row">{displayEngine(engine)}</th><td>{operationLabel(kind)}</td>
          {(['p50', 'p95', 'p99', 'errors'] as const).map((metric) => <td key={metric}><CellValue cell={cellFor(samples, metric, kind)} precision={metric === 'errors' ? 0 : 3} total={metric === 'errors'} /></td>)}</tr>
      }))}</tbody>
    </table>
  </div>
}

function RunContext({ report, engines }: { report: Report; engines: ReturnType<typeof enginesOf> }) {
  return <section className="context-panel">
    <details><summary>Run environment and methodology</summary>
      <dl className="context-grid"><Stat label="CPU" value={report.host.cpu} /><Stat label="Target" value={report.host.os + '/' + report.host.arch} />
        <Stat label="Go" value={report.host.go_version} /><Stat label="Go workers" value={number(report.host.gomaxprocs)} />
        <Stat label="Filesystem" value={report.host.filesystem} /><Stat label="Runner image" value={report.host.runner_image || 'Local run'} />
        <Stat label="Fixture seed" value={String(report.seed)} /><Stat label="Source commit" value={report.commit.slice(0, 12)} /></dl>
      <p>Each engine replays the same seeded fixture and trace on one runner. Reported rates and percentiles use medians from successful repeats. Latency views show each operation separately. Use the full Markdown report for reproduction commands, commit settings and timing boundaries.</p>
      <div className="table-region" tabIndex={0} role="region" aria-label="Database settings"><table>
        <thead><tr><th scope="col">Engine</th><th scope="col">Version</th><th scope="col">Durability and concurrency</th></tr></thead>
        <tbody>{engines.map((engine) => <tr key={engine.id}><th scope="row">{displayEngine(engine.id)}</th><td>{engine.engine_version}</td><td>{engine.durability}</td></tr>)}</tbody>
      </table></div>
    </details>
  </section>
}

createRoot(document.getElementById('root')!).render(<App />)
