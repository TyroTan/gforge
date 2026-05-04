import { Suspense, useState } from 'react'
import { registry } from './registry'
import { filterByRoles, PRODUCTS, type ProductDef } from './products'

interface ShellProps {
  roles: string[]
}

export function Shell({ roles }: ShellProps) {
  const [activeId, setActiveId] = useState<string | null>(null)
  const available = filterByRoles(PRODUCTS, roles)

  if (activeId) {
    const Product = registry[activeId]
    if (!Product) {
      return (
        <div className="shell-error">
          Unknown product: {activeId}
          <button onClick={() => setActiveId(null)}>← Back</button>
        </div>
      )
    }
    return (
      <Suspense fallback={<LoadingScreen name={activeId} />}>
        <div className="product-frame">
          <button className="shell-back" onClick={() => setActiveId(null)}>
            ← Products
          </button>
          <Product />
        </div>
      </Suspense>
    )
  }

  return (
    <div className="shell-picker">
      <header className="shell-header">
        <h1>Platform</h1>
        <span className="shell-role-badge">{roles.includes('admin') ? 'admin' : roles.join(', ')}</span>
      </header>
      <div className="product-grid">
        {available.map(p => (
          <ProductCard key={p.id} product={p} onLaunch={() => setActiveId(p.id)} />
        ))}
      </div>
    </div>
  )
}

function ProductCard({ product, onLaunch }: { product: ProductDef; onLaunch: () => void }) {
  return (
    <div className="product-card" onClick={onLaunch}>
      <h2>{product.name}</h2>
      <p>{product.description}</p>
      <button className="launch-btn">Launch →</button>
    </div>
  )
}

function LoadingScreen({ name }: { name: string }) {
  return (
    <div className="shell-loading">
      <div className="spinner" />
      <p>Loading {name}…</p>
    </div>
  )
}
