package interceptor

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MicahParks/keyfunc/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/huzaifa678/SAAS-services/errors"
)

type contextKey string

const UserClaimsKey contextKey = "user"

// UserIDHeader is the trusted header the gateway sets from the authenticated token's subject and
// forwards to backend services, so a service can identify the caller without re-validating the JWT.
// Any inbound value is stripped before it is set (see IdentityForwardMiddleware) so a client can
// never spoof another user's identity by sending this header itself.
const UserIDHeader = "X-User-Id"

// JWKS loading/refresh tuning. The initial fetch is done in the background with retry
// (see jwksHolder.load) so the gateway does not block startup waiting on Keycloak, and
// a background refresh keeps the key set current after Keycloak key rotation / realm
// re-import.
const (
	jwksStartupRetryWait = 10 * time.Second
	jwksRefreshInterval  = time.Hour
	jwksRefreshRateLimit = 5 * time.Minute
)

var errUnauthorized = stderrors.New("unauthorized")

type KeycloakClaims struct {
	PreferredUsername string `json:"preferred_username"`
	Email             string `json:"email"`
	jwt.RegisteredClaims
}

// jwksHolder stores the remote JWKS once it has been fetched. It is populated by a
// background goroutine (load) so a Keycloak that is not Ready yet at gateway startup
// does not stall the process. The pointer is swapped atomically: reads happen on every
// authenticated request and must not block on a writer.
type jwksHolder struct {
	jwks atomic.Pointer[keyfunc.JWKS]
}

func (h *jwksHolder) get() *keyfunc.JWKS {
	return h.jwks.Load()
}

// load fetches the JWKS from jwksURL, retrying until it succeeds or ctx is canceled.
func (h *jwksHolder) load(ctx context.Context, jwksURL string) {
	opts := keyfunc.Options{
		Ctx:               ctx,
		RefreshInterval:   jwksRefreshInterval,
		RefreshRateLimit:  jwksRefreshRateLimit,
		RefreshUnknownKID: true,
		RefreshErrorHandler: func(err error) {
			log.Printf("keycloak: JWKS background refresh failed: %v", err)
		},
	}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			log.Printf("keycloak: JWKS load canceled before completion: %v", err)
			return
		}

		jwks, err := keyfunc.Get(jwksURL, opts)
		if err == nil {
			h.jwks.Store(jwks)
			log.Printf("keycloak: JWKS loaded from %s (attempt %d)", jwksURL, attempt)
			return
		}
		log.Printf("keycloak: JWKS endpoint not ready (attempt %d): %v; retrying in %s", attempt, err, jwksStartupRetryWait)

		timer := time.NewTimer(jwksStartupRetryWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Printf("keycloak: JWKS load canceled: %v", ctx.Err())
			return
		case <-timer.C:
		}
	}
}

// KeycloakMiddleware validates the request's bearer token against the Keycloak
// JWKS and stores the parsed claims in the request context. It is a standard
// net/http middleware; an unauthorized request is rejected before it reaches
// the downstream handler.
//
// The JWKS is fetched in the background (see jwksHolder.load), so building the
// middleware never blocks on Keycloak being Ready and never returns an error; the
// error is retained in the signature for compatibility with the caller. ctx (the
// gateway's lifecycle context) bounds the background loader and key refresh. Until the
// key set has loaded, authenticated requests are rejected with 503 (retryable).
func KeycloakMiddleware(ctx context.Context, jwksURL string) (func(http.Handler) http.Handler, error) {
	holder := &jwksHolder{}
	go holder.load(ctx, jwksURL)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if !strings.HasPrefix(authHeader, "Bearer ") {
				errors.EncodeError(r.Context(), errUnauthorized, w)
				return
			}

			jwks := holder.get()
			if jwks == nil {
				// Keys not loaded yet. Fail closed with a retryable status rather
				// than validating against an absent key set.
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "authentication temporarily unavailable"})
				return
			}

			tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
			claims := &KeycloakClaims{}
			token, err := jwt.ParseWithClaims(tokenStr, claims, jwks.Keyfunc)
			if err != nil || !token.Valid {
				errors.EncodeError(r.Context(), errUnauthorized, w)
				return
			}

			ctx := context.WithValue(r.Context(), UserClaimsKey, claims)
			ctx = WithPrincipal(ctx, Principal{Subject: claims.Subject})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}, nil
}

// IdentityForwardMiddleware propagates the authenticated user id to the backend as UserIDHeader.
func IdentityForwardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(UserIDHeader)
		if p, ok := PrincipalFrom(r.Context()); ok && p.Subject != "" {
			r.Header.Set(UserIDHeader, p.Subject)
		}
		next.ServeHTTP(w, r)
	})
}
