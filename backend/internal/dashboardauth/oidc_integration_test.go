package dashboardauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/pkg/config"
)

// Exercise the real discovery, JWKS and signature verifier, rather than only
// mocked identities. All keys, tokens and issuer addresses are ephemeral.
func TestOIDCVerificationBoundary(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture", "alg": "RS256", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	authorizer, err := New(context.Background(), config.DashboardAuthConfig{IssuerURL: issuer, Audience: "fixture-audience", RoleClaim: "roles", RequiredRole: "viewer", OperatorRole: "operator", DiscoveryTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name              string
		claims            map[string]any
		algorithm         string
		corrupt, operator bool
		want              error
	}{
		{name: "viewer"}, {name: "operator inherits viewer", claims: map[string]any{"roles": []string{"operator"}}},
		{name: "operator mutation", operator: true, claims: map[string]any{"roles": []string{"operator"}}},
		{name: "viewer cannot mutate", operator: true, want: ErrForbidden},
		{name: "wrong audience", claims: map[string]any{"aud": "other"}, want: ErrUnauthenticated},
		{name: "wrong issuer", claims: map[string]any{"iss": "https://untrusted.example.test"}, want: ErrUnauthenticated},
		{name: "expired", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, want: ErrUnauthenticated},
		{name: "missing subject", claims: map[string]any{"sub": ""}, want: ErrUnauthenticated},
		{name: "missing role", claims: map[string]any{"roles": []string{}}, want: ErrForbidden},
		{name: "unrecognized role", claims: map[string]any{"roles": []string{"administrator"}}, want: ErrForbidden},
		{name: "malformed role claim", claims: map[string]any{"roles": map[string]string{"role": "operator"}}, want: ErrForbidden},
		{name: "signature tampering", corrupt: true, want: ErrUnauthenticated},
		{name: "unsigned algorithm", algorithm: "none", want: ErrUnauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := map[string]any{"iss": issuer, "aud": "fixture-audience", "sub": "synthetic-subject", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "roles": []string{"viewer"}}
			for k, v := range tc.claims {
				claims[k] = v
			}
			algorithm := tc.algorithm
			if algorithm == "" {
				algorithm = "RS256"
			}
			header, _ := json.Marshal(map[string]string{"alg": algorithm, "kid": "fixture"})
			payload, _ := json.Marshal(claims)
			raw := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
			digest := sha256.Sum256([]byte(raw))
			signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
			if err != nil {
				t.Fatal(err)
			}
			if tc.corrupt {
				signature[0] ^= 1
			}
			token := raw + "." + base64.RawURLEncoding.EncodeToString(signature)
			req := httptest.NewRequest(http.MethodGet, "http://management.example.test/dashboard", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.operator {
				err = authorizer.AuthorizeOperator(t.Context(), req)
			} else {
				err = authorizer.Authorize(t.Context(), req)
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("authorization error = %v; want %v", err, tc.want)
			}
		})
	}
}
