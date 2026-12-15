import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Activity, ArrowRight, Globe, ListFilter, RotateCcw, Rss, Shield, Upload } from 'lucide-react'
import { getStats, getExits, getApiError, getAccessStatus, getPublishStatus, type Stats } from '../api/client'
import RouteTest from '../components/RouteTest'
import { AccessBanner, accessStatusKey } from './AccessControl'

function Capacity({ active, limit, rejected }: NonNullable<Stats['tls']>) {
  const free = Math.max(0, limit - active)
  const ratio = Math.min(1, active / limit)
  const percent = ratio > 0 && ratio < .01 ? '<1' : ratio < 1 ? Math.min(99, Math.round(ratio * 100)) : 100
  return (
    <div className="capacity">
      <h2>TLS connections</h2>
      <p><strong>{active.toLocaleString()}</strong> / {limit.toLocaleString()} <b>{percent}%</b></p>
      <meter aria-label="TLS capacity used" min={0} max={limit} value={Math.min(active, limit)}
        aria-valuetext={`${active} of ${limit} connections`} />
      <p>{free.toLocaleString()} available · {rejected.toLocaleString()} rejected since restart</p>
      {!free && <p role="alert">At capacity. New connections will be rejected.</p>}
      <details className="border-t border-slate-200 pt-3 text-xs text-slate-600">
        <summary className="cursor-pointer py-1 font-medium text-blue-700">How to change the limit</summary>
        <ol className="ml-4 mt-2 list-decimal space-y-1.5">
          <li>In the deployment directory, set <code className="text-slate-800">TLS_MAX_CONNECTIONS</code> in <code className="text-slate-800">.env</code> to the desired limit.</li>
          <li>For Docker Compose, run <code className="select-all break-words text-slate-800">docker compose up -d backend</code> to apply the change.</li>
        </ol>
        <p className="mt-2">Recreating the backend disconnects active TLS connections. Check the new limit here once it starts.</p>
      </details>
    </div>
  )
}

type ExitFilter = 'Running' | 'Unhealthy' | 'Other' | 'All'

function ExitMap({ running, unhealthy, total, filter, onFilter }: {
  running: number; unhealthy: number; total: number
  filter: ExitFilter; onFilter: (value: ExitFilter) => void
}) {
  const lanes = [
    { label: 'Running', count: running, color: '#008368' },
    { label: 'Unhealthy', count: unhealthy, color: '#cd660a' },
    { label: 'Other', count: total - running - unhealthy, color: '#76869a' },
  ] as const
  return (
    <div className="routing-map">
      <div><h2>VPN exits</h2><strong>{total}</strong> configured</div>
      <svg aria-hidden="true" viewBox="0 0 260 120" preserveAspectRatio="none">
        {lanes.map(({ color, count }, i) => (
          <path key={color} d={`M0 60 H20 C120 60 125 ${12 + 48*i} 230 ${12 + 48*i} H260`}
            fill="none" stroke={color} strokeDasharray={count ? undefined : '3 5'}
            strokeWidth={count ? 2 + 10*count/total : 1} opacity={count ? .75 : .4} />
        ))}
      </svg>
      <ul>{lanes.map(({ color, count, label }) =>
        <li key={color}><button aria-pressed={filter === label} aria-controls="exit-inventory"
          onClick={() => onFilter(filter === label ? 'All' : label)}>
          <i style={{ background: color }} />{label}<b>{count}</b>
        </button></li>)}</ul>
    </div>
  )
}

