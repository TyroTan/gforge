// Package core contains platform-level infrastructure shared across all products.
// Never add product-specific logic here.
package core

// Claims is a Keycloak-compatible JWT claims set.
// Using Keycloak field names means product code works unchanged if the token issuer
// is later swapped to real Keycloak or Auth0 by changing only JWKS_URL.
type Claims struct {
	Sub               string   `json:"sub"`
	PreferredUsername string   `json:"preferred_username"`
	Roles             []string `json:"roles"`
}

// HasRole reports whether the claims include the given role.
func (c Claims) HasRole(role string) bool {
	for _, r := range c.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// DevClaims returns admin Claims when DUMMY_ROLE_MODE=developer.
// All product roles are granted so the shell shows every product.
func DevClaims() Claims {
	return Claims{
		Sub:               "developer",
		PreferredUsername: "developer",
		Roles:             []string{"admin", "axon", "ceo_for_tech", "ceo_for_non_tech"},
	}
}
