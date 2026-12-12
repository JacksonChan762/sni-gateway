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
      <div className="dial" role="meter" aria-label="TLS capacity used" aria-valuemin={0}
        aria-valuemax={limit} aria-valuenow={Math.min(active, limit)} aria-valuetext={`${active} of ${limit} connections`}>
        <svg viewBox="0 0 140 140" aria-hidden="true">
          <circle cx="70" cy="70" r="65" fill="none" stroke="#53688d" strokeWidth="4" pathLength="100" strokeDasharray=".3 1.7" />
          <circle cx="70" cy="70" r="54" fill="none" stroke="#293e5c" strokeWidth="9" />
          <circle cx="70" cy="70" r="54" fill="none" stroke={free ? '#66d9ed' : '#ffbb69'} strokeWidth="9"
            pathLength="100" strokeDasharray={`${ratio * 100} 100`} transform="rotate(-90 70 70)" />
        </svg>
        <div><strong>{percent}%</strong><span>in use</span></div>
      </div>
      <div className="capacity-copy">
        <h2>TLS connections</h2>
        <p><strong>{active.toLocaleString()}</strong> / {limit.toLocaleString()}</p>
        <p>{free.toLocaleString()} available</p>
        <p>{rejected.toLocaleString()} rejected since restart</p>
      </div>
      {!free && <p className="text-amber-200" role="status">At capacity. New connections will be rejected.</p>}
      <details className="border-t border-gray-800 pt-3 text-xs text-gray-400">
        <summary className="cursor-pointer py-1 font-medium text-indigo-300">How to change the limit</summary>
        <ol className="ml-4 mt-2 list-decimal space-y-1.5">
          <li>In the deployment directory, set <code className="text-gray-200">TLS_MAX_CONNECTIONS</code> in <code className="text-gray-200">.env</code> to the desired limit.</li>
          <li>For Docker Compose, run <code className="select-all break-words text-gray-200">docker compose up -d backend</code> to apply the change.</li>
        </ol>
        <p className="mt-2">Recreating the backend disconnects active TLS connections. Check the new limit here once it starts.</p>
      </details>
    </div>
  )
}

export default function Dashboard() {
  const [auto, setAuto] = useState(true)
  const [issuesOnly, setIssuesOnly] = useState(false)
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
  const rows = issuesOnly ? unhealthy : exits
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
          <h1 className="page-title">Gateway overview</h1>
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
      {queries.map((q, index) => q.error && <div key={index} role="alert" className="card border-red-800 text-red-300 text-sm">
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
          <h2 id="setup-title" className="font-semibold text-white">Get your gateway ready</h2>
          <p className="text-sm text-gray-400">Follow these steps to route your first domain through a VPN.</p>
          <ol className="grid gap-3 sm:grid-cols-3">
            {[
              { title: '1. Connect a VPN exit', detail: 'Add your VPN credentials, start the exit, and check its public IP.', to: '/exits', done: stats.running_exit_count > 0 },
              { title: '2. Choose your domains', detail: 'Add routing rules or subscribe to an automatically updated domain list.', to: '/rules', done: stats.rule_count > 0 || stats.sub_count > 0 },
              { title: '3. Publish your routes', detail: 'Preview and apply your configuration, then point domain DNS to this gateway.', to: '/publish', done: ['success', 'rollback'].includes(stats.last_publish?.status) },
            ].map(step => (
              <li key={step.to} className="rounded-xl border border-gray-700 p-4">
                <Link to={step.to} className="text-indigo-300 font-medium text-sm">{step.title} {step.done && '✓'}</Link>
                <p className="mt-2 text-xs text-gray-400">{step.detail}</p>
              </li>
            ))}
          </ol>
          <Link to="/subscriptions" className="text-sm text-indigo-300">Set up automatic domain-list updates</Link>
        </section>
      )}


      <section className="telemetry" aria-label="Gateway statistics">
        {stats?.tls && stats.tls.limit > 0 && <Capacity {...stats.tls} />}
        <div className="counts">
          {counts.map(({ title, value, to, Icon }) => (
            <Link key={to} to={to}><span><Icon size={16} />{title}</span>
              <strong>{value?.toLocaleString() ?? '—'}</strong><ArrowRight size={15} />
            </Link>
          ))}
        </div>
      </section>
      <div className="overview-grid">
        <section className="card inventory" aria-labelledby="exit-list">
          <div className="section-heading">
            <h2 id="exit-list">VPN exits</h2>
            <Link to="/exits">Manage exits <ArrowRight size={14} /></Link>
          </div>
          <div className="inventory-tools">
            <p className="help">Last recorded status</p>
            {(unhealthy.length > 0 || issuesOnly) && <button aria-pressed={issuesOnly} onClick={() => setIssuesOnly(!issuesOnly)}>
              {issuesOnly ? 'Show all exits' : `${unhealthy.length} unhealthy`}
            </button>}
          </div>
          {!exits ? <p className="blank">{inventory.isLoading ? 'Loading exits…' : 'Exit status unavailable'}</p>
            : !rows?.length ? <p className="blank">{issuesOnly ? 'No unhealthy exits' : <Link to="/exits">Add your first VPN exit</Link>}</p>
            : <ul>{rows.map(exit => (
              <li key={exit.id}>
                <Link to={'/exits?q=' + encodeURIComponent(exit.name)}>
                  <span className="node"><Globe size={18} /></span>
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
          <RouteTest />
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
