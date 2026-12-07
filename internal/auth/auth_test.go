package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexferl/zerohttp/zhtest"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
)

func TestJWTWithJWKS(t *testing.T) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	zhtest.AssertNoError(t, err)

	key, err := jwk.Import(privateKey)
	zhtest.AssertNoError(t, err)
	zhtest.AssertNoError(t, key.Set(jwk.KeyIDKey, "test-key"))
	zhtest.AssertNoError(t, key.Set(jwk.AlgorithmKey, jwa.ES256()))

	publicKey, err := jwk.PublicKeyOf(key)
	zhtest.AssertNoError(t, err)

	keySet := jwk.NewSet()
	zhtest.AssertNoError(t, keySet.AddKey(publicKey))
	data, err := json.Marshal(keySet)
	zhtest.AssertNoError(t, err)

	path := filepath.Join(t.TempDir(), "jwks.json")
	zhtest.AssertNoError(t, os.WriteFile(path, data, 0o600))

	middleware, err := New(config.AuthConfig{
		Type: "jwt",
		JWT:  config.JWTConfig{JWKSFile: path, RequiredClaims: []string{"sub"}},
	})
	zhtest.AssertNoError(t, err)

	var gotUser, gotScopes, gotAuthType string
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get("X-User-ID")
		gotScopes = r.Header.Get("X-Scopes")
		gotAuthType = r.Header.Get("X-Auth-Type")
		w.WriteHeader(http.StatusOK)
	}))

	token, err := jwt.NewBuilder().
		Subject("user-1").
		Claim("scope", "read write").
		Expiration(time.Now().Add(time.Minute)).
		Build()
	zhtest.AssertNoError(t, err)
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.ES256(), key))
	zhtest.AssertNoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+string(signed))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	zhtest.AssertEqual(t, "user-1", gotUser)
	zhtest.AssertEqual(t, "read write", gotScopes)
	zhtest.AssertEqual(t, "jwt", gotAuthType)
}

func TestJWTRejectsMissingToken(t *testing.T) {
	middleware, err := New(config.AuthConfig{
		Type: "jwt",
		JWT:  config.JWTConfig{Secret: "test-secret-at-least-32-bytes-long"},
	})
	zhtest.AssertNoError(t, err)

	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	zhtest.AssertEqual(t, http.StatusUnauthorized, rec.Code)
}

func TestAPIKey(t *testing.T) {
	middleware, err := New(config.AuthConfig{
		Type:   "api_key",
		APIKey: config.APIKeyConfig{Header: "X-API-Key", Keys: []string{"one", "two"}},
	})
	zhtest.AssertNoError(t, err)

	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, key := range []string{"one", "two"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-API-Key", key)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		zhtest.AssertEqual(t, http.StatusOK, rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "wrong")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	zhtest.AssertEqual(t, http.StatusUnauthorized, rec.Code)
}
