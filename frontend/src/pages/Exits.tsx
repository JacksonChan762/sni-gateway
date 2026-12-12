import { useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { Globe, Plus, Search, Square, Terminal, X } from 'lucide-react'
import { getExits, getApiError, type Exit } from '../api/client'
import PublishStatusNotice from '../components/PublishStatusNotice'
import ExitCard from './exits/ExitCard'
import ExitDialog from './exits/ExitDialog'
import ExitFormModal from './exits/ExitFormModal'
import { useExitActions } from './exits/useExitActions'

const exitStatusFilters = [
  { value: 'all', label: 'All statuses' },
  { value: 'running', label: 'Running' },
  { value: 'unhealthy', label: 'Unhealthy' },
  { value: 'stopped', label: 'Stopped' },
  { value: 'disabled', label: 'Disabled' },
]

function matchesExitStatus(exit: Exit, status: string) {
  if (status === 'all') return true
  if (status === 'disabled') return !exit.enabled
  if (status === 'stopped') return exit.status === 'stopped' || exit.status === 'not_found'
  return exit.status === status
}

export default function Exits() {
  const [searchParams, setSearchParams] = useSearchParams()
  const searchInput = useRef<HTMLInputElement>(null)
  const { data: cachedExits, isLoading, error, refetch } = useQuery({
    queryKey: ['exits'],
    queryFn: getExits,
    refetchInterval: 15_000,
  })
  const exits = cachedExits ?? []
  const search = searchParams.get('q') ?? ''
  const status = exitStatusFilters.find(option => option.value === searchParams.get('status'))?.value ?? 'all'
  const filtersActive = search !== '' || status !== 'all'
  const searchTerms = search.toLowerCase().split(/\s+/).filter(Boolean)
  const visibleExits = exits.filter(exit => {
    if (!matchesExitStatus(exit, status)) return false
    const fields = [exit.name, exit.provider, exit.country, exit.city, exit.protocol, exit.public_ip, exit.endpoint_ip]
    const searchable = fields.join(' ').toLowerCase()
    return searchTerms.every(term => searchable.includes(term))
  })
  const {
    confirmModal, showForm, setShowForm, editExit, setEditExit, logModal, setLogModal,
    stopFailures, handleStopAll, handleLogs, handleCheckStatus, handleDelete,
    createMut, updateMut, startMut, stopMut, restartMut, stopAllMut, copyMut,
    pendingOperations, runtimeBusy,
  } = useExitActions(exits)

  const updateFilter = (key: 'q' | 'status', value: string) => {
    const next = new URLSearchParams(searchParams)
    if (value === '' || (key === 'status' && value === 'all')) next.delete(key)
    else next.set(key, value)
    setSearchParams(next, { replace: key === 'q' })
  }

  const clearFilters = () => {
    const next = new URLSearchParams(searchParams)
    next.delete('q')
    next.delete('status')
    setSearchParams(next)
    searchInput.current?.focus()
  }

  return (
    <div className="space-y-6">
      {confirmModal}

      <div className="page-header">
        <div>
          <h1 className="page-title">VPN exits</h1>
          <p className="page-subtitle">Status refreshes every 15 seconds. Use Check status for a live check.</p>
        </div>
        <div className="flex gap-2">
          <button className="btn-secondary" disabled={runtimeBusy || exits.length === 0} onClick={handleStopAll}>
            <Square size={15} /> {stopAllMut.isPending ? 'Stopping…' : 'Stop All'}
          </button>
          <button className="btn-primary" disabled={runtimeBusy} onClick={() => setShowForm(true)}>
            <Plus size={15} /> New Exit
          </button>
        </div>
      </div>

      <PublishStatusNotice />
      {error && <div role="alert" className="card border-red-200 text-red-700 text-sm">
        Could not {cachedExits ? 'refresh' : 'load'} exits. {getApiError(error)}
        <button className="btn-secondary ml-3" onClick={() => void refetch()}>Retry</button>
        {cachedExits && <p className="mt-2">Showing the last received list.</p>}
      </div>}
      {stopFailures.length > 0 && <div className="card border-red-200" role="alert">
        <p className="text-red-700 mb-2">Some exits could not be stopped. Retry Stop All after checking these errors:</p>
        {stopFailures.map(message => <p key={message} className="text-sm text-red-700">{message}</p>)}
      </div>}
      {cachedExits && (exits.length > 0 || filtersActive) && (
        <div className="exit-filters filter-strip">
          <div>
            <label className="label" htmlFor="exit-search">Search exits</label>
            <div className="relative">
              <Search size={15} aria-hidden="true" className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-slate-600" />
              <input ref={searchInput} id="exit-search" type="search" className="input pl-9"
                value={search} placeholder="Name, location, or IP"
                onChange={event => updateFilter('q', event.target.value)} />
            </div>
          </div>
          <div>
            <label className="label" htmlFor="exit-status-filter">Status</label>
            <select id="exit-status-filter" className="select" value={status} onChange={event => updateFilter('status', event.target.value)}>
              {exitStatusFilters.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
            </select>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 sm:col-span-2">
            <p role="status" className="text-xs text-slate-600">
              {filtersActive ? `Showing ${visibleExits.length} of ${exits.length} exits` : `${exits.length} ${exits.length === 1 ? 'exit' : 'exits'}`}
            </p>
            {filtersActive && <button className="btn-ghost text-xs" onClick={clearFilters}><X size={12} /> Clear filters</button>}
          </div>
        </div>
      )}
      {isLoading ? (
        <div className="card flex items-center justify-center py-16">
          <div className="text-slate-600 text-sm flex items-center gap-2">
            <svg className="animate-spin h-4 w-4" viewBox="0 0 24 24" fill="none">
              <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
              <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            Loading exits...
          </div>
        </div>
      ) : error && !cachedExits ? null : exits.length === 0 ? (
        <div className="card">
          <div className="empty-state">
            <div className="w-14 h-14 rounded-2xl bg-slate-100 flex items-center justify-center mb-4">
              <Globe size={24} className="text-slate-500" />
            </div>
            <h3 className="text-slate-700 font-medium mb-1">No exits configured</h3>
            <p className="text-slate-600 text-sm mb-4">Add a VPN exit to start routing traffic</p>
            <button className="btn-primary" onClick={() => setShowForm(true)}>
              <Plus size={15} /> Add First Exit
            </button>
          </div>
        </div>
      ) : visibleExits.length === 0 ? (
        <div className="card text-center py-10">
          <Search size={24} aria-hidden="true" className="mx-auto mb-3 text-slate-600" />
          <h2 className="text-sm font-medium text-slate-800">No matching exits</h2>
          <p className="mt-1 text-sm text-slate-600">Try a different search or status.</p>
          <button className="btn-secondary mt-4" onClick={clearFilters}>Show all exits</button>
        </div>
      ) : (
        <div className="exit-rows">
          {visibleExits.map(exit => (
            <ExitCard
              key={exit.id}
              exit={exit}
              onStart={() => startMut.mutate(exit.id)}
              onStop={() => stopMut.mutate(exit.id)}
              busy={runtimeBusy}
              onRestart={() => restartMut.mutate(exit.id)}
              onEdit={() => setEditExit(exit)}
              onCopy={() => copyMut.mutate(exit)}
              onDelete={() => handleDelete(exit)}
              onLogs={() => handleLogs(exit)}
              onCheck={() => void handleCheckStatus(exit)}
              operation={pendingOperations.find(([, exitId]) => exitId === exit.id)?.[0]}
            />
          ))}
        </div>
      )}

      {(showForm || editExit) && (
        <ExitFormModal
          exit={editExit}
          onClose={() => { setShowForm(false); setEditExit(null) }}
          onSubmit={data => {
            if (editExit) updateMut.mutate({ id: editExit.id, data })
            else createMut.mutate(data)
          }}
          loading={createMut.isPending || updateMut.isPending}
          error={(createMut.error && getApiError(createMut.error)) || (updateMut.error && getApiError(updateMut.error)) || ''}
        />
      )}

      {/* Logs Modal */}
      {logModal && (
        <ExitDialog titleId="log-title" onClose={() => setLogModal(null)} wide>
          <div className="flex flex-col max-h-[80vh]">
            <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200 flex-shrink-0">
              <div className="flex items-center gap-2">
                <Terminal size={16} className="text-green-700" />
                <h3 id="log-title" className="font-semibold text-slate-950">Logs — {logModal.exit.name}</h3>
              </div>
              <button className="btn-ghost p-1" aria-label="Close logs" onClick={() => setLogModal(null)}>
                <X size={16} />
              </button>
            </div>
            <pre className="p-5 text-xs font-mono text-green-700 bg-black/60 overflow-auto flex-1 whitespace-pre-wrap break-all leading-relaxed">
              {logModal.logs || '(no logs available)'}
            </pre>
          </div>
        </ExitDialog>
      )}
    </div>
  )
}
