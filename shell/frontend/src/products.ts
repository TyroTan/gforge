export interface ProductDef {
  id: string
  name: string
  description: string
  roles: string[]  // any of these roles grants access; 'admin' always grants all
}

export const PRODUCTS: ProductDef[] = [
  {
    id: 'axon',
    name: 'Axon',
    description: 'Adaptive learning system — ML, RAG, LLM systems',
    roles: ['admin', 'axon'],
  },
  {
    id: 'ceo_for_tech',
    name: 'CEO for Tech',
    description: 'Executive learning — technical lens',
    roles: ['admin', 'ceo_for_tech'],
  },
  {
    id: 'ceo_for_non_tech',
    name: 'CEO for Non-Tech',
    description: 'Executive learning — non-technical vocabulary',
    roles: ['admin', 'ceo_for_non_tech'],
  },
  {
    id: 'axon_v3',
    name: 'Axon V3',
    description: 'Axon — experimental branch',
    roles: ['admin', 'axon_v3'],
  },
]

export function filterByRoles(products: ProductDef[], roles: string[]): ProductDef[] {
  if (roles.includes('admin')) return products
  return products.filter(p => p.roles.some(r => roles.includes(r)))
}
