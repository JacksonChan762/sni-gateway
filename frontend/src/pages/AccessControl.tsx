import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Plus, ShieldCheck, Trash2 } from 'lucide-react'
import {
  getAccessCountries, getAccessStatus, getApiError, getControlDDevices, previewAccess,
  saveAccessSettings, syncControlD, type AccessSettings, type AccessStatus,
} from '../api/client'
import { useConfirm } from '../components/ConfirmModal'
import { useToast } from '../components/Toast'

export const accessStatusKey = ['access-control']

const regionNames = new Intl.DisplayNames(['en'], { type: 'region' })
const countryName = (code: string) =>
  code === 'HK' ? 'Hong Kong' : code === 'TW' ? 'Taiwan' : regionNames.of(code) ?? code

function toggleValue(items: string[], value: string) {
  return items.includes(value) ? items.filter(item => item !== value) : [...items, value]
}

export function AccessBanner({ mode }: { mode: AccessStatus['mode'] }) {
  if (mode === 'protected') {
    return <div className="badge-green px-3 py-1.5"><ShieldCheck size={15} aria-hidden="true" /> Enforcement on</div>
  }
  return (
    <div role="status" className={'flex gap-3 rounded-xl border px-4 py-3 text-sm ' +
      (mode === 'unprotected' ? 'border-red-800 bg-red-950/50 text-red-200' : 'border-amber-800 bg-amber-950/50 text-amber-200')}>
      <AlertTriangle size={18} className="mt-0.5 shrink-0" aria-hidden="true" />
      <p>{mode === 'unprotected'
        ? 'Public ingress is unprotected. Anyone who can reach the gateway can use its published routes.'
        : 'Public forwarding is blocked. Add a trusted IP or CIDR and enable enforcement to activate it.'}</p>
    </div>
  )
}

function AccessHealth({ status }: { status: AccessStatus }) {
  const geoLabel = {
    not_configured: 'Not configured', unavailable: 'Unavailable', stale: 'Expired', ready: 'Ready',
  }[status.geoip.state]
  return (
    <section className="card space-y-4" aria-labelledby="access-health">
      <div>
        <h2 id="access-health" className="text-base font-semibold text-white">Ingress decisions</h2>
        <p className="mt-1 text-sm text-gray-400">Since the gateway last started.</p>
      </div>
      <dl className="grid grid-cols-2 gap-3">
        <div className="rounded-xl border border-gray-800 bg-gray-950/50 px-4 py-3">
          <dt className="text-xs text-gray-400">Allowed</dt>
          <dd className="mt-1 text-2xl font-semibold text-emerald-300 tabular-nums">{status.counts.allowed.toLocaleString()}</dd>
        </div>
        <div className="rounded-xl border border-gray-800 bg-gray-950/50 px-4 py-3">
          <dt className="text-xs text-gray-400">Denied</dt>
          <dd className="mt-1 text-2xl font-semibold text-amber-300 tabular-nums">{status.counts.denied.toLocaleString()}</dd>
        </div>
      </dl>
      <div className="border-t border-gray-800 pt-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium text-gray-200">Country database</h3>
          <span className={status.geoip.state === 'ready' ? 'badge-green' : 'badge-yellow'}>{geoLabel}</span>
        </div>
        {status.geoip.built_at && <p className="mt-2 text-sm text-gray-400">
          Built {new Date(status.geoip.built_at).toLocaleDateString()} · {Math.floor(status.geoip.age_seconds / 86400)} days old
        </p>}
        <p className="mt-2 text-xs text-gray-400">
          IP geolocation by <a className="text-indigo-300 underline" href="https://db-ip.com/">DB-IP.com</a>
        </p>
      </div>
    </section>
  )
}

