package plugin

import "context"

// txKey is the context key a proxy transaction carries its plugin-side handle under.
type txKey struct{}

// withTx returns a context carrying the transaction handle a session's calls run under.
func withTx(ctx context.Context, handle string) context.Context {
	return context.WithValue(ctx, txKey{}, handle)
}

// txOf returns the transaction handle a context carries, and empty where it carries none.
func txOf(ctx context.Context) string {
	handle, _ := ctx.Value(txKey{}).(string)

	return handle
}
