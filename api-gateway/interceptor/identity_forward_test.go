package interceptor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// captureUserID runs IdentityForwardMiddleware and returns the X-User-Id the downstream handler saw.
func captureUserID(t *testing.T, ctx context.Context, inboundUserID string) string {
	t.Helper()

	var seen string
	h := IdentityForwardMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get(UserIDHeader)
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if inboundUserID != "" {
		req.Header.Set(UserIDHeader, inboundUserID)
	}
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	return seen
}

func ctxWithSubject(subject string) context.Context {
	return WithPrincipal(context.Background(), Principal{Subject: subject})
}

func TestIdentityForward_SetsHeaderFromSubject(t *testing.T) {
	seen := captureUserID(t, ctxWithSubject("user-123"), "")
	if seen != "user-123" {
		t.Fatalf("expected X-User-Id=user-123, got %q", seen)
	}
}

// The forwarder is identity-provider-agnostic: whether the Principal came from the Keycloak `sub`
// or the auth-service `userId`, the same X-User-Id is forwarded. KeycloakMiddleware and
// JWTMiddleware both populate Principal, so this one middleware covers both mutually exclusive IdPs.
func TestIdentityForward_ForwardsPrincipalRegardlessOfProvider(t *testing.T) {
	seen := captureUserID(t, WithPrincipal(context.Background(), Principal{Subject: "auth-svc-user"}), "attacker")
	if seen != "auth-svc-user" {
		t.Fatalf("expected X-User-Id=auth-svc-user, got %q", seen)
	}
}

func TestIdentityForward_StripsSpoofedInboundHeader(t *testing.T) {
	// Client sends X-User-Id: attacker, but the authenticated subject is user-123.
	seen := captureUserID(t, ctxWithSubject("user-123"), "attacker")
	if seen != "user-123" {
		t.Fatalf("expected spoofed header to be replaced with user-123, got %q", seen)
	}
}

func TestIdentityForward_NoClaimsStripsHeader(t *testing.T) {
	// Public route: no claims in context. Any inbound value must be removed and none set.
	seen := captureUserID(t, context.Background(), "attacker")
	if seen != "" {
		t.Fatalf("expected X-User-Id to be stripped, got %q", seen)
	}
}