function PreviewPolicy() {
  const [ip, setIP] = useState('')
  const preview = useMutation({ mutationFn: previewAccess })
  const reasons: Record<string, string> = {
    manual_allowlist: 'Matched a manual allowlist entry.',
    manual_allowlist_disabled: 'The manual allowlist is off.',
    untrusted_ip: 'No trusted IP or CIDR matched.',
    country_denied: 'The country was unavailable or outside the allowlist.',
    setup_required: 'Public forwarding is blocked pending setup.',
    enforcement_disabled: 'Source enforcement is disabled.',
  }
  return (
    <section className="card space-y-3" aria-labelledby="preview-access">
      <div>
        <h2 id="preview-access" className="text-base font-semibold text-white">Preview saved policy</h2>
        <p className="mt-1 text-sm text-gray-400">Check a source IP. The gateway still requires a published destination rule.</p>
      </div>
      <form className="flex flex-wrap items-end gap-2" onSubmit={event => { event.preventDefault(); preview.mutate(ip.trim()) }}>
        <label className="min-w-[10rem] flex-1">
          <span className="label">Source IP</span>
          <input className="input font-mono" value={ip} onChange={event => { setIP(event.target.value); preview.reset() }}
            placeholder="203.0.113.10" spellCheck={false} />
        </label>
        <button className="btn-secondary min-h-10" disabled={!ip.trim() || preview.isPending}>Check</button>
      </form>
      {preview.error && <p role="alert" className="text-sm text-red-300">{getApiError(preview.error)}</p>}
      {preview.data && <p role="status" className="text-sm text-gray-300">
        <span className={preview.data.allowed ? 'badge-green mr-2' : 'badge-red mr-2'}>{preview.data.allowed ? 'Allowed' : 'Denied'}</span>
        {reasons[preview.data.reason] ?? 'Invalid source IP.'}{' '}
        {preview.data.country && <span>Country: {countryName(preview.data.country)} ({preview.data.country}).</span>}
      </p>}
    </section>
  )
}

function CountryPicker({ selected, onChange }: { selected: string[]; onChange: (selected: string[]) => void }) {
  const [search, setSearch] = useState('')
  const countries = useQuery({ queryKey: ['access-countries'], queryFn: getAccessCountries, staleTime: Infinity })
  const query = search.trim().toLowerCase()
  const visible = (countries.data ?? []).map(code => ({ code, name: countryName(code) }))
    .filter(({ code, name }) => `${name} ${code}`.toLowerCase().includes(query))
    .sort((a, b) => a.name.localeCompare(b.name))

  return (
    <div className="space-y-3">
      <label className="block">
        <span className="label">Search countries and territories</span>
        <input className="input" value={search} onChange={event => setSearch(event.target.value)} placeholder="Name or two-letter code" />
      </label>
      <p className="text-xs text-gray-400">{selected.length} selected{selected.length > 0 && ` · ${selected.join(', ')}`}</p>
      {countries.error && <p role="alert" className="text-sm text-red-300">{getApiError(countries.error)}</p>}
      <div className="max-h-48 overflow-y-auto rounded-xl border border-gray-800 p-2" aria-label="Countries and territories">
        {visible.map(({ code, name }) => (
          <label key={code} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-2 text-sm text-gray-200 hover:bg-gray-800">
            <input type="checkbox" checked={selected.includes(code)} onChange={() => onChange(toggleValue(selected, code))} />
            <span className="flex-1">{name}</span><span className="font-mono text-xs text-gray-400">{code}</span>
          </label>
        ))}
        {visible.length === 0 && !countries.error && <p className="px-2 py-1 text-sm text-gray-400">
          {countries.isPending ? 'Loading countries…' : 'No matching countries.'}
        </p>}
      </div>
    </div>
  )
}

