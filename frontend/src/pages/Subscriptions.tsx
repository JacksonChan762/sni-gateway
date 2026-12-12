import FilterBar from '../components/FilterBar'
import { useLayoutEffect, useRef, useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  getSubscriptions, createSubscription, updateSubscription,
  deleteSubscription, syncSubscription, syncReview, getExits, getApiError,
} from '../api/client'
import { type Subscription } from '../api/client'
import {
  Plus, Trash2, RefreshCw, Pencil, X, Rss,
  CheckCircle, XCircle, Clock, ExternalLink,
} from 'lucide-react'
import { useToast } from '../components/Toast'
import { useConfirm } from '../components/ConfirmModal'
import PublishStatusNotice from '../components/PublishStatusNotice'

export default function Subscriptions() {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm, modal: confirmModal } = useConfirm()
  const { data: subs = [], isLoading, error, refetch } = useQuery({ queryKey: ['subscriptions'], queryFn: getSubscriptions, refetchInterval: 15_000 })
  const { data: exits = [] } = useQuery({ queryKey: ['exits'], queryFn: getExits })
  const [showForm, setShowForm] = useState(false)
  const [editSub, setEditSub] = useState<Subscription | null>(null)
  const [syncing, setSyncing] = useState<number[]>([])
  const [search, setSearch] = useState('')
  const [state, setState] = useState('all')
  const visible = subs.slice().sort((a, b) =>
    Number(b.last_sync_status === 'failed') - Number(a.last_sync_status === 'failed')
  ).filter(sub => {
    const text = [sub.name, sub.exit?.name, sub.url].join(' ').toLowerCase()
    return text.includes(search.trim().toLowerCase()) && (state === 'all' ||
      (state === 'failed' ? sub.last_sync_status === 'failed' : sub.enabled === (state === 'enabled')))
  })

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['subscriptions'] })
    void qc.invalidateQueries({ queryKey: ['publish-status'] })
    void qc.invalidateQueries({ queryKey: ['publish-history'] })
    void qc.invalidateQueries({ queryKey: ['revisions'] })
    void qc.invalidateQueries({ queryKey: ['rules'] })
    void qc.invalidateQueries({ queryKey: ['stats'] })
  }

  const saved = (sub: Subscription) => {
    invalidate()
    setShowForm(false)
    setEditSub(null)
    if (sub.enabled && sub.last_sync_status === 'failed') {
      toast.error('Subscription saved. Sync failed. Review the error and use Sync to retry.')
    } else {
      toast.success('Subscription saved')
    }
  }

  const createMut = useMutation({
    mutationFn: createSubscription,
    onSuccess: saved,
    onError: err => { invalidate(); toast.error(getApiError(err)) },
  })
  const updateMut = useMutation({
    mutationFn: ({ id, data }: { id: number; data: any }) => updateSubscription(id, data),
    onSuccess: saved,
    onError: err => { invalidate(); toast.error(getApiError(err)) },
  })
  const deleteMut = useMutation({
    mutationFn: deleteSubscription,
    onSuccess: () => { invalidate(); toast.success('Subscription deleted') },
    onError: err => { invalidate(); toast.error(getApiError(err)) },
  })

  const handleSync = async (sub: Subscription) => {
    setSyncing(ids => [...ids, sub.id])
    try {
      try {
        await syncSubscription(sub.id)
      } catch (err) {
        const review = syncReview(err)
        if (!review) throw err
        const ok = await confirm({
          title: 'Review subscription change',
          message: `Replace ${review.before} rules with ${review.after} for "${sub.name}" and publish immediately? Only this exact list will be accepted. SHA-256 ${review.digest}`,
          confirmText: 'Replace and publish',
          dangerous: true,
        })
        if (!ok) return
        await syncSubscription(sub.id, review.digest)
      }
      toast.success(`"${sub.name}" synced successfully`)
    } catch (err) {
      toast.error(getApiError(err))
    } finally {
      invalidate()
      setSyncing(ids => ids.filter(id => id !== sub.id))
    }
  }

  const handleDelete = async (sub: Subscription) => {
    const ok = await confirm({
      title: 'Delete Subscription',
      message: `Delete "${sub.name}"? This will also remove ${sub.rule_count} associated rules.`,
      confirmText: 'Delete',
      dangerous: true,
    })
    if (ok) deleteMut.mutate(sub.id)
  }

  return (
    <div className="space-y-6">
      {confirmModal}

      <div className="page-header">
        <div>
          <h1 className="page-title">Subscriptions</h1>
          <p className="page-subtitle">Enabled lists sync and publish routing changes automatically.</p>
        </div>
        <button className="btn-primary" onClick={() => setShowForm(true)}>
          <Plus size={15} /> New Subscription
        </button>
      </div>

      <PublishStatusNotice />
      {(subs.length > 0 || search || state !== 'all') && (
        <div className="filter-strip sub-filters">
          <label><span className="label">Find subscriptions</span>
            <input className="input" type="search" placeholder="Name, exit or URL" value={search}
              onChange={event => setSearch(event.target.value)} />
          </label>
          <FilterBar label="Subscription status" value={state} onChange={setState} options={[
            { value: 'all', label: 'All', count: subs.length },
            { value: 'enabled', label: 'Enabled', count: subs.filter(sub => sub.enabled).length },
            { value: 'disabled', label: 'Disabled', count: subs.filter(sub => !sub.enabled).length },
            { value: 'failed', label: 'Last sync failed', count: subs.filter(sub => sub.last_sync_status === 'failed').length },
          ]} />
          <span className="help" role="status">{visible.length} of {subs.length} · Updates every 15s</span>
        </div>
      )}
      {error && <div role="alert" className="card border-red-200 text-red-700 text-sm">
        Could not refresh subscriptions: {getApiError(error)}
        <button className="btn-secondary ml-3" onClick={() => void refetch()}>Retry</button>
      </div>}
      {isLoading ? (
        <div className="card flex items-center justify-center py-16">
          <div className="text-slate-600 text-sm flex items-center gap-2">
            <svg className="animate-spin h-4 w-4" viewBox="0 0 24 24" fill="none">
              <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
              <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            Loading subscriptions...
          </div>
        </div>
      ) : error && subs.length === 0 ? null : subs.length === 0 ? (
        <div className="card">
          <div className="empty-state">
            <div className="w-14 h-14 rounded-2xl bg-slate-100 flex items-center justify-center mb-4">
              <Rss size={24} className="text-slate-500" />
            </div>
            <h3 className="text-slate-700 font-medium mb-1">No subscriptions</h3>
            <p className="text-slate-600 text-sm mb-4">Subscribe to remote rule lists for automatic updates</p>
            <button className="btn-primary" onClick={() => setShowForm(true)}>
              <Plus size={15} /> Add Subscription
            </button>
          </div>
        </div>
      ) : (
        <div className="space-y-3">
          {!visible.length && <div className="card text-center">No matching lists.
            <button className="btn-ghost" onClick={() => { setState('all'); setSearch('') }}>Clear filters</button>
          </div>}
          {visible.map(sub => (
            <SubCard
              key={sub.id}
              sub={sub}
              syncing={syncing.includes(sub.id)}
              busy={syncing.length > 0}
              onSync={() => handleSync(sub)}
              onEdit={() => setEditSub(sub)}
              onDelete={() => handleDelete(sub)}
            />
          ))}
        </div>
      )}

      {(showForm || editSub) && (
        <SubFormModal
          sub={editSub}
          exits={exits}
          onClose={() => { setShowForm(false); setEditSub(null) }}
          onSubmit={data => {
            if (editSub) updateMut.mutate({ id: editSub.id, data })
            else createMut.mutate(data)
          }}
          loading={createMut.isPending || updateMut.isPending}
          error={(createMut.error && getApiError(createMut.error)) || (updateMut.error && getApiError(updateMut.error)) || ''}
        />
      )}
    </div>
  )
}

