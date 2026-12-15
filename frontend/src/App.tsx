import { BrowserRouter, Routes, Route, NavLink, Link, Navigate, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  LayoutDashboard, ListFilter, Rss, Globe, Upload, Search, Menu, X, LogOut, Shield,
} from 'lucide-react'
import { lazy, Suspense, useState, useEffect, useRef } from 'react'
import Dashboard from './pages/Dashboard'
import Login from './pages/Login'
import AccessControl from './pages/AccessControl'
import { ToastProvider } from './components/Toast'
import { clearAuth, loadAuth, saveAuth, type AuthState } from './auth'

const Exits = lazy(() => import('./pages/Exits'))
const Rules = lazy(() => import('./pages/Rules'))
const Subscriptions = lazy(() => import('./pages/Subscriptions'))
const Publish = lazy(() => import('./pages/Publish'))

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 10_000, retry: 1 },
  },
})

const navItems = [
  { to: '/', label: 'Overview', icon: LayoutDashboard, end: true },
  { to: '/exits', label: 'VPN exits', icon: Globe },
  { to: '/rules', label: 'Rules', icon: ListFilter },
  { to: '/subscriptions', label: 'Subscriptions', icon: Rss },
  { to: '/publish', label: 'Publish', icon: Upload },
  { to: '/access-control', label: 'Access control', icon: Shield },
]

function Navigation({ onNavigate }: { onNavigate?: () => void }) {
  return <nav aria-label="Main navigation" className="gateway-nav">
    {['Workspace', 'Routing', 'Administration'].map((group, index) => (
      <div key={group}>
        <h2>{group}</h2>
        {navItems.filter(item => (item.end ? 0 : ['/publish', '/access-control'].includes(item.to) ? 2 : 1) === index)
          .map(({ to, label, icon: Icon, end }) =>
            <NavLink key={to} to={to} end={end} onClick={onNavigate}>
              <Icon size={18} aria-hidden="true" />{label}
            </NavLink>)}
      </div>
    ))}
  </nav>
}