function ControlDSettings({ live, draft, onChange }: {
  live: AccessStatus
  draft: AccessSettings['control_d']
  onChange: (value: AccessSettings['control_d']) => void
}) {
  const client = useQueryClient()
  const devices = useMutation({ mutationFn: getControlDDevices })
  const sync = useMutation({
    mutationFn: syncControlD,
    onSettled: () => { void client.invalidateQueries({ queryKey: accessStatusKey }) },
  })
  const discovered = new Map(devices.data?.map(device => [device.id, device.name]))
  const allIDs = Array.from(new Set([...draft.endpoint_ids, ...discovered.keys()]))
  const status = live.control_d

  return (
    <section className="card space-y-4" aria-labelledby="controld-settings">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="controld-settings" className="text-base font-semibold text-white">Control D</h2>
        <span className={status.state === 'unverified' ? 'badge-yellow' : 'badge-gray'}>
          {status.state === 'unverified' ? 'Unverified' : 'Diagnostics off'}
        </span>
      </div>
      <p className="text-sm text-gray-400">The Known IPs API lacks documented per-IP authorization and freshness. Dynamic grants are disabled.</p>
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-gray-800 bg-gray-950/50 p-3">
        <span className="text-sm text-gray-300">Read-only token · {status.token_configured ? 'Configured on server' : 'Missing'}</span>
        <button type="button" className="btn-secondary" onClick={() => devices.mutate()} disabled={!status.token_configured || devices.isPending}>
          {devices.isPending ? 'Checking…' : 'Test token and load endpoints'}
        </button>
      </div>
      {devices.error && <p role="alert" className="text-sm text-red-300">{getApiError(devices.error)}</p>}
      {devices.isSuccess && <p role="status" className="text-sm text-emerald-300">Connected. {devices.data.length} endpoints returned.</p>}
      <label className="flex items-center gap-2 text-sm text-gray-200">
        <input type="checkbox" checked={draft.enabled} onChange={event => onChange({ ...draft, enabled: event.target.checked })} />
        Enable periodic endpoint checks
      </label>
      {allIDs.length > 0 && <fieldset className="max-h-44 space-y-2 overflow-y-auto rounded-xl border border-gray-800 px-3 pb-3">
        <legend className="label px-1">Selected endpoints</legend>
        {allIDs.map(id => <label key={id} className="flex items-center gap-2 text-sm text-gray-200">
          <input type="checkbox" checked={draft.endpoint_ids.includes(id)}
            onChange={() => onChange({ ...draft, endpoint_ids: toggleValue(draft.endpoint_ids, id) })} />
          <span className="min-w-0 break-all">{discovered.get(id) || id}</span>
        </label>)}
      </fieldset>}
      <div className="grid grid-cols-2 gap-3">
        <label><span className="label">Refresh interval (s)</span>
          <input type="number" min={60} max={3600} className="input" value={draft.refresh_interval_seconds || ''}
            onChange={event => onChange({ ...draft, refresh_interval_seconds: Number(event.target.value) })} required />
        </label>
        <label><span className="label">Request timeout (s)</span>
          <input type="number" min={1} max={10} className="input" value={draft.timeout_seconds || ''}
            onChange={event => onChange({ ...draft, timeout_seconds: Number(event.target.value) })} required />
        </label>
      </div>
      <div className="space-y-3 border-t border-gray-800 pt-4">
        <dl className="grid grid-cols-2 gap-3 text-sm">
          <div><dt className="text-gray-400">Last successful check</dt><dd>{status.last_successful_sync ? new Date(status.last_successful_sync).toLocaleString() : '—'}</dd></div>
          <div><dt className="text-gray-400">Next scheduled check</dt><dd>{status.next_scheduled_sync ? new Date(status.next_scheduled_sync).toLocaleString() : '—'}</dd></div>
          <div><dt className="text-gray-400">Failing endpoints</dt><dd>{status.failed_endpoints}</dd></div>
          <div><dt className="text-gray-400">Active dynamic IPs</dt><dd>0</dd></div>
        </dl>
        {status.error && <p className="text-sm text-amber-300">{status.error}</p>}
        <button type="button" className="btn-secondary" disabled={sync.isPending || !status.token_configured || status.state === 'disabled'}
          onClick={() => sync.mutate()}>{sync.isPending ? 'Checking…' : 'Check next endpoint now'}</button>
        {sync.error && <p role="alert" className="text-sm text-red-300">{getApiError(sync.error)}</p>}
        {sync.isSuccess && <p role="status" className="text-sm text-emerald-300">Endpoint responded.</p>}
      </div>
    </section>
  )
}