function SubCard({
  sub, busy, syncing, onSync, onEdit, onDelete,
}: {
  sub: Subscription
  busy: boolean
  syncing: boolean
  onSync: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const syncIcon = sub.last_sync_status === 'success'
    ? <CheckCircle size={11} className="text-green-700" />
    : sub.last_sync_status === 'failed'
    ? <XCircle size={11} className="text-red-700" />
    : <Clock size={11} className="text-slate-600" />

  return (
    <div className="card source-row" data-failed={sub.last_sync_status === 'failed'}>
      <div className="source-body">
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 mb-1 flex-wrap">
            <span className="font-semibold text-slate-950">{sub.name}</span>
            <span className={sub.enabled ? 'badge-green' : 'badge-gray'}>
              {sub.enabled ? 'Enabled' : 'Disabled'}
            </span>
            {sub.exit && (
              <span className="badge-blue">→ {sub.exit.name}</span>
            )}
          </div>

          <div className="flex items-center gap-1.5 mb-2">
            <span className="text-xs font-mono text-slate-600 truncate max-w-md">{sub.url}</span>
            <a
              href={sub.url}
              target="_blank"
              rel="noopener noreferrer"
              className="text-slate-500 hover:text-slate-600 transition-colors flex-shrink-0"
              title="Open URL"
            >
              <ExternalLink size={11} />
            </a>
          </div>

          <div className="flex items-center gap-4 text-xs text-slate-600 flex-wrap">
            <span className="badge-gray">{sub.rule_count} rules</span>
            <span>{sub.enabled ? `Syncs every ${sub.interval_minutes} min` : 'Automatic sync paused'}</span>
            {sub.last_sync_at && (
              <span className="flex items-center gap-1">
                {syncIcon}
                Last sync {sub.last_sync_status} · {new Date(sub.last_sync_at).toLocaleString()}
              </span>
            )}
          </div>

          {sub.last_error && (
            <div role="alert" className="text-xs text-red-700 mt-2 bg-red-50 border border-red-200 px-2.5 py-1.5 rounded-lg whitespace-pre-wrap break-words">
              {sub.last_error}
            </div>
          )}
        </div>

        <div className="flex items-center gap-1 flex-shrink-0">
          <button
            className="btn-secondary text-xs"
            disabled={busy || !sub.enabled}
            onClick={onSync}
            title="Sync now" aria-label={`Sync ${sub.name}`}
          >
            <RefreshCw size={13} className={syncing ? 'animate-spin' : ''} />
            {syncing ? 'Syncing...' : 'Sync'}
          </button>
          <button className="btn-ghost p-1.5" onClick={onEdit} disabled={syncing} title="Edit" aria-label={`Edit ${sub.name}`}>
            <Pencil size={13} />
          </button>
          <button
            className="btn-ghost p-1.5 text-red-700 hover:text-red-700 hover:bg-red-50"
            onClick={onDelete} disabled={syncing} aria-label={`Delete ${sub.name}`}
            title="Delete"
          >
            <Trash2 size={13} />
          </button>
        </div>
      </div>
    </div>
  )
}

function SubFormModal({
  sub, exits, onClose, onSubmit, loading, error,
}: {
  sub: Subscription | null
  exits: any[]
  onClose: () => void
  onSubmit: (data: any) => void
  loading: boolean
  error?: string
}) {
  const [form, setForm] = useState({
    name: sub?.name ?? '',
    url: sub?.url ?? '',
    exit_id: sub?.exit_id ?? null,
    enabled: sub?.enabled ?? true,
    interval_minutes: sub?.interval_minutes ?? 360,
  })

  const dialog = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    const element = dialog.current
    const opener = document.activeElement
    element?.showModal()
    return () => {
      element?.close()
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
    }
  }, [])

  const set = (key: string, val: any) => setForm(f => ({ ...f, [key]: val }))

  return (
    <dialog ref={dialog} aria-labelledby="subscription-heading" onCancel={event => { event.preventDefault(); if (!loading) onClose() }}
      className="w-11/12 max-w-lg max-h-[90dvh] overflow-y-auto rounded-2xl border border-slate-200 bg-white p-0 text-slate-900 shadow-2xl backdrop:bg-black/70">
      <form onSubmit={event => { event.preventDefault(); if (!loading) onSubmit(form) }}>
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200">
          <h3 id="subscription-heading" className="font-semibold text-slate-950">{sub ? 'Edit Subscription' : 'New Subscription'}</h3>
          <button type="button" aria-label="Close subscription editor" disabled={loading} className="btn-ghost min-w-10" onClick={onClose}><X size={16} /></button>
        </div>
        <div className="p-5 space-y-4">
          <div>
            <label className="label" htmlFor="subscriptions-name">Name *</label>
            <input id="subscriptions-name"
              className="input"
              required placeholder="AI Sites"
              value={form.name}
              onChange={e => set('name', e.target.value)}
            />
          </div>
          <div>
            <label className="label" htmlFor="subscriptions-subscription-url">Subscription URL *</label>
            <input id="subscriptions-subscription-url"
              className="input font-mono text-xs"
              required type="url" placeholder="https://example.com/rules.list"
              value={form.url}
              onChange={e => set('url', e.target.value)}
            />
            <p className="text-xs text-slate-500 mt-1">Must return a plain-text .list file</p>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label className="label" htmlFor="subscriptions-bind-to-exit">Bind to Exit</label>
              <select id="subscriptions-bind-to-exit"
                className="select"
                value={form.exit_id ?? ''}
                onChange={e => set('exit_id', e.target.value ? parseInt(e.target.value) : null)}
              >
                <option value="">— None —</option>
                {exits.map(exit => (
                  <option key={exit.id} value={exit.id}>{exit.name}</option>
                ))}
              </select>
            </div>
            <div>
              <label className="label" htmlFor="subscriptions-sync-interval-minutes">Sync Interval (minutes)</label>
              <input id="subscriptions-sync-interval-minutes"
                className="input"
                type="number"
                min={5}
                value={form.interval_minutes}
                onChange={e => set('interval_minutes', parseInt(e.target.value) || 360)}
              />
            </div>
          </div>
          <label className="flex items-center gap-2 cursor-pointer select-none">
            <input type="checkbox" checked={form.enabled} onChange={event => set('enabled', event.target.checked)}
              className="h-5 w-5 accent-indigo-500" />
            <span className="text-sm text-slate-700">Enabled</span>
          </label>
          {error && (
            <div role="alert" className="text-red-700 text-sm bg-red-50 border border-red-200 px-3 py-2.5 rounded-xl">
              {error}
            </div>
          )}
        </div>
        <div className="flex justify-end gap-2 px-5 py-4 border-t border-slate-200">
          <button type="button" disabled={loading} className="btn-secondary" onClick={onClose}>Cancel</button>
          <button
            className="btn-primary"
            disabled={loading || !form.name || !form.url}
            type="submit"
          >
            {loading ? 'Saving...' : sub ? 'Update' : 'Create Subscription'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