export default function Dashboard() {
  const [auto, setAuto] = useState(true)
  const [filter, setFilter] = useState<ExitFilter>('All')
  const show = (value: ExitFilter) => {
    setFilter(value)
    const section = document.getElementById('exit-inventory')
    section?.focus({ preventScroll: true })
    section?.scrollIntoView({ block: 'nearest' })
  }
  const refetchInterval = auto ? 15_000 : false
  const metrics = useQuery({ queryKey: ['stats'], queryFn: getStats, refetchInterval })
  const inventory = useQuery({ queryKey: ['exits'], queryFn: getExits, refetchInterval })
  const policy = useQuery({ queryKey: accessStatusKey, queryFn: getAccessStatus, refetchInterval })
  const publication = useQuery({
    queryKey: ['publish-status'], queryFn: getPublishStatus, refetchInterval: auto ? 30_000 : false, refetchOnMount: 'always',
  })
  const queries = [metrics, inventory, policy, publication]
  const busy = queries.some(q => q.isFetching)
  const updated = Math.min(...queries.map(q => q.dataUpdatedAt))
  const { data: stats, error: statsError } = metrics
  const { data: exits, error: exitsError } = inventory
  const last = stats?.last_publish
  const unhealthy = exits?.filter(e => e.status === 'unhealthy') ?? []
  const rows = exits?.filter(exit => {
    if (filter === 'All') return true
    if (filter === 'Other') return !['running', 'unhealthy'].includes(exit.status)
    return exit.status === filter.toLowerCase()
  }).sort((a, b) => Number(b.status === 'unhealthy') - Number(a.status === 'unhealthy'))
  const counts = [
    { title: 'Running exits', value: stats?.running_exit_count, to: '/exits?status=running', Icon: Activity },
    { title: 'Enabled exits', value: stats?.exit_count, to: '/exits', Icon: Globe },
    { title: 'Enabled manual rules', value: stats?.rule_count, to: '/rules', Icon: ListFilter },
    { title: 'Enabled lists', value: stats?.sub_count, to: '/subscriptions', Icon: Rss },
  ]

  return (
    <div className="overview">
      <div className="page-header">
        <div>
          <h1 className="page-title">Overview</h1>
          <p className="page-subtitle">{updated > 0 ? 'Data as of ' + new Date(updated).toLocaleTimeString()
            : busy ? 'Retrieving gateway status…' : 'Some data is unavailable'}</p>
        </div>
        <div className="refresh-tools">
          <label><input type="checkbox" title="Gateway data every 15s, publish status every 30s" checked={auto} onChange={event => setAuto(event.target.checked)} />Auto-refresh</label>
          <button className="btn-secondary" disabled={busy} onClick={() => queries.forEach(q => void q.refetch())}>
            <RotateCcw size={15} className={busy ? 'animate-spin' : ''} />Refresh
          </button>
        </div>
      </div>
      {queries.map((q, index) => q.error && <div key={index} role="alert" className="card border-red-200 text-red-700 text-sm">
        {['Gateway statistics', 'Exit status', 'Access control', 'Publish status'][index]} unavailable. {getApiError(q.error)}
        {q.data && ' Displaying earlier data.'} Use Refresh to retry.
      </div>)}
      {policy.data && policy.data.mode !== 'protected' && <div className="policy-warning">
        <AccessBanner mode={policy.data.mode} />
        <Link className="btn-secondary" to="/access-control">Manage access <ArrowRight size={14} /></Link>
      </div>}
      {publication.data?.pending && <Link className="attention" to="/publish">
        Saved changes are waiting to be published. Review routes <ArrowRight size={16} />
      </Link>}
      {stats && !statsError && !exitsError && (!stats.exit_count || (!stats.rule_count && !stats.sub_count) || !stats.last_publish?.id) && (
        <section className="card space-y-4" aria-labelledby="setup-title">
          <h2 id="setup-title" className="font-semibold text-slate-950">Get your gateway ready</h2>
          <p className="text-sm text-slate-600">Follow these steps to route your first domain through a VPN.</p>
          <ol className="grid gap-3 sm:grid-cols-3">
            {[
              { title: '1. Connect a VPN exit', detail: 'Add your VPN credentials, start the exit, and check its public IP.', to: '/exits', done: stats.running_exit_count > 0 },
              { title: '2. Choose your domains', detail: 'Add routing rules or subscribe to an automatically updated domain list.', to: '/rules', done: stats.rule_count > 0 || stats.sub_count > 0 },
              { title: '3. Publish your routes', detail: 'Preview and apply your configuration, then point domain DNS to this gateway.', to: '/publish', done: ['success', 'rollback'].includes(stats.last_publish?.status) },
            ].map(step => (
              <li key={step.to} className="rounded-xl border border-slate-200 p-4">
                <Link to={step.to} className="text-blue-700 font-medium text-sm">{step.title} {step.done && '✓'}</Link>
                <p className="mt-2 text-xs text-slate-600">{step.detail}</p>
              </li>
            ))}
          </ol>
          <Link to="/subscriptions" className="text-sm text-blue-700">Set up automatic domain-list updates</Link>
        </section>
      )}


      <section className="telemetry" aria-label="Gateway statistics">
        {exits && <ExitMap filter={filter} onFilter={show} total={exits.length} unhealthy={unhealthy.length}
          running={exits.filter(exit => exit.status === 'running').length} />}
        {stats?.tls && stats.tls.limit > 0 && <Capacity {...stats.tls} />}
      </section>
      <div className="counts">
          {counts.map(({ title, value, to, Icon }) => (
            <Link key={to} to={to}><span><Icon size={16} />{title}</span>
              <strong>{value?.toLocaleString() ?? '—'}</strong><ArrowRight size={15} />
            </Link>
          ))}
      </div>
      <div className="overview-grid">
        <section id="exit-inventory" tabIndex={-1} className="card inventory" aria-labelledby="exit-list">
          <div className="section-heading">
            <h2 id="exit-list">Exit inventory</h2>
            <Link to="/exits">Manage exits <ArrowRight size={14} /></Link>
          </div>
          <div className="inventory-tools">
            <p className="help" aria-live="polite">{filter === 'All' ? 'Last recorded status' : filter + ' · ' + (rows?.length ?? 0)}</p>
            {filter !== 'All' ? <button onClick={() => show('All')}>Show all exits</button>
              : unhealthy.length > 0 && <button onClick={() => show('Unhealthy')}>{unhealthy.length} unhealthy</button>}
          </div>
          {!exits ? <p className="blank">{inventory.isLoading ? 'Loading exits…' : 'Exit status unavailable'}</p>
            : !rows?.length ? <p className="blank">{filter !== 'All' ? 'No exits in this group' : <Link to="/exits">Add your first VPN exit</Link>}</p>
            : <ul>{rows.map(exit => (
              <li key={exit.id}>
                <Link to={'/exits?q=' + encodeURIComponent(exit.name)}>
                  <span className="node">{exit.name.slice(0, 2).toUpperCase()}</span>
                  <div>
                    <strong>{exit.name}</strong>
                    <p>{[exit.provider, exit.protocol, exit.country, exit.city].filter(Boolean).join(' · ')}</p>
                  </div>
                  <code>{exit.public_ip || '—'}</code>
                  <div className="exit-state">
                    <span className={exit.status === 'running' ? 'badge-green' : exit.status === 'unhealthy' ? 'badge-yellow' : 'badge-gray'}>
                      {exit.status.replace(/_/g, ' ')}
                    </span>
                    {!exit.enabled && <p>Disabled</p>}
                  </div>
                </Link>
              </li>
            ))}</ul>}
        </section>
        <div className="tools">
          <RouteTest editable />
          <section className="card records">
            <Link to="/publish"><Upload size={16} />Last publish <ArrowRight size={14} /></Link>
            {last?.id ? <div>
              <span className={last.status === 'failed' ? 'badge-red' : last.status === 'success' ? 'badge-green' : 'badge-gray'}>{last.status}</span>
              <code>{last.version}</code>
              <p className="help">{new Date(last.created_at).toLocaleString()}</p>
              {last.message && <p className="help">{last.message}</p>}
            </div> : <p className="help">{stats ? 'No publish history' : '—'}</p>}
            <Link to="/access-control"><Shield size={16} />Access control <ArrowRight size={14} /></Link>
            {policy.error ? <p className="help">Status unavailable</p> : policy.data && <p className="help">
              {policy.data.mode === 'protected' ? 'Enforcement on' : policy.data.mode === 'unprotected' ? 'Unprotected' : 'Setup required'}
              {' · '}{policy.data.counts.allowed.toLocaleString()} allowed · {policy.data.counts.denied.toLocaleString()} denied
            </p>}
          </section>
        </div>
      </div>
    </div>
  )
}