function PolicyEditor({ live }: { live: AccessStatus }) {
  const [draft, setDraft] = useState(live.settings)
  const [revision, setRevision] = useState(live.revision)
  const [saved, setSaved] = useState(live.settings)
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved)
  const outdated = revision !== live.revision
  const toast = useToast()
  const client = useQueryClient()
  const { confirm, modal } = useConfirm()
  const save = useMutation({
    mutationFn: () => saveAccessSettings(revision, draft),
    onSuccess: status => {
      setDraft(status.settings)
      setSaved(status.settings)
      setRevision(status.revision)
      client.setQueryData(accessStatusKey, status)
      toast.success('Access control saved.')
    },
    onSettled: () => { void client.invalidateQueries({ queryKey: accessStatusKey }) },
  })
  const reload = () => {
    setDraft(live.settings)
    setSaved(live.settings)
    setRevision(live.revision)
    save.reset()
  }
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (draft.enabled === false && live.mode === 'protected' && !await confirm({
      title: 'Disable public ingress enforcement?',
      message: 'Anyone who can reach the gateway will be able to use its published routes.',
      confirmText: 'Disable enforcement', dangerous: true,
    })) return
    save.mutate()
  }

  const entries = draft.manual_ip_allowlist
  const manualEnabled = draft.manual_ip_allowlist_enabled ?? true
  const countryEnabled = draft.country_filter.enabled
  const hasManualEntries = manualEnabled && entries.length > 0
  const controlDSelected = draft.control_d.enabled && draft.control_d.endpoint_ids.length > 0
  const missingSource = !live.settings.enabled && draft.enabled && !hasManualEntries && !controlDSelected
  const updateEntry = (index: number, property: 'network' | 'description', value: string) => {
    setDraft({ ...draft, manual_ip_allowlist: entries.map((entry, i) => i === index ? { ...entry, [property]: value } : entry) })
  }

  return (<>
    <form onSubmit={submit} className="space-y-4">
      {draft.enabled && !hasManualEntries && <p role="status" className="rounded-xl border border-amber-800 bg-amber-950/50 px-4 py-3 text-sm text-amber-200">
        {missingSource ? 'Enable the manual allowlist with an IP or CIDR, or select a Control D endpoint and enable checks.' :
          controlDSelected ? 'Control D provides diagnostics only. With no active manual IP entries, this policy blocks all public forwarding.' :
            'This policy blocks all public forwarding because there are no active manual IP entries.'}
      </p>}
      <section className="card space-y-4" aria-labelledby="source-policy">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="source-policy" className="text-base font-semibold text-white">Source policy</h2>
          <label className="flex items-center gap-2 text-sm font-medium text-gray-200">
            <input type="checkbox" checked={draft.enabled} onChange={event => setDraft({ ...draft, enabled: event.target.checked })} />
            Enforce access control
          </label>
        </div>
        <p className="text-sm text-gray-400">Country filtering adds a requirement for sources matched by the manual IP allowlist.</p>
        <div className="border-t border-gray-800 pt-4">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-semibold text-gray-200">Manual IP allowlist</h3>
            <button type="button" className="btn-secondary" disabled={entries.length >= 2048}
              onClick={() => setDraft({ ...draft, manual_ip_allowlist: [...entries, { network: '', description: '' }] })}>
              <Plus size={15} aria-hidden="true" /> Add address
            </button>
          </div>
          <label className="mb-3 flex items-center gap-2 text-sm font-medium text-gray-200">
            <input type="checkbox" checked={manualEnabled}
              onChange={event => setDraft({ ...draft, manual_ip_allowlist_enabled: event.target.checked })} />
            Use manual IP allowlist
          </label>
          {!manualEnabled && <p className="mb-3 text-sm text-gray-400">Saved entries are kept for when the manual allowlist is turned back on.</p>}
          {manualEnabled && entries.length === 0 && <p className="text-sm text-gray-400">No manual addresses configured.</p>}
          <div className="space-y-3">
            {entries.map((entry, index) => <div key={index} className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
              <label className="min-w-0"><span className="label">IP or CIDR {index + 1}</span>
                <input className="input font-mono" value={entry.network} onChange={event => updateEntry(index, 'network', event.target.value)}
                  placeholder="203.0.113.0/24" required spellCheck={false} maxLength={64} />
              </label>
              <label className="col-start-1 min-w-0 sm:col-start-2">
                <span className="label">Description (optional)</span>
                <input className="input" value={entry.description} onChange={event => updateEntry(index, 'description', event.target.value)} maxLength={200} />
              </label>
              <button type="button" aria-label={`Remove address ${index + 1}`} className="btn-ghost col-start-2 row-start-1 min-h-10 hover:text-red-300 sm:col-start-3"
                onClick={() => setDraft({ ...draft, manual_ip_allowlist: entries.filter((_, i) => i !== index) })}><Trash2 size={16} aria-hidden="true" /></button>
            </div>)}
          </div>
          {entries.length > 0 && <p className="mt-3 text-xs text-gray-400">Overlapping ranges are allowed. Duplicate addresses or ranges are rejected when saved.</p>}
        </div>
        <div className="space-y-3 border-t border-gray-800 pt-4">
          <label className="flex items-center gap-2 text-sm font-medium text-gray-200">
            <input type="checkbox" checked={countryEnabled} onChange={event => setDraft({ ...draft, country_filter: { enabled: event.target.checked } })} />
            Enable source-country filtering
          </label>
          {countryEnabled && <>
            {draft.allowed_countries.length === 0 && <p role="status" className="text-sm text-amber-300">An empty country allowlist denies all traffic subject to the country filter.</p>}
            {live.geoip.state !== 'ready' && <p className="text-sm text-amber-300">Country-filtered traffic is denied until a current country database is available.</p>}
            <CountryPicker selected={draft.allowed_countries} onChange={allowed_countries => setDraft({ ...draft, allowed_countries })} />
          </>}
        </div>
      </section>
      <ControlDSettings live={live} draft={draft.control_d} onChange={control_d => setDraft({ ...draft, control_d })} />
      {outdated && <p role="alert" className="text-sm text-amber-300">The saved policy changed. Reload it before making another change.</p>}
      {save.error && <p role="alert" className="text-sm text-red-300">{getApiError(save.error)}</p>}
      <div className="flex flex-wrap items-center gap-3">
        <button className="btn-primary min-h-10" disabled={!dirty || outdated || missingSource || save.isPending}>
          {save.isPending ? 'Saving…' : 'Save access control'}
        </button>
        {(dirty || outdated) && <button type="button" className="btn-secondary min-h-10" onClick={reload} disabled={save.isPending}>Reload saved settings</button>}
      </div>
    </form>
    {modal}
  </>)
}

export default function AccessControl() {
  const { data, isPending, error } = useQuery({ queryKey: accessStatusKey, queryFn: getAccessStatus, refetchInterval: 15_000 })
  return (
    <div className="space-y-4">
      <h1 className="page-title">Access Control</h1>
      {error && <p role="alert" className="text-sm text-red-300">{getApiError(error)}</p>}
      {isPending && <p role="status" className="text-sm text-gray-400">Loading access control…</p>}
      {data && <>
        <AccessBanner mode={data.mode} />
        <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,3fr)_minmax(17rem,2fr)]">
          <PolicyEditor live={data} />
          <div className="space-y-4">
            <AccessHealth status={data} />
            <PreviewPolicy key={data.revision} />
          </div>
        </div>
      </>}
    </div>
  )
}
