package interceptor

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"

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

var errUnauthorized = stderrors.New("unauthorized")

type KeycloakClaims struct {
	PreferredUsername string `json:"preferred_username"`
	Email             string `json:"email"`
	jwt.RegisteredClaims
}

// KeycloakMiddleware validates the request's bearer token against the Keycloak
// JWKS and stores the parsed claims in the request context. It is a standard
// net/http middleware; an unauthorized request is rejected before it reaches
// the downstream handler.
func KeycloakMiddleware(jwksURL string) (func(http.Handler) http.Handler, error) {
	jwks, err := keyfunc.Get(jwksURL, keyfunc.Options{})
	if err != nil {
		return nil, err
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if !strings.HasPrefix(authHeader, "Bearer ") {
				errors.EncodeError(r.Context(), errUnauthorized, w)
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
