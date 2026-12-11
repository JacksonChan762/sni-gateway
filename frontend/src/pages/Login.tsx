import { useState, type FormEvent } from 'react'
import { AlertCircle, Eye, EyeOff } from 'lucide-react'
import { getApiError, loginUser } from '../api/client'

interface LoginProps {
  onLogin: (token: string, username: string, expiresAt?: number) => void
}

export default function Login({ onLogin }: LoginProps) {
  const [form, setForm] = useState({ username: '', password: '' })
  const [showPassword, setShowPassword] = useState(false)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (loading) return

    const username = form.username.trim()
    const password = form.password
    if (!username || !password) {
      setError('Username and password are required')
      return
    }

    setError('')
    setLoading(true)
    try {
      const res = await loginUser(username, password)
      onLogin(res.token, res.username, res.expires_at)
    } catch (err) {
      setError(getApiError(err) || 'Login failed. Please try again.')
    } finally {
      setLoading(false)
    }
  }

  return (
    <main className="signin">
      <section aria-labelledby="login-heading">
        <div className="signin-art" aria-hidden="true">
          <svg viewBox="0 0 360 420" fill="none">
            <defs>
              <pattern id="dots" width="18" height="18" patternUnits="userSpaceOnUse">
                <circle cx="9" cy="9" r="1" fill="#a8ceff" opacity=".32" />
              </pattern>
            </defs>
            <rect width="360" height="420" fill="url(#dots)" />
            {[-2, -1, 0, 1, 2].map(n => (
              <g key={n} stroke={n % 2 ? '#79e8e2' : '#b8cbff'} strokeWidth="2">
                <path d={`M-4 ${210+n*12} H86 C168 ${210+n*12}, 180 ${210+n*73}, 256 ${210+n*73} H364`} />
                <circle cx={286-Math.abs(n)*12} cy={210+n*73} r="5" fill="#182e67" />
              </g>
            ))}
            <rect x="143" y="173" width="74" height="74" rx="20" fill="#162754" stroke="#99beff" />
            <image href="/favicon.svg" x="154" y="184" width="52" height="52" />
          </svg>
        </div>
        <div className="signin-body">
          <header className="mb-7">
            <div className="brand"><img src="/favicon.svg" alt="" />SNI Gateway</div>
            <h1 id="login-heading" className="page-title">Sign in</h1>
            <p className="page-subtitle">Manage routing and access for this gateway.</p>
          </header>
          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label htmlFor="username" className="mb-2 block text-sm font-medium text-gray-200">Username</label>
              <input
                id="username" name="username" autoCapitalize="none" spellCheck={false}
                className="input min-h-12 text-base"
                type="text"
                autoComplete="username"
                placeholder="admin"
                value={form.username}
                onChange={e => {
                  setForm(f => ({ ...f, username: e.target.value }))
                  setError('')
                }}
                required
                disabled={loading}
              />
            </div>

            <div>
              <label htmlFor="password" className="mb-2 block text-sm font-medium text-gray-200">Password</label>
              <div className="relative">
                <input
                  id="password" name="password"
                  className="input min-h-12 pr-12 text-base"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="current-password"
                  value={form.password}
                  onChange={e => {
                    setForm(f => ({ ...f, password: e.target.value }))
                    setError('')
                  }}
                  required
                  disabled={loading}
                />
                <button
                  type="button"
                  className="absolute inset-y-0 right-0 grid min-w-12 place-items-center rounded-xl text-gray-400 hover:text-white focus-visible:outline focus-visible:outline-indigo-400"
                  onClick={() => setShowPassword(v => !v)}
                  disabled={loading}
                  aria-label={showPassword ? 'Hide password' : 'Show password'}
                  aria-controls="password"
                  title={showPassword ? 'Hide password' : 'Show password'}
                >
                  {showPassword ? <EyeOff size={16} /> : <Eye size={16} />}
                </button>
              </div>
            </div>

            {error && (
              <div role="alert" className="flex items-center gap-2 text-red-300 text-sm bg-red-900/20 border border-red-800/50 px-3 py-2.5 rounded-lg">
                <AlertCircle size={16} className="flex-shrink-0" />
                {error}
              </div>
            )}

            <button
              type="submit"
              className="btn-primary w-full justify-center py-2.5 mt-2"
              disabled={loading}
            >
              {loading ? (
                <span className="flex items-center gap-2">
                  <svg className="motion-safe:animate-spin h-4 w-4" viewBox="0 0 24 24" fill="none">
                    <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                    <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                  </svg>
                  Signing in...
                </span>
              ) : (
                'Sign in'
              )}
            </button>
          </form>
        </div>
      </section>
    </main>
  )
}
