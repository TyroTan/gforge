import { lazy, type ComponentType } from 'react'

type ProductModule = { default: ComponentType }

// URLs resolved at runtime by Go's /assets/products/:name handler.
// The `as never` cast prevents TypeScript from trying to resolve the URL as a
// file-system module path — these are runtime-only, not statically bundled.
// /* @vite-ignore */ tells Vite's bundler not to attempt static analysis of the import.
const productLazy = (url: string) =>
  lazy(() => import(/* @vite-ignore */ url as never) as Promise<ProductModule>)

export const registry: Record<string, ReturnType<typeof productLazy>> = {
  axon:             productLazy('/assets/products/axon.js'),
  ceo_for_tech:     productLazy('/assets/products/ceo_for_tech.js'),
  ceo_for_non_tech: productLazy('/assets/products/ceo_for_non_tech.js'),
  axon_v3: productLazy('/assets/products/axon_v3.js'),
}
