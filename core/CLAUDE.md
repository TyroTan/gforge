# core/ — Platform Infrastructure

Shared Go infrastructure for all products. Rules:
- **Never add product-specific logic here.**
- `auth.go` — Claims struct, dev mode bypass, JWT helpers
- `frontend.go` — product asset handler (/assets/products/:name)
- Any future shared platform concerns (metrics, tracing, feature flags) belong here.

If you find yourself adding a route, handler, or type that only one product needs → it belongs in that product's `server/` package, not here.
