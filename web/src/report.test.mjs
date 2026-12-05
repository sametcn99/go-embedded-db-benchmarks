import assert from 'node:assert/strict'
import { test } from 'node:test'
import { cellFor, indexSamples, makeCSV, readFilters, tableRows, toQuery } from './report.ts'

const metric = (completed, p95, errors = 0) => ({
  completed, logical_bytes: completed * 256, errors,
  latency: { p50_ns: p95 / 2, p95_ns: p95, p99_ns: p95 * 2 },
})
const scenario = (id, value_bytes, workers) => ({
  id, layer: 'engine', operation: 'mixed', update_percent: 5, value_bytes, workers, records: 100000,
})
const sample = (scenario, get, update) => ({
  scenario, status: 'Passed', wall_ns: 1e9, metrics: { get: metric(get, 2e6), update: metric(update, 8e6) },
})
const report = {
  scenarios: [scenario('first', 256, 8), scenario('second', 4096, 32)],
  trials: [
    { engine: { id: 'sqlite' }, results: [sample('first', 90, 10), sample('second', 190, 10)] },
    { engine: { id: 'pebble' }, results: [sample('first', 200, 50), sample('second', 200, 20)] },
  ],
}
const index = indexSamples(report)

test('validates metrics by view and roundtrips all shareable controls', () => {
  const filters = readFilters('?view=http&metric=p99&engines=sqlite&q=burst+CRUD&workers=1000&sort=sqlite&dir=desc')
  assert.deepEqual(readFilters(toQuery(filters)), filters)
  assert.equal(readFilters('?view=disk&metric=p95').metric, 'load')
  assert.deepEqual(readFilters('?engines=').engines, [])
})

test('filters data and sorts numerically by a visible engine', () => {
  const filters = readFilters('?sort=sqlite&dir=desc')
  const rows = tableRows(report, index, ['sqlite'], filters)
  assert.deepEqual(rows.map((row) => row.id), ['second', 'first'])
  assert.equal(rows[0].cells.sqlite.median, 200)
  assert.equal(rows[0].cells.pebble, undefined)
  const subset = tableRows(report, index, ['sqlite'], readFilters('?size=4096&workers=32&q=4+KiB'))
  assert.deepEqual(subset.map((row) => row.id), ['second'])
  assert.equal(tableRows(report, index, ['sqlite'], readFilters('?q=nothing')).length, 0)
})

test('reports latency per operation and total errors across repeats', () => {
  const rows = tableRows(report, index, ['sqlite'], readFilters('?metric=p95&workers=8'))
  assert.deepEqual(rows.map((row) => [row.operation, row.cells.sqlite.median]), [['get', 2], ['update', 8]])
  const failed = { status: 'Failed', metrics: { get: metric(4, 6e6, 2) } }
  assert.equal(cellFor([failed, failed], 'errors').median, 4)
  assert.equal(cellFor([failed], 'p95', 'get'), null)
})

test('exports only the filtered rows and selected engine columns', () => {
  const rows = tableRows(report, index, ['sqlite'], readFilters('?workers=32'))
  const csv = makeCSV(rows, ['sqlite'], 'rate', 'ops/s')
  assert.match(csv, /sqlite rate/)
  assert.match(csv, /"second"/)
  assert.doesNotMatch(csv, /pebble|"first"/)
})