function Workspace({ username, onLogout }: { username: string; onLogout: () => void }) {
  const { pathname } = useLocation()
  const pageName = navItems.find(item => item.to === pathname)?.label
  useEffect(() => {
    document.title = pageName ? pageName + ' · SNI Gateway' : 'SNI Gateway'
    return () => { document.title = 'SNI Gateway' }
  }, [pageName])
  const picker = useRef<HTMLDialogElement>(null)
  const [search, setSearch] = useState('')
  const results = navItems.filter(item => item.label.toLowerCase().includes(search.trim().toLowerCase()))
  useEffect(() => {
    const jump = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== 'k') return
      if (document.querySelector('dialog[open], [role="dialog"]')) return
      event.preventDefault()
      picker.current?.showModal()
    }
    document.addEventListener('keydown', jump)
    return () => document.removeEventListener('keydown', jump)
  }, [])
  const previousPath = useRef(pathname)
  const drawer = useRef<HTMLDialogElement>(null)
  const main = useRef<HTMLElement>(null)
  const [mobileOpen, setMobileOpen] = useState(false)

  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 1050px)')
    const closeOnDesktop = () => { if (desktop.matches) drawer.current?.close() }
    desktop.addEventListener('change', closeOnDesktop)
    return () => desktop.removeEventListener('change', closeOnDesktop)
  }, [])

  useEffect(() => {
    if (previousPath.current === pathname) return
    previousPath.current = pathname
    drawer.current?.close()
    main.current?.scrollTo({ top: 0 })
    main.current?.focus({ preventScroll: true })
  }, [pathname])

  const closeNavigation = () => drawer.current?.close()

  return (
    <div className="workspace">
      <a className="skip" href="#main-content" onClick={event => {
        event.preventDefault()
        main.current?.focus()
      }}>Skip to content</a>
      <header className="mast">
        <div className="rail">
          <button type="button" className="mobile-menu btn-ghost" aria-label="Open navigation"
            aria-expanded={mobileOpen} aria-controls="mobile-navigation" onClick={event => {
              event.currentTarget.focus()
              drawer.current?.showModal()
              setMobileOpen(true)
            }}><Menu size={21} /></button>
          <Link className="brand" to="/"><img src="/favicon.svg" alt="" />SNI Gateway</Link>
          <button type="button" className="jump" onClick={() => picker.current?.showModal()} aria-label="Find page">
            <Search size={16} /><span>Find page</span><kbd>⌘ / Ctrl K</kbd>
          </button>
          <Navigation />
          <div className="account">
            <b aria-hidden="true">{username.slice(0, 1).toUpperCase()}</b>
            <span title={username}>{username}</span>
            <button type="button" aria-label="Sign out" title="Sign out" className="btn-ghost" onClick={onLogout}>
              <LogOut size={17} />
            </button>
          </div>
        </div>
      </header>
      <dialog className="picker" onKeyDown={event => {
        if (!['ArrowDown', 'ArrowUp'].includes(event.key) || event.nativeEvent.isComposing) return
        const links = Array.from(event.currentTarget.querySelectorAll('a'))
        if (!links.length) return
        event.preventDefault()
        const index = links.findIndex(link => link === document.activeElement)
        if (index === 0 && event.key === 'ArrowUp') event.currentTarget.querySelector('input')?.focus()
        else links[index < 0 ? (event.key === 'ArrowDown' ? 0 : links.length - 1)
          : (index + (event.key === 'ArrowDown' ? 1 : -1) + links.length) % links.length].focus()
      }} ref={picker} aria-label="Find page" onClose={() => setSearch('')}>
        <div className="flex items-center gap-3 border-b p-4">
          <Search size={18} />
          <input autoFocus className="min-w-0 flex-1" aria-label="Search pages" placeholder="Find a page…"
            value={search} onChange={event => setSearch(event.target.value)}
            onKeyDown={event => {
              if (event.key === 'Enter' && !event.nativeEvent.isComposing) picker.current?.querySelector('a')?.click()
            }} />
          <button aria-label="Close search" className="btn-ghost" onClick={() => picker.current?.close()}><X size={18} /></button>
        </div>
        {results.map(({ to, label, icon: Icon }) =>
          <Link key={to} to={to} onClick={() => picker.current?.close()}><Icon size={17} />{label}</Link>)}
        {!results.length && <p className="p-4">No matching pages</p>}
      </dialog>
      <dialog ref={drawer} id="mobile-navigation" aria-label="Navigation"
        onClose={() => setMobileOpen(false)}
        onClick={event => { if (event.target === event.currentTarget) closeNavigation() }}>
        <div>
          <div className="drawer-head">
            <span className="brand"><img src="/favicon.svg" alt="" />SNI Gateway</span>
            <button className="btn-ghost" aria-label="Close navigation" onClick={closeNavigation}><X size={19} /></button>
          </div>
          <Navigation onNavigate={closeNavigation} />
          <p className="drawer-user">Signed in as {username}</p>
        </div>
      </dialog>
      <main id="main-content" ref={main} tabIndex={-1}>
        <div className="rail content">
          <Suspense fallback={<p role="status">Loading {pageName ?? 'page'}…</p>}>
            <Routes>
              <Route path="/" element={<Dashboard />} />
              <Route path="/exits" element={<Exits />} />
              <Route path="/rules" element={<Rules />} />
              <Route path="/subscriptions" element={<Subscriptions />} />
              <Route path="/publish" element={<Publish />} />
              <Route path="/access-control" element={<AccessControl />} />
              <Route path="*" element={<Navigate replace to="/" />} />
            </Routes>
          </Suspense>
        </div>
      </main>
    </div>
  )
}

export default function App() {
  const [auth, setAuth] = useState<AuthState | null>(loadAuth)

  // Listen for 401 events from the API client
  useEffect(() => {
    const handler = () => {
      setAuth(null)
      queryClient.clear()
    }
    window.addEventListener('sni:logout', handler)
    return () => window.removeEventListener('sni:logout', handler)
  }, [])

  const handleLogin = (token: string, username: string, expiresAt?: number) => {
    setAuth(saveAuth(token, username, expiresAt))
    queryClient.clear()
  }

  const handleLogout = () => {
    clearAuth()
    setAuth(null)
    queryClient.clear()
  }

  if (!auth) {
    return (
      <ToastProvider>
        <Login onLogin={handleLogin} />
      </ToastProvider>
    )
  }

  return (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <BrowserRouter>
          <Workspace username={auth.username} onLogout={handleLogout} />
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  )
}
