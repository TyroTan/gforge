import { useState, useEffect } from 'react'
import { Shell } from './Shell'

interface Claims {
  sub: string
  preferred_username: string
  roles: string[]
}

type AuthState =
  | { status: 'loading' }
  | { status: 'authenticated'; claims: Claims }
  | { status: 'unauthenticated' }

export function ShellApp() {
  const [auth, setAuth] = useState<AuthState>({ status: 'loading' })

  useEffect(() => {
    fetch('/api/auth/me')
      .then(r => {
        if (r.ok) return r.json() as Promise<Claims>
        throw new Error('unauthenticated')
      })
      .then(claims => setAuth({ status: 'authenticated', claims }))
      .catch(() => setAuth({ status: 'unauthenticated' }))
  }, [])

  if (auth.status === 'loading') {
    return <div className="shell-loading"><div className="spinner" /><p>Loading…</p></div>
  }

  if (auth.status === 'unauthenticated') {
    return <LoginPrompt />
  }

  return <Shell roles={auth.claims.roles} />
}

function LoginPrompt() {
  const [email, setEmail] = useState('')
  const [sent, setSent] = useState(false)
  const [err, setErr] = useState('')

  const requestLink = async () => {
    setErr('')
    const r = await fetch('/api/auth/magic-link', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email }),
    })
    if (r.ok) {
      setSent(true)
    } else {
      const body = await r.json().catch(() => ({ error: 'request failed' }))
      setErr((body as { error?: string; hint?: string }).hint ?? (body as { error?: string }).error ?? 'request failed')
    }
  }

  if (sent) {
    return (
      <div className="shell-login">
        <h2>Check your inbox</h2>
        <p>A magic link has been sent to <strong>{email}</strong>.</p>
      </div>
    )
  }

  return (
    <div className="shell-login">
      <h1>Platform</h1>
      <p>Enter your email to receive a sign-in link.</p>
      <div className="login-form">
        <input
          type="email"
          value={email}
          onChange={e => setEmail(e.target.value)}
          placeholder="you@example.com"
          onKeyDown={e => e.key === 'Enter' && requestLink()}
        />
        <button onClick={requestLink}>Send link</button>
      </div>
      {err && <p className="login-error">{err}</p>}
    </div>
  )
}
