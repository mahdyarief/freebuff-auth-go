package gateway

import "context"

type sessionConsentKey struct{}

// WithSessionConsent attaches the operator consent callback to ctx. The
// callback is consulted before a billable native session turn starts.
func WithSessionConsent(ctx context.Context, fn func(context.Context, string) bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, sessionConsentKey{}, fn)
}

func consentFrom(ctx context.Context) func(context.Context, string) bool {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(sessionConsentKey{}).(func(context.Context, string) bool)
	return fn
}

// HasSessionConsent reports whether ctx carries a consent callback.
func HasSessionConsent(ctx context.Context) bool {
	return consentFrom(ctx) != nil
}

// ConfirmSessionStart asks the operator to approve starting one Freebuff
// session for model. Without a consent callback it denies.
func ConfirmSessionStart(ctx context.Context, model string) bool {
	fn := consentFrom(ctx)
	if fn == nil {
		return false
	}
	return fn(ctx, model)
}
