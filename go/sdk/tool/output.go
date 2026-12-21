package tool

import "context"

type outputFuncKey struct{}
type sessionKey struct{}

// WithSessionID scopes transient tool data to the active session.
func WithSessionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sessionKey{}, id)
}

func SessionID(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}

// WithOutputFunc attaches a streaming output callback to ctx.
func WithOutputFunc(ctx context.Context, fn func(string)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, outputFuncKey{}, fn)
}

// OutputFunc returns the streaming output callback attached to ctx, or nil.
func OutputFunc(ctx context.Context) func(string) {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(outputFuncKey{}).(func(string))
	return fn
}

// EmitOutput delivers a non-empty output chunk to the callback in ctx, if any.
func EmitOutput(ctx context.Context, chunk string) {
	if chunk == "" {
		return
	}
	if fn := OutputFunc(ctx); fn != nil {
		fn(chunk)
	}
}
