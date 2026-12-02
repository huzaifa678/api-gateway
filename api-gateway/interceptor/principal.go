package interceptor

import "context"

// PrincipalKey is the context key under which the authenticated Principal is stored by whichever
// auth middleware ran. The gateway has two mutually exclusive identity providers Keycloak
// (KeycloakMiddleware, subject = token `sub`) and the auth-service HS256 tokens (JWTMiddleware,
// subject = token `userId`). Both write a Principal here, so downstream middleware depends on this
// single abstraction instead of a concrete claim type.
const PrincipalKey contextKey = "principal"

// Principal is the minimal, identity-provider-agnostic view of the caller that the gateway forwards
// to backend services. Subject is the stable user id the backends key on (see UserIDHeader): the
// Keycloak `sub` or the auth-service `userId`, whichever authenticated the request.
type Principal struct {
	Subject string
}

// WithPrincipal returns a copy of ctx carrying p. Auth middlewares call this once the token has been
// validated so the principal is available to the rest of the chain.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, PrincipalKey, p)
}

// PrincipalFrom extracts the Principal an auth middleware stored, if any. The second result is false
// on unauthenticated routes, where no middleware set one.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(PrincipalKey).(Principal)
	return p, ok
}
