package auth

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An MFA-pending session holds a genuine, correctly signed token whose only
// difference from a signed-in one is `sts`. VerifyToken must not admit it.

const omitSts = "\x00omit"

func verifyWithSts(t *testing.T, sts string) (*SessionClaims, error) {
	t.Helper()
	ClearJWKSCache()
	t.Cleanup(ClearJWKSCache)

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "parity", "auth-token-vectors.json"))
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var file struct {
		JWKSProduction jwksResponse `json:"jwks_production"`
		Keys           struct {
			Production struct {
				Private struct {
					Kid string `json:"kid"`
					D   string `json:"d"`
				} `json:"private"`
			} `json:"production"`
		} `json:"keys"`
		Vectors []struct {
			Name           string                 `json:"name"`
			Options        VectorOptions          `json:"options"`
			ExpectedClaims map[string]interface{} `json:"expected_claims"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}

	var claims map[string]interface{}
	var opts VectorOptions
	for _, v := range file.Vectors {
		if v.Name == "valid_production_token" {
			claims, opts = v.ExpectedClaims, v.Options
		}
	}
	if claims == nil {
		t.Fatal("valid_production_token vector missing")
	}
	if sts == omitSts {
		delete(claims, "sts")
	} else {
		claims["sts"] = sts
	}

	seed, err := base64.RawURLEncoding.DecodeString(file.Keys.Production.Private.D)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	enc := func(v interface{}) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signingInput := enc(map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": file.Keys.Production.Private.Kid}) + "." + enc(claims)
	token := signingInput + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(signingInput)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(file.JWKSProduction)
	}))
	t.Cleanup(server.Close)

	now := time.Unix(opts.Now, 0)
	return VerifyToken(token, VerifyOptions{
		ProjectID:   opts.ProjectID,
		JWKSURL:     server.URL,
		Environment: "production",
		Now:         &now,
	})
}

func expectSessionNotActive(t *testing.T, err error) {
	t.Helper()
	authErr, ok := err.(*AuthError)
	if !ok || authErr.Code != "session_not_active" {
		t.Fatalf("expected session_not_active, got %v", err)
	}
}

func TestMFAPendingSessionIsRefused(t *testing.T) {
	_, err := verifyWithSts(t, "pending")
	expectSessionNotActive(t, err)
}

func TestActiveSessionIsAccepted(t *testing.T) {
	claims, err := verifyWithSts(t, "active")
	if err != nil {
		t.Fatalf("expected active session to verify, got %v", err)
	}
	if claims.Sts != "active" {
		t.Fatalf("sts = %q", claims.Sts)
	}
}

// Every BillDog session token carries sts, so its absence is not "active".
func TestTokenWithoutStsIsRefused(t *testing.T) {
	_, err := verifyWithSts(t, omitSts)
	expectSessionNotActive(t, err)
}

func TestAnyOtherStatusIsRefused(t *testing.T) {
	for _, sts := range []string{"", "ACTIVE", "revoked"} {
		t.Run("sts="+sts, func(t *testing.T) {
			_, err := verifyWithSts(t, sts)
			expectSessionNotActive(t, err)
		})
	}
}
